// P6 B1 验收：账号表（注册唯一/口令校验）、随机 token（不可推导 + 轮换 + 免密重连）、
// 角色名与账号强绑定、顶号（0x8003 + 单实体）、GM 白名单。
// 开发模式（无账号表）的回归在 p6_test.go。
package agent_test

import (
	"encoding/json"
	"log"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"reliquia/server/internal/account"
	"reliquia/server/internal/agent"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/gate"
	"reliquia/server/internal/gen"
	"reliquia/server/internal/store"
	"reliquia/server/internal/tlv"
	"reliquia/server/internal/world"
)

func init() { account.SetFastKDF() } // argon2 降到 1MiB/t=1：语义不变，单测不拖秒

// startGateAuth 带账号表起 gate（-accounts 的真实形态：账号模式 + 顶号 + GM 全开）。
func startGateAuth(t *testing.T, s *dataspec.Store, tune func(*agent.Options)) (addr string, mgr *world.Manager, accts *account.Store, stop func()) {
	return startGateAuthLog(t, s, testLogger(), tune)
}

// lineSink 收日志行（GM 审计断言用）。
type lineSink struct {
	mu    sync.Mutex
	lines []string
}

func (l *lineSink) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, string(p))
	return len(p), nil
}

func (l *lineSink) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, "")
}

func startGateAuthLog(t *testing.T, s *dataspec.Store, lg *log.Logger, tune func(*agent.Options)) (addr string, mgr *world.Manager, accts *account.Store, stop func()) {
	t.Helper()
	as, err := account.Open(t.TempDir() + "/accounts.json")
	if err != nil {
		t.Fatal(err)
	}
	opts := agent.Options{
		AllowGM: true, Accounts: as, TopLogin: true,
		IdleTimeout: 30 * time.Second, HelloTimeout: 5 * time.Second, BuildVer: "test",
	}
	if tune != nil {
		tune(&opts)
	}
	mgr = world.NewManager(world.ManagerOptions{
		Spec: s, Keys: []string{"royalia", "elfwood"}, AllowGM: true,
		SaveDir: t.TempDir(), Logger: lg,
	})
	g, err := gate.Listen("127.0.0.1:0", s, mgr, opts, lg)
	if err != nil {
		mgr.StopAll()
		t.Fatal(err)
	}
	return g.Addr(), mgr, as, func() { g.Close(); mgr.StopAll() }
}

// helloAuth 连上并 hello，验 welcome.auth_mode==1（账号模式）。
func helloAuth(t *testing.T, addr, tag, cred string) *client {
	t.Helper()
	c := dial(t, addr, tag)
	c.send(gen.MsgHello, &gen.Hello{ProtoVer: uint16(gen.ProtoVer), Cred: cred, Ver: "test-cli"})
	_, m := c.waitFor(2*time.Second, func(id uint16, msg any) bool { return id == gen.MsgWelcome })
	w := m.(*gen.Welcome)
	if w.AuthMode != 1 {
		t.Fatalf("%s: welcome.auth_mode=%d，账号模式应为 1", tag, w.AuthMode)
	}
	if w.Token != "" {
		t.Fatalf("%s: 账号模式下 welcome.token 应为空（凭证只走 auth_ok），got %q", tag, w.Token)
	}
	return c
}

func register(t *testing.T, c *client, name, pass string) *gen.AuthOk {
	t.Helper()
	c.send(gen.MsgRegister, &gen.Register{Name: name, Pass: pass})
	_, m := c.waitFor(3*time.Second, func(id uint16, msg any) bool { return id == gen.MsgAuthOk })
	return m.(*gen.AuthOk)
}

func login(t *testing.T, c *client, name, pass, token string) {
	t.Helper()
	c.send(gen.MsgLogin, &gen.Login{Name: name, Pass: pass, Token: token})
}

func enterB1(t *testing.T, c *client, name string, class uint8) *gen.EntitySelf {
	t.Helper()
	c.send(gen.MsgCharEnter, &gen.CharEnter{Name: name, Class: class})
	_, m := c.waitFor(4*time.Second, func(id uint16, msg any) bool { return id == gen.MsgEntitySelf })
	return m.(*gen.EntitySelf)
}

// TestB1RegisterUniqueAndOpaqueToken 注册唯一性 + token 随机不可推导（判据：离线猜不到）。
func TestB1RegisterUniqueAndOpaqueToken(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	addr, _, accts, stop := startGateAuth(t, s, nil)
	defer stop()

	a := helloAuth(t, addr, "reg-a", "Alice")
	ao := register(t, a, "Alice", "hunter22")
	if ao.IsNew != 1 || ao.Name != "Alice" {
		t.Fatalf("auth_ok 应为新建 Alice，got %+v", ao)
	}
	if len(ao.Token) != 64 || ao.Token == legacyToken("Alice") || strings.Contains(strings.ToLower(ao.Token), "alice") {
		t.Fatalf("token 应为 32B 随机 hex 且与昵称无关：len=%d", len(ao.Token))
	}
	if rec, ok := accts.Get("aLiCe"); !ok || rec.Token != ao.Token || rec.TokenVer != 1 {
		t.Fatalf("账号表未按规范化键落盘： %+v ok=%v", rec, ok)
	}
	if rec, ok := accts.Get("alice"); ok && strings.Contains(rec.PWHash, "hunter22") {
		t.Fatal("口令明文落盘")
	}
	if !account.Verify("hunter22", acctsMustHash(t, accts, "alice")) {
		t.Fatal("argon2id 摘要校验失败")
	}

	// 同名（大小写/空白差异）再注册 → err10
	b := helloAuth(t, addr, "reg-b", "  ALICE ")
	b.send(gen.MsgRegister, &gen.Register{Name: "  ALICE ", Pass: "other-pass"})
	if er := readErrFrame(b, 2*time.Second); er == nil || er.Code != gen.ErrNameTaken {
		t.Fatalf("重名注册应 err10，got %+v", er)
	}
	// 昵称非法（1 字符）→ err29
	c := helloAuth(t, addr, "reg-c", "x")
	c.send(gen.MsgRegister, &gen.Register{Name: "x", Pass: "hunter22"})
	if er := readErrFrame(c, 2*time.Second); er == nil || er.Code != gen.ErrBadName {
		t.Fatalf("非法昵称应 err29，got %+v", er)
	}
	// 口令过短 → err28（复用口令类码）
	d := helloAuth(t, addr, "reg-d", "shorty")
	d.send(gen.MsgRegister, &gen.Register{Name: "shorty", Pass: "123"})
	if er := readErrFrame(d, 2*time.Second); er == nil || er.Code != gen.ErrBadPassword {
		t.Fatalf("短口令应 err28，got %+v", er)
	}
	a.conn.Close()
	b.conn.Close()
	c.conn.Close()
	d.conn.Close()
}

func acctsMustHash(t *testing.T, s *account.Store, name string) string {
	t.Helper()
	r, ok := s.Get(name)
	if !ok {
		t.Fatalf("no account %q", name)
	}
	return r.PWHash
}

// TestB1AuthReject 判据本体：他人昵称 + 错口令进不去；未登录直接 char_enter 也不行。
func TestB1AuthReject(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	addr, mgr, _, stop := startGateAuth(t, s, nil)
	defer stop()

	v := helloAuth(t, addr, "victim", "alice")
	register(t, v, "alice", "right-pass")
	enterB1(t, v, "alice", 1)

	// 攻击者：拿别人的昵称 + 错口令
	att := helloAuth(t, addr, "attacker", "alice")
	att.send(gen.MsgLogin, &gen.Login{Name: "alice", Pass: "guess"})
	if er := readErrFrame(att, 2*time.Second); er == nil || er.Code != gen.ErrBadPassword {
		t.Fatalf("错口令应 err28，got %+v", er)
	}
	// 未认证就 char_enter → err9（不是放行，也不是断连：给客户端可读文案）
	att.send(gen.MsgCharEnter, &gen.CharEnter{Name: "alice", Class: 1})
	if er := readErrFrame(att, 2*time.Second); er == nil || er.Code != gen.ErrAuthNeeded {
		t.Fatalf("未登录进场应 err9，got %+v", er)
	}
	// 不存在的账号 → err27（客户端据此转注册）
	att.send(gen.MsgLogin, &gen.Login{Name: "nobody-here", Pass: "whatever1"})
	if er := readErrFrame(att, 2*time.Second); er == nil || er.Code != gen.ErrAccountUnknown {
		t.Fatalf("未知账号应 err27，got %+v", er)
	}
	// 世界内 alice 仍只有受害者一个实体
	if got := mgr.PlayerEIDs("alice"); len(got) != 1 {
		t.Fatalf("攻击者不应产生实体：%v", got)
	}
	v.conn.Close()
	att.conn.Close()
}

// TestB1TokenRotation 免密重连用 token；口令再登录会轮换，旧 token 立即失效。
func TestB1TokenRotation(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	addr, _, _, stop := startGateAuth(t, s, nil)
	defer stop()

	a := helloAuth(t, addr, "first", "carol")
	ao := register(t, a, "carol", "pass-carol")
	old := ao.Token
	a.conn.Close()

	// 免密重连：只带 token
	b := helloAuth(t, addr, "recon", "carol")
	b.send(gen.MsgLogin, &gen.Login{Name: "carol", Token: old})
	_, m := b.waitFor(2*time.Second, func(id uint16, msg any) bool { return id == gen.MsgAuthOk })
	if got := m.(*gen.AuthOk); got.Token != old || got.IsNew != 0 {
		t.Fatalf("token 登录不应轮换：got %q want %q", got.Token, old)
	}
	b.conn.Close()

	// 口令登录 → 轮换；旧 token 随即失效
	c := helloAuth(t, addr, "pass-relogin", "carol")
	c.send(gen.MsgLogin, &gen.Login{Name: "carol", Pass: "pass-carol"})
	_, m2 := c.waitFor(3*time.Second, func(id uint16, msg any) bool { return id == gen.MsgAuthOk })
	fresh := m2.(*gen.AuthOk).Token
	c.conn.Close()
	if fresh == old || fresh == "" {
		t.Fatalf("口令登录应换发新 token：old=%q fresh=%q", old, fresh)
	}
	d := helloAuth(t, addr, "stale", "carol")
	d.send(gen.MsgLogin, &gen.Login{Name: "carol", Token: old})
	if er := readErrFrame(d, 2*time.Second); er == nil || er.Code != gen.ErrBadPassword {
		t.Fatalf("轮换后的旧 token 应被拒（err28），got %+v", er)
	}
	d.conn.Close()
}

// TestB1CharNameBinding 登录后 char_enter 别的名字 → err8 断连（判据：脚本冒名被拒）。
func TestB1CharNameBinding(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	addr, mgr, _, stop := startGateAuth(t, s, nil)
	defer stop()

	a := helloAuth(t, addr, "bind", "alice")
	register(t, a, "alice", "pass-alice")
	a.send(gen.MsgCharEnter, &gen.CharEnter{Name: "Bob", Class: 1})
	if er := readErrFrame(a, 2*time.Second); er == nil || er.Code != gen.ErrAuthFailed {
		t.Fatalf("冒名进场应 err8，got %+v", er)
	}
	if err := waitClosed(a, 2*time.Second); err != nil {
		t.Fatalf("err8 后应断连：%v", err)
	}
	if got := mgr.PlayerEIDs("bob"); len(got) != 0 {
		t.Fatalf("Bob 不应被创建：%v", got)
	}
	// 大小写/空白差异必须放行（历史用例 alice/Alice）
	b := helloAuth(t, addr, "bind-ok", " Alice ")
	login(t, b, " ALICE ", "pass-alice", "")
	if _, m := readFrameWait(b, 3*time.Second, gen.MsgAuthOk); m == nil {
		t.Fatal("大小写/空白差异的昵称应能登录同一账号")
	}
	b.send(gen.MsgCharEnter, &gen.CharEnter{Name: "ALICE", Class: 1})
	if _, m := readFrameWait(b, 4*time.Second, gen.MsgEntitySelf); m == nil {
		t.Fatal("规范化同名应放行")
	}
	b.conn.Close()
}

// readFrameWait 非致命轮收（超时返回 0,nil）。
func readFrameWait(c *client, d time.Duration, want uint16) (uint16, any) {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		c.conn.SetReadDeadline(deadline)
		id, _, _, body, err := tlv.ReadFrame(c.conn)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				return 0, nil
			}
			return 0, nil
		}
		if id == want {
			return id, decodeMsg(id, body)
		}
	}
	return 0, nil
}

// TestB1TopLogin 顶号：二次进场 → 旧端收 0x8003 并断连，世界内只剩一个实体且 EID 被接管。
func TestB1TopLogin(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	s.Get().Config.Session.SuspendTTL = 120 // 接管窗口拉长，排除到期干扰
	addr, mgr, _, stop := startGateAuth(t, s, nil)
	defer stop()

	a := helloAuth(t, addr, "top-old", "dave")
	register(t, a, "dave", "pass-dave")
	self1 := enterB1(t, a, "dave", 1)

	b := helloAuth(t, addr, "top-new", "dave")
	login(t, b, "dave", "pass-dave", "")
	self2 := enterB1(t, b, "dave", 1)

	// 旧端：先 kick 再断连
	id, m := readFrameWait(a, 3*time.Second, gen.MsgKick)
	if id == 0 {
		t.Fatal("旧端未收到 kick(0x8003)")
	}
	k := m.(*gen.Kick)
	if k.Reason != 1 || k.Text == "" {
		t.Fatalf("kick 内容异常：%+v", k)
	}
	if err := waitClosed(a, 2*time.Second); err != nil {
		t.Fatalf("被踢端应断连：%v", err)
	}
	// 世界内同账号只剩一个实体，且新端接管的是原 EID（无双写）
	if got := mgr.PlayerEIDs("dave"); len(got) != 1 {
		t.Fatalf("顶号后在线实体应 1 个，got %v", got)
	}
	if self2.Eid != self1.Eid {
		t.Fatalf("新端应接管原实体 EID：got %08x want %08x", self2.Eid, self1.Eid)
	}
	// 被踢端不再能动世界：写一条 move 不应报错也不该有新实体
	b.conn.Close()
}

// TestB1TopLoginDisabled 关掉 -top-login 时不发 kick（保留旧行为，便于对照）。
func TestB1TopLoginDisabled(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	s.Get().Config.Session.SuspendTTL = 120
	addr, _, _, stop := startGateAuth(t, s, func(o *agent.Options) { o.TopLogin = false })
	defer stop()

	a := helloAuth(t, addr, "no-top-old", "erin")
	register(t, a, "erin", "pass-erin")
	enterB1(t, a, "erin", 1)
	b := helloAuth(t, addr, "no-top-new", "erin")
	login(t, b, "erin", "pass-erin", "")
	enterB1(t, b, "erin", 1)
	if id, _ := readFrameWait(a, 1200*time.Millisecond, gen.MsgKick); id != 0 {
		t.Fatal("TopLogin=false 时不应下发 kick")
	}
	a.conn.Close()
	b.conn.Close()
}

// TestB1GMWhitelist 判据：白名单外发 GM → err7 且日志留痕；白名单内正常。
func TestB1GMWhitelist(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	sink := &lineSink{}
	addr, _, _, stop := startGateAuthLog(t, s, log.New(sink, "reliquia ", 0), func(o *agent.Options) {
		o.GMAccounts = []string{"Alice"}
	})
	defer stop()

	a := helloAuth(t, addr, "gm-in", "alice")
	register(t, a, "alice", "pass-alice")
	enterB1(t, a, "alice", 1)
	a.send(gen.MsgGmCmd, &gen.GmCmd{Cmd: "gold 1000"})
	if er := readErrFrame(a, 1500*time.Millisecond); er != nil {
		t.Fatalf("白名单内 GM 不应报错，got %+v", er)
	}

	b := helloAuth(t, addr, "gm-out", "bob")
	register(t, b, "bob", "pass-bob")
	enterB1(t, b, "bob", 1)
	b.send(gen.MsgGmCmd, &gen.GmCmd{Cmd: "gold 999999"})
	if er := readErrFrame(b, 2*time.Second); er == nil || er.Code != gen.ErrGMDisabled {
		t.Fatalf("白名单外 GM 应 err7，got %+v", er)
	}
	joined := sink.String()
	if !strings.Contains(joined, "gm-denied") || !strings.Contains(joined, "bob") {
		t.Fatalf("白名单外应有审计行，got:\n%s", joined)
	}
	if !strings.Contains(joined, `gm who="alice"`) {
		t.Fatalf("白名单内也应留执行审计，got:\n%s", joined)
	}
	a.conn.Close()
	b.conn.Close()
}

// TestB1AccountsPersisted 账号表落盘：重开 Store 仍能用同一口令登录（原子写 + 读回）。
func TestB1AccountsPersisted(t *testing.T) {
	dir := t.TempDir()
	s1, err := account.Open(dir + "/accounts.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s1.Create("Zed", "pass-zed"); err != nil {
		t.Fatal(err)
	}
	s2, err := account.Open(dir + "/accounts.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s2.CheckPass("zed", "pass-zed"); err != nil {
		t.Fatalf("读回校验失败：%v", err)
	}
	if r, ok := s2.Get("zed"); !ok || len(r.Token) != 64 {
		t.Fatal("token 未持久化")
	}
	// 损坏文件必须报错，绝不静默清空账号表
	if err := os.WriteFile(dir+"/accounts.json", []byte("{not json"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := account.Open(dir + "/accounts.json"); err == nil {
		t.Fatal("损坏账号表应报错")
	}
}

// TestB1NormName 昵称规则边界（长度/字符集/大小写）。
func TestB1NormName(t *testing.T) {
	ok := []string{"Alice", "  bob  ", "悠儿", "ab", "玩家一", "a_b-c.d 1"}
	for _, n := range ok {
		if account.NormName(n) == "" {
			t.Fatalf("应合法：%q", n)
		}
	}
	bad := []string{"", " ", "a", "012345678901234567", "evil\x00name", "has/slash", "tag@host"}
	for _, n := range bad {
		if account.NormName(n) != "" {
			t.Fatalf("应非法：%q", n)
		}
	}
	if account.NormName("Alice") != account.NormName("  ALICE ") {
		t.Fatal("规范化应大小写/空白无关")
	}
}

// countStore 包一层存盘后端：按规范化 cred 计 Save 次数（顶号「无双写」判据取证用）。
type countStore struct {
	inner store.BlobStore
	mu    sync.Mutex
	saves map[string]int
}

func (c *countStore) Load(cred string) ([]byte, bool, error) { return c.inner.Load(cred) }
func (c *countStore) Delete(cred string) error               { return c.inner.Delete(cred) }
func (c *countStore) Close() error                           { return c.inner.Close() }
func (c *countStore) Save(cred string, blob []byte) error {
	c.mu.Lock()
	c.saves[store.NormCred(cred)]++
	c.mu.Unlock()
	return c.inner.Save(cred, blob)
}
func (c *countStore) n(cred string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.saves[store.NormCred(cred)]
}

// startGateAuthStore 带自定义存盘后端起账号模式 gate（计数包装用）。
func startGateAuthStore(t *testing.T, s *dataspec.Store, bs store.BlobStore) (addr string, mgr *world.Manager, stop func()) {
	t.Helper()
	as, err := account.Open(t.TempDir() + "/accounts.json")
	if err != nil {
		t.Fatal(err)
	}
	mgr = world.NewManager(world.ManagerOptions{
		Spec: s, Keys: []string{"royalia", "elfwood"}, AllowGM: true,
		Store: bs, Logger: testLogger(),
	})
	g, err := gate.Listen("127.0.0.1:0", s, mgr, agent.Options{
		AllowGM: true, Accounts: as, TopLogin: true,
		IdleTimeout: 30 * time.Second, HelloTimeout: 5 * time.Second,
	}, testLogger())
	if err != nil {
		mgr.StopAll()
		t.Fatal(err)
	}
	return g.Addr(), mgr, func() { g.Close(); mgr.StopAll() }
}

// TestB1TopLoginNoStaleOverwrite 判据「存档一次写入」的行为化验证：顶号后旧端不得再把
// 自己的陈旧状态刷进存档（新端 level 60 必须留在盘上），且接管后写次数不再由旧端贡献。
func TestB1TopLoginNoStaleOverwrite(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	s.Get().Config.Session.SuspendTTL = 120
	cs := &countStore{inner: store.NewMem(), saves: map[string]int{}}
	addr, _, stop := startGateAuthStore(t, s, cs)
	defer stop()

	a := helloAuth(t, addr, "ow-old", "frank")
	register(t, a, "frank", "pass-frank")
	enterB1(t, a, "frank", 1)

	b := helloAuth(t, addr, "ow-new", "frank")
	login(t, b, "frank", "pass-frank", "")
	enterB1(t, b, "frank", 1)
	if id, _ := readFrameWait(a, 3*time.Second, gen.MsgKick); id == 0 {
		t.Fatal("旧端未收到 kick(0x8003)，无从判断谁在写存档")
	}
	// 旧端已断：等两个脏批周期，看它还会不会写
	if err := waitClosed(a, 2*time.Second); err != nil {
		t.Fatalf("被踢端应断连：%v", err)
	}
	after := cs.n("frank")
	time.Sleep(1200 * time.Millisecond)
	if got := cs.n("frank"); got != after {
		t.Fatalf("被踢端仍在写存档：%d → %d", after, got)
	}

	// 新端改状态并离场落盘 → 盘上必须是新端数据（旧端双写会打回 level 1）
	b.send(gen.MsgGmCmd, &gen.GmCmd{Cmd: "level 60"})
	_, m60 := b.waitFor(3*time.Second, func(id uint16, msg any) bool {
		if id != gen.MsgCharInfo {
			return false
		}
		return msg.(*gen.CharInfo).Level >= 60
	})
	if m60 == nil {
		t.Fatal("新端 level 60 未生效（GM 或 self_update 链路断）")
	}
	b.conn.Close()
	deadline := time.Now().Add(3 * time.Second)
	var lvl int
	for time.Now().Before(deadline) {
		bl, found, err := cs.Load("frank")
		if err != nil || !found {
			time.Sleep(100 * time.Millisecond)
			continue
		}
		var ch struct {
			Level int `json:"level"`
		}
		if json.Unmarshal(bl, &ch) != nil {
			t.Fatal("存档 JSON 解析失败")
		}
		lvl = ch.Level
		if lvl >= 60 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if lvl < 60 {
		t.Fatalf("顶号后新端成长被覆盖：存档 level=%d（want 60）", lvl)
	}
}

// TestB1GMParamCaps B1 判据「参数上限校验」：越界 GM 一律 err30 且不改状态（审计行由白名单用例覆盖）。
func TestB1GMParamCaps(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	addr, _, _, stop := startGateAuth(t, s, nil)
	defer stop()

	a := helloAuth(t, addr, "caps", "ginny")
	register(t, a, "ginny", "pass-ginny")
	enterB1(t, a, "ginny", 1)

	for _, cmdStr := range []string{"gold 3000000000", "gold -5", "level 9999", "level 0",
		"give gem_bless 0 999999", "give gem_bless 99", "drop gem_bless 0 999999", "jobkill 1000000"} {
		a.send(gen.MsgGmCmd, &gen.GmCmd{Cmd: cmdStr})
		if er := readErrFrame(a, 2*time.Second); er == nil || er.Code != gen.ErrGMParam {
			t.Fatalf("%q 应 err30，got %+v", cmdStr, er)
		}
	}
	// 边界内仍要正常（上限值本身可用，且金币真落地）
	a.send(gen.MsgGmCmd, &gen.GmCmd{Cmd: "gold 2000000000"})
	_, m := readFrameWait(a, 2*time.Second, gen.MsgSelfUpdate)
	if m == nil {
		t.Fatal("上限内 gold 应正常生效（self_update 回包）")
	}
	if got := m.(*gen.SelfUpdate).Gold; got != 2000000000 {
		t.Fatalf("gold 上限值未落地：got %d", got)
	}
	a.conn.Close()
}
