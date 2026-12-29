// Package qa 是 M0 收口的跨包黑盒测试：只走公开线协议（gate + wire）与
// world.sqlite 直查断言，不 import sim 内部状态，不复用 internal/m0 的夹具。
// 对应 06_验收剧本 Q02（写前拒绝旧档根）与 Q04（两账号角色归属）。
package qa

import (
	"database/sql"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/directory"
	"reliquia/server/internal/gate"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/repo"
	"reliquia/server/internal/wire"
)

// 合成账号与合成口令，不用任何真人数据。
const (
	loginA = "qa_alpha"
	passA  = "synthetic-pass-alpha-0001"
	loginB = "qa_beta"
	passB  = "synthetic-pass-beta-0002"
)

// ---------- 黑盒收口：两个合成账号走完整链路 ----------

func TestQAM0TwoAccountsFullCycle(t *testing.T) {
	n := 0
	chk := checker(t, &n)

	pack, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := nxstore.Init(root, "next"); err != nil {
		t.Fatal(err)
	}
	store, err := nxstore.Open(root, "next")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	dir := directory.New(store)
	srv, err := gate.ListenNx(gate.NxConfig{
		World: "next", Maps: "royalia", Addr: "127.0.0.1:0", Pack: pack, Dir: dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	// 只读直查 world.sqlite，独立于服务端连接。
	ro := openRoster(t, root)
	defer ro.Close()

	// 起点：库里没有账号、没有角色。
	chk(countAccounts(t, ro) == 0, "起点 account 应为 0 行，实为 %d", countAccounts(t, ro))
	chk(countRoster(t, ro, loginA) == 0, "起点 A 名册应为 0 行")

	// ---- 账号 A：登录（注册）→ 空名册 ----
	a := dial(t, srv.Addr())
	defer a.close()
	a.handshake()
	a.do(wire.MsgReg, authBody(loginA, passA))
	auth := a.recv()
	chk(auth.ID == wire.MsgAuthOK, "A 注册应回 AuthOK，实为 %04x", auth.ID)
	empty := a.recv() // 登录后服务端推第一页名册
	chk(empty.ID == wire.MsgPerson, "A 首推应为名册页，实为 %04x", empty.ID)
	chk(fieldU8(t, empty.Body, 6) == 0, "A 首推名册应为空")
	chk(countRoster(t, ro, loginA) == 0, "注册后 A 在库名册仍应为 0 行")

	// ---- 创建角色 1 ----
	op1 := strings.Repeat("0a1b2c3d", 4)
	a.do(wire.MsgCreate, createBody(op1, "甲子", 1, 1, 1, 1))
	rec1 := a.recv()
	chk(rec1.ID == wire.MsgReceipt, "创建 1 应回回执，实为 %04x", rec1.ID)
	chk(fieldU8(t, rec1.Body, 4) == 1, "创建 1 回执状态应为 1")
	cid1 := fieldQ(t, rec1.Body, 6)
	chk(cid1 != 0, "创建 1 回执 cid 不应为 0")
	chk(countRoster(t, ro, loginA) == 1, "创建 1 后库内 A 名册应为 1 行，实为 %d", countRoster(t, ro, loginA))

	// ---- 再读名册 ----
	a.do(wire.MsgRoster, rosterBody(0, 0))
	page := a.recv()
	chk(page.ID == wire.MsgPerson, "再读名册应回 Person，实为 %04x", page.ID)
	chk(fieldU8(t, page.Body, 6) == 1, "再读名册应有 1 条")
	chk(fieldQ(t, page.Body, 7) == cid1, "再读名册 cid 应与回执一致")
	name, ok := fieldStr(t, page.Body, 9)
	chk(ok && name == "甲子", "再读名册名字应为 甲子，实为 %q", name)

	// ---- 选角进王都：在场 1 ----
	a.do(wire.MsgSelect, selectBody(cid1, false))
	pres := a.recv()
	chk(pres.ID == wire.MsgPresence, "选角应回 Presence，实为 %04x", pres.ID)
	chk(fieldU8(t, pres.Body, 2) == contract.StateLive, "选角后状态应为在场 3")
	chk(fieldU32(t, pres.Body, 5) != 0, "选角后场景号应非 0")
	chk(fieldU32(t, pres.Body, 6) == 1, "选角后实体号应为 1")
	mapKey, ok := fieldStr(t, pres.Body, 7)
	chk(ok && mapKey == "royalia", "选角应进王都 royalia，实为 %q", mapKey)
	chk(fieldQ(t, pres.Body, 3) == cid1, "在场角色应为 cid1")
	chk(dir.LiveCount() == 1, "选角后在场应为 1，实为 %d", dir.LiveCount())

	// ---- 离开：在场 0 ----
	a.do(wire.MsgLeave, qBody(3, cid1))
	left := a.recv()
	chk(left.ID == wire.MsgPresence, "离开应回 Presence，实为 %04x", left.ID)
	chk(fieldU8(t, left.Body, 2) == contract.StateRoster, "离开后状态应回名册 0")
	chk(dir.LiveCount() == 0, "离开后在场应为 0，实为 %d", dir.LiveCount())

	// ---- 创建角色 2 并换角进场 ----
	op2 := strings.Repeat("1f2e3d4c", 4)
	a.do(wire.MsgCreate, createBody(op2, "乙丑", 1, 1, 1, 2))
	rec2 := a.recv()
	chk(rec2.ID == wire.MsgReceipt, "创建 2 应回回执，实为 %04x", rec2.ID)
	cid2 := fieldQ(t, rec2.Body, 6)
	chk(cid2 != 0 && cid2 != cid1, "创建 2 应得新 cid，实为 %d", cid2)
	chk(countRoster(t, ro, loginA) == 2, "创建 2 后库内 A 名册应为 2 行，实为 %d", countRoster(t, ro, loginA))

	a.do(wire.MsgSelect, selectBody(cid2, false))
	pres2 := a.recv()
	chk(pres2.ID == wire.MsgPresence, "选角 2 应回 Presence，实为 %04x", pres2.ID)
	chk(fieldU8(t, pres2.Body, 2) == contract.StateLive, "选角 2 后应在场")
	chk(fieldQ(t, pres2.Body, 3) == cid2, "在场角色应换成 cid2")
	mapKey2, ok := fieldStr(t, pres2.Body, 7)
	chk(ok && mapKey2 == "arcana", "法师应进奥瑟兰，实为 %q", mapKey2)
	chk(dir.LiveCount() == 1, "换角后在场应仍为 1，实为 %d", dir.LiveCount())
	a.do(wire.MsgLeave, qBody(3, cid2))
	left2 := a.recv()
	chk(fieldU8(t, left2.Body, 2) == contract.StateRoster, "离开角色 2 应回名册")
	chk(dir.LiveCount() == 0, "离开角色 2 后在场应为 0")

	// ---- 账号 B：登录 → 读不到 A 的角色 ----
	b := dial(t, srv.Addr())
	defer b.close()
	b.handshake()
	b.do(wire.MsgReg, authBody(loginB, passB))
	bauth := b.recv()
	chk(bauth.ID == wire.MsgAuthOK, "B 注册应回 AuthOK，实为 %04x", bauth.ID)
	bempty := b.recv()
	chk(bempty.ID == wire.MsgPerson, "B 首推应为名册页，实为 %04x", bempty.ID)
	chk(fieldU8(t, bempty.Body, 6) == 0, "B 首推名册应为空，不应看到 A 的角色")
	b.do(wire.MsgRoster, rosterBody(0, 0))
	bpage := b.recv()
	chk(bpage.ID == wire.MsgPerson, "B 再读名册应回 Person，实为 %04x", bpage.ID)
	chk(fieldU8(t, bpage.Body, 6) == 0, "B 再读名册仍应为空")
	chk(countRoster(t, ro, loginB) == 0, "库内 B 名册应为 0 行，实为 %d", countRoster(t, ro, loginB))
	chk(countRoster(t, ro, loginA) == 2, "库内 A 名册应仍为 2 行（B 登录不影响 A）")

	// ---- B 选 A 的两个 cid 都应拒 1004 ----
	b.do(wire.MsgSelect, selectBody(cid1, false))
	deny1 := b.recv()
	chk(deny1.ID == wire.MsgReject, "B 选 cid1 应回 Reject，实为 %04x", deny1.ID)
	chk(fieldU16(t, deny1.Body, 3) == contract.CodeOwner, "B 选 cid1 应为 1004，实为 %d", fieldU16(t, deny1.Body, 3))
	b.do(wire.MsgSelect, selectBody(cid2, false))
	deny2 := b.recv()
	chk(deny2.ID == wire.MsgReject, "B 选 cid2 应回 Reject，实为 %04x", deny2.ID)
	chk(fieldU16(t, deny2.Body, 3) == contract.CodeOwner, "B 选 cid2 应为 1004，实为 %d", fieldU16(t, deny2.Body, 3))
	chk(dir.LiveCount() == 0, "B 被拒后不得产生在场，实为 %d", dir.LiveCount())

	// ---- 收尾核对：两账号、A 两角色，都落库 ----
	chk(countAccounts(t, ro) == 2, "收尾 account 应为 2 行，实为 %d", countAccounts(t, ro))
	chk(countRoster(t, ro, loginA)+countRoster(t, ro, loginB) == 2, "收尾全库名册应为 2 行")
	t.Logf("断言数：%d", n)
}

// ---------- 指向 current/ 或旧库文件的档根必须写前拒绝 ----------

func TestQARejectsCurrentTreeRoot(t *testing.T) {
	n := 0
	chk := checker(t, &n)

	// 路径段含 current（小写）：Init/Open 都拒绝，且目录本身都不得被创建。
	base := t.TempDir()
	cur := filepath.Join(base, "current", "savedb")
	chk(nxstore.Init(cur, "next") != nil, "Init 指向 current/ 应拒绝")
	_, oerr := nxstore.Open(cur, "next")
	chk(oerr != nil, "Open 指向 current/ 应拒绝")
	chk(nxstore.RejectRoot(cur) != nil, "RejectRoot 应报 current/ 路径")
	_, serr := os.Stat(cur)
	chk(os.IsNotExist(serr), "拒绝后不得创建 %s", cur)
	_, serr = os.Stat(filepath.Join(base, "current"))
	chk(os.IsNotExist(serr), "拒绝后不得创建 current 中间目录")

	// 路径段大小写变体 Current：同样拒绝。
	up := filepath.Join(t.TempDir(), "Current", "db")
	chk(nxstore.Init(up, "next") != nil, "Init 指向 Current/（大写）应拒绝")
	_, uerr := os.Stat(up)
	chk(os.IsNotExist(uerr), "大写变体拒绝后也不得创建目录")

	// 目录已含旧账号文件 accounts.json：拒绝且不新增任何 next 文件，旧文件原样。
	old := t.TempDir()
	orig := []byte(`{"legacy":true}`)
	if err := os.WriteFile(filepath.Join(old, "accounts.json"), orig, 0o644); err != nil {
		t.Fatal(err)
	}
	chk(nxstore.Init(old, "next") != nil, "Init 指向含 accounts.json 的旧档根应拒绝")
	_, oerr2 := nxstore.Open(old, "next")
	chk(oerr2 != nil, "Open 指向旧档根应拒绝")
	chk(!exists(filepath.Join(old, "next.root")), "拒绝后不得新增 next.root")
	chk(!exists(filepath.Join(old, "world.sqlite")), "拒绝后不得新增 world.sqlite")
	got, err := os.ReadFile(filepath.Join(old, "accounts.json"))
	chk(err == nil && string(got) == string(orig), "旧 accounts.json 内容应原样不动")

	// 目录已含旧库文件 reliquia.db：同样拒绝。
	old2 := t.TempDir()
	if err := os.WriteFile(filepath.Join(old2, "reliquia.db"), []byte("legacy"), 0o644); err != nil {
		t.Fatal(err)
	}
	chk(nxstore.Init(old2, "next") != nil, "Init 指向含 reliquia.db 的旧档根应拒绝")
	chk(!exists(filepath.Join(old2, "next.root")), "reliquia.db 场景拒绝后不得新增 next.root")
	chk(!exists(filepath.Join(old2, "world.sqlite")), "reliquia.db 场景拒绝后不得新增 world.sqlite")

	// 阳性对照：干净临时目录应能 Init+Open，证明上面拒绝不是环境误伤。
	good := t.TempDir()
	chk(nxstore.Init(good, "next") == nil, "干净目录 Init 应成功")
	gdb, gerr := nxstore.Open(good, "next")
	chk(gerr == nil, "干净目录 Open 应成功")
	if gdb != nil {
		gdb.Close()
	}
	chk(exists(filepath.Join(good, "next.root")) && exists(filepath.Join(good, "world.sqlite")),
		"干净目录应正常生成 next.root 与 world.sqlite")
	t.Logf("断言数：%d", n)
}

// ---------- 测试夹具（qa 自有，不 import internal/m0） ----------

func checker(t *testing.T, n *int) func(bool, string, ...any) {
	t.Helper()
	return func(ok bool, msg string, args ...any) {
		*n++
		if !ok {
			t.Helper()
			t.Fatalf(msg, args...)
		}
	}
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// openRoster 以只读方式直查 world.sqlite。nxstore 的 Windows 哨兵锁只挡
// 第二个 nxstore.Open，不挡只读查询。
func openRoster(t *testing.T, root string) *sql.DB {
	t.Helper()
	// Temporary paths can contain URI delimiters, e.g. # in a Windows sandbox.
	file := url.URL{Path: filepath.ToSlash(filepath.Join(root, "world.sqlite"))}
	dsn := "file:" + file.EscapedPath() + "?mode=ro&_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Ping(); err != nil {
		t.Fatal(err)
	}
	return db
}

func countRoster(t *testing.T, db *sql.DB, login string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(
		`SELECT COUNT(1) FROM roster r JOIN account a ON a.aid=r.aid WHERE a.login_key=?`, login).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func countAccounts(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(1) FROM account`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

type qaConn struct {
	t   *testing.T
	c   net.Conn
	buf []byte
	seq uint16
}

func dial(t *testing.T, addr string) *qaConn {
	t.Helper()
	c, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	return &qaConn{t: t, c: c}
}

func (q *qaConn) close() { _ = q.c.Close() }

// handshake 走公开握手：Hello→Welcome，Caps→Ready。
func (q *qaConn) handshake() {
	q.t.Helper()
	q.do(wire.MsgHello, u16Body(1, contract.NextWire))
	w := q.recv()
	if w.ID != wire.MsgWelcome {
		q.t.Fatalf("welcome %04x", w.ID)
	}
	var b wire.Builder
	_ = b.Str(1, "next")
	b.U16(2, contract.NextWire)
	b.U32(3, contract.RequiredCaps)
	body, _ := b.Bytes()
	q.do(wire.MsgCaps, body)
	r := q.recv()
	if r.ID != wire.MsgReady {
		q.t.Fatalf("ready %04x", r.ID)
	}
}

func (q *qaConn) do(id uint16, body []byte) {
	q.t.Helper()
	q.seq++
	frame, err := wire.Encode(id, q.seq, body)
	if err != nil {
		q.t.Fatal(err)
	}
	if _, err := q.c.Write(frame); err != nil {
		q.t.Fatal(err)
	}
}

func (q *qaConn) recv() wire.Frame {
	q.t.Helper()
	tmp := make([]byte, 2048)
	for {
		f, n, err := wire.Decode(q.buf)
		if err == nil {
			q.buf = q.buf[n:]
			return f
		}
		if err != wire.ErrShort {
			q.t.Fatal(err)
		}
		_ = q.c.SetReadDeadline(time.Now().Add(5 * time.Second))
		rn, rerr := q.c.Read(tmp)
		if rn > 0 {
			q.buf = append(q.buf, tmp[:rn]...)
		}
		if rerr != nil {
			q.t.Fatal(rerr)
		}
	}
}

func authBody(name, pass string) []byte {
	var b wire.Builder
	_ = b.Str(1, name)
	_ = b.Str(2, pass)
	out, _ := b.Bytes()
	return out
}

func createBody(op, name string, track, look, sex, job int) []byte {
	var b wire.Builder
	_ = b.Str(1, op)
	b.Q(2, 0)
	_ = b.Str(4, name)
	b.U8(5, byte(track))
	b.U8(6, 0)
	b.U32(7, uint32(look))
	b.U8(8, byte(sex))
	b.U32(9, uint32(job))
	out, _ := b.Bytes()
	return out
}

func rosterBody(rev int64, page int) []byte {
	var b wire.Builder
	b.Q(2, rev)
	b.U16(4, uint16(page))
	out, _ := b.Bytes()
	return out
}

func selectBody(cid int64, take bool) []byte {
	var b wire.Builder
	b.Q(2, 0)
	b.Q(4, cid)
	flag := byte(0)
	if take {
		flag = 1
	}
	b.U8(6, flag)
	out, _ := b.Bytes()
	return out
}

func qBody(tag byte, v int64) []byte {
	var b wire.Builder
	b.Q(tag, v)
	out, _ := b.Bytes()
	return out
}

func u16Body(tag byte, v uint16) []byte {
	var b wire.Builder
	b.U16(tag, v)
	out, _ := b.Bytes()
	return out
}

func fields(t *testing.T, body []byte) map[byte]wire.Field {
	t.Helper()
	fs, err := wire.Parse(body)
	if err != nil {
		t.Fatal(err)
	}
	return wire.FieldMap(fs)
}

func fieldU8(t *testing.T, body []byte, tag byte) byte {
	t.Helper()
	f := fields(t, body)[tag]
	if len(f.Val) != 1 {
		t.Fatalf("tag %d 不是 u8", tag)
	}
	return f.Val[0]
}

func fieldU16(t *testing.T, body []byte, tag byte) int {
	t.Helper()
	v, ok := wire.U16(fields(t, body)[tag])
	if !ok {
		t.Fatalf("tag %d 不是 u16", tag)
	}
	return int(v)
}

func fieldU32(t *testing.T, body []byte, tag byte) uint32 {
	t.Helper()
	v, ok := wire.U32(fields(t, body)[tag])
	if !ok {
		t.Fatalf("tag %d 不是 u32", tag)
	}
	return v
}

func fieldQ(t *testing.T, body []byte, tag byte) int64 {
	t.Helper()
	m := fields(t, body)
	lo, ok1 := wire.U32(m[tag])
	hi, ok2 := wire.U32(m[tag+1])
	if !ok1 || !ok2 {
		t.Fatalf("tag %d 不是 q", tag)
	}
	return contract.JoinQ(lo, hi)
}

func fieldStr(t *testing.T, body []byte, tag byte) (string, bool) {
	t.Helper()
	return wire.Str(fields(t, body)[tag])
}
