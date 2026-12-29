package m0

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/directory"
	"reliquia/server/internal/gate"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/repo"
	"reliquia/server/internal/wire"
)

func TestM0RosterRoundTrip(t *testing.T) {
	pack := mustPack(t)
	_, dir := openDB(t)
	srv := listen(t, pack, dir)
	defer srv.Close()

	closed := dial(t, srv.Addr())
	writeFrame(t, closed, wire.MsgHello, 1, u16Body(1, 1))
	kick := readFrame(t, closed)
	if kick.ID != wire.MsgRedirect {
		t.Fatalf("proto1 id=%04x", kick.ID)
	}
	fs := mustParse(t, kick.Body)
	reason, ok := wire.U16(fs[0])
	if !ok || reason != 1 {
		t.Fatalf("reason=%d", reason)
	}
	closed.SetReadDeadline(time.Now().Add(time.Second))
	extra := make([]byte, 8)
	nread, _ := closed.Read(extra)
	if nread > 0 {
		t.Fatalf("proto1 之后仍有 %d 字节", nread)
	}

	c := dial(t, srv.Addr())
	defer c.Close()
	hello(t, c)
	auth := writeRead(t, c, wire.MsgReg, authBody("Player", "secret"))
	if auth.ID != wire.MsgAuthOK {
		t.Fatalf("auth id=%04x body=%x", auth.ID, auth.Body)
	}
	page := readFrame(t, c)
	if page.ID != wire.MsgPerson || fieldU8(t, page.Body, 6) != 0 {
		t.Fatalf("空名册 %+v", page)
	}

	op := "0123456789abcdef0123456789abcdef"
	rec := writeRead(t, c, wire.MsgCreate, createBody(op, "试炼者", 1, 1, 1, 1))
	if rec.ID != wire.MsgReceipt {
		t.Fatalf("create id=%04x", rec.ID)
	}
	cid := fieldQ(t, rec.Body, 6)
	if cid == 0 || fieldU8(t, rec.Body, 4) != 1 {
		t.Fatalf("receipt cid=%d", cid)
	}
	again := writeRead(t, c, wire.MsgCreate, createBody(op, "试炼者", 1, 1, 1, 1))
	if fieldQ(t, again.Body, 6) != cid {
		t.Fatal("同号同参应回原回执")
	}
	diff := writeRead(t, c, wire.MsgCreate, createBody(op, "另一个", 1, 1, 1, 1))
	if diff.ID != wire.MsgReject || fieldU16(t, diff.Body, 3) != contract.CodeDiffOp {
		t.Fatalf("同号异参 id=%04x", diff.ID)
	}
	if dir.LiveCount() != 0 {
		t.Fatal("创建不得占实体")
	}

	pres := writeRead(t, c, wire.MsgSelect, selectBody(cid, 0, false))
	if pres.ID != wire.MsgPresence || fieldU8(t, pres.Body, 2) != contract.StateLive || fieldU32(t, pres.Body, 6) != 1 {
		t.Fatalf("presence id=%04x", pres.ID)
	}
	if dir.LiveCount() != 1 {
		t.Fatal("选角后应有一个实体")
	}
	left := writeRead(t, c, wire.MsgLeave, qBody(3, cid))
	if fieldU8(t, left.Body, 2) != contract.StateRoster || dir.LiveCount() != 0 {
		t.Fatal("退出后应回到名册")
	}
	c.Close()

	c2 := dial(t, srv.Addr())
	defer c2.Close()
	hello(t, c2)
	login := writeRead(t, c2, wire.MsgLogin, authBody("Player", "secret"))
	if login.ID != wire.MsgAuthOK {
		t.Fatalf("relogin %04x", login.ID)
	}
	seen := readFrame(t, c2)
	if fieldU8(t, seen.Body, 6) != 1 || fieldQ(t, seen.Body, 7) != cid {
		t.Fatal("重进应看见原角色")
	}

	other := dial(t, srv.Addr())
	defer other.Close()
	hello(t, other)
	if writeRead(t, other, wire.MsgReg, authBody("Other", "secret")).ID != wire.MsgAuthOK {
		t.Fatal("第二账号注册失败")
	}
	_ = readFrame(t, other)
	deny := writeRead(t, other, wire.MsgSelect, selectBody(cid, 0, false))
	if deny.ID != wire.MsgReject || fieldU16(t, deny.Body, 3) != contract.CodeOwner {
		t.Fatalf("跨号选角 %04x", deny.ID)
	}

	hero := writeRead(t, c2, wire.MsgCreate, createBody("abcdef0123456789abcdef0123456789", "英雄", 2, 1, 1, 1))
	if hero.ID != wire.MsgReject || fieldU16(t, hero.Body, 3) != contract.CodeClosed {
		t.Fatalf("英雄轨 %04x", hero.ID)
	}
	// Unknown jobs stay closed. Job 90 must go through the dedicated hero offer.
	for _, job := range []int{6, 7, 89, 90} {
		op := fmt.Sprintf("%032x", job+1024)
		denied := writeRead(t, c2, wire.MsgCreate, createBody(op, "旅客", 1, 2, 2, job))
		if denied.ID != wire.MsgReject || fieldU16(t, denied.Body, 3) != contract.CodeClosed {
			t.Fatalf("普通创角应拒绝职业 %d, got %04x", job, denied.ID)
		}
	}

	op2 := "00112233445566778899aabbccddeeff"
	second := writeRead(t, c2, wire.MsgCreate, createBody(op2, "旅人", 1, 1, 1, 2))
	if second.ID != wire.MsgReceipt {
		t.Fatalf("第二个角色 %04x", second.ID)
	}
	cid2 := fieldQ(t, second.Body, 6)
	_ = writeRead(t, c2, wire.MsgSelect, selectBody(cid, 0, false))
	busy := writeRead(t, c2, wire.MsgSelect, selectBody(cid2, 0, false))
	if busy.ID != wire.MsgReject || fieldU16(t, busy.Body, 3) != contract.CodeLeave {
		t.Fatalf("未退出再选 %04x", busy.ID)
	}
}

func TestHeroTemplate(t *testing.T) {
	db, dir := openDB(t)
	var first int64
	for _, login := range []string{"hero-a", "hero-b"} {
		account, err := dir.Register(login, "temporary")
		if err != nil || !account.OK {
			t.Fatal("register", err)
		}
		aid := account.Account.AID
		create := func(op byte, template int) directory.Outcome {
			t.Helper()
			out, err := dir.CreateHero(aid, bytes16(op), 0, template)
			if err != nil {
				t.Fatal(err)
			}
			return out
		}
		if create(1, 17).Code != contract.CodeClosed {
			t.Fatal("unoffered template")
		}
		db.Hook = func() error { return errors.New("rollback") }
		if _, err := dir.CreateHero(aid, bytes16(1), 0, 16); err == nil {
			t.Fatal("unexpected commit")
		}
		db.Hook = nil
		out := create(1, 16)
		p := out.Person
		if !out.OK || p.CID == first || p.Track != 2 || p.Job != 90 || p.Level != 1 || p.Name != "拉丝媞雅拉" {
			t.Fatalf("unexpected hero: %+v", p)
		}
		first = p.CID
		if create(1, 16).Receipt.Tx != out.Receipt.Tx || create(2, 16).Code != contract.CodeClaimed {
			t.Fatal("receipt replay or duplicate hero")
		}
		items, err := dir.Holdings(p.CID)
		if err != nil || len(items) != 3 {
			t.Fatal("outfit", err)
		}
		want := map[int]int{1090001: 1, 1090002: 4, 1090003: 11}
		for _, it := range items {
			if it.Slot != want[it.Tpl] || it.Bind != nxstore.BindStarter || it.Container != nxstore.BoxEquip {
				t.Fatalf("unexpected item: %+v", it)
			}
			delete(want, it.Tpl)
		}
		if _, err := dir.Relocate(p.CID, 3, nxstore.BoxEquip, 1, nxstore.BoxBag, 0); !errors.Is(err, nxstore.ErrBound) {
			t.Fatal("unlocked outfit", err)
		}
	}
}

func TestM0CreateRollsBack(t *testing.T) {
	db, dir := openDB(t)
	out, err := dir.Register("cut", "secret")
	if err != nil || !out.OK {
		t.Fatal(err)
	}
	db.Hook = func() error { return errors.New("cut") }
	_, err = dir.Create(out.Account.AID, bytes16(1), 0, "断笔", 1, 1, 1)
	if err == nil {
		t.Fatal("中断应失败")
	}
	n, err := db.CountPeople(out.Account.AID)
	if err != nil || n != 0 {
		t.Fatalf("提交前失败应零行 n=%d err=%v", n, err)
	}
}

func TestM0RejectsOldSaveRoot(t *testing.T) {
	cur := filepath.Join(t.TempDir(), "current", "savedb")
	if err := nxstore.Init(cur, "next"); err == nil {
		t.Fatal("current/ 应拒绝")
	}
	if _, err := os.Stat(filepath.Join(cur, "world.sqlite")); err == nil {
		t.Fatal("拒绝前不应写库")
	}
	old := t.TempDir()
	if err := os.WriteFile(filepath.Join(old, "accounts.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := nxstore.Init(old, "next"); err == nil {
		t.Fatal("旧账号文件应拒绝")
	}
	if _, err := os.Stat(filepath.Join(old, "next.root")); err == nil {
		t.Fatal("拒绝前不应写 next.root")
	}
}

func TestM0DisconnectClearsPresence(t *testing.T) {
	pack := mustPack(t)
	_, dir := openDB(t)
	srv := listen(t, pack, dir)
	defer srv.Close()

	c := dial(t, srv.Addr())
	hello(t, c)
	if writeRead(t, c, wire.MsgReg, authBody("Drop", "secret")).ID != wire.MsgAuthOK {
		t.Fatal("注册失败")
	}
	_ = readFrame(t, c)
	rec := writeRead(t, c, wire.MsgCreate, createBody("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "断线者", 1, 1, 1, 1))
	if rec.ID != wire.MsgReceipt {
		t.Fatalf("create %04x", rec.ID)
	}
	cid := fieldQ(t, rec.Body, 6)
	if writeRead(t, c, wire.MsgSelect, selectBody(cid, 0, false)).ID != wire.MsgPresence || dir.LiveCount() != 1 {
		t.Fatal("进场后应有一个实体")
	}
	c.Close()
	time.Sleep(200 * time.Millisecond)
	if dir.LiveCount() != 1 {
		t.Fatal("断线后 60 秒内应留在场")
	}
	dir.At(time.Now().Add(61 * time.Second))
	if dir.LiveCount() != 0 {
		t.Fatal("60 秒后应清场")
	}

	c2 := dial(t, srv.Addr())
	defer c2.Close()
	hello(t, c2)
	if writeRead(t, c2, wire.MsgLogin, authBody("Drop", "secret")).ID != wire.MsgAuthOK {
		t.Fatal("重登失败")
	}
	_ = readFrame(t, c2)
	again := writeRead(t, c2, wire.MsgSelect, selectBody(cid, 0, false))
	if again.ID != wire.MsgPresence || dir.LiveCount() != 1 {
		t.Fatalf("清场后再进 id=%04x live=%d", again.ID, dir.LiveCount())
	}
}

func TestM0NameFullRevisionAndTwoWorlds(t *testing.T) {
	db, dir := openDB(t)
	out, err := dir.Register("Owner", "secret")
	if err != nil || !out.OK {
		t.Fatal(err)
	}
	aid := out.Account.AID
	first, err := dir.Create(aid, bytes16(1), 0, "同名", 1, 1, 1)
	if err != nil || !first.OK {
		t.Fatalf("首个创建 %v %+v", err, first)
	}
	dup, err := dir.Create(aid, bytes16(2), 0, "同名", 1, 1, 1)
	if err != nil || dup.Code != contract.CodeName {
		t.Fatalf("重名 code=%d err=%v", dup.Code, err)
	}
	stale, err := dir.Create(aid, bytes16(3), first.Receipt.RosterRev+9, "错版", 1, 1, 1)
	if err != nil || stale.Code != contract.CodeRevision {
		t.Fatalf("过期修订 code=%d err=%v", stale.Code, err)
	}
	for i := 1; i < contract.RosterCap; i++ {
		op := bytes16(byte(10 + i))
		made, err := dir.Create(aid, op, 0, "人"+itoa(i), 1, 1, 1)
		if err != nil || !made.OK {
			t.Fatalf("第 %d 人 %v %+v", i, err, made)
		}
	}
	full, err := dir.Create(aid, bytes16(99), 0, "溢出", 1, 1, 1)
	if err != nil || full.Code != contract.CodeFull {
		t.Fatalf("满员 code=%d err=%v", full.Code, err)
	}

	otherRoot := t.TempDir()
	if err := nxstore.Init(otherRoot, "other"); err != nil {
		t.Fatal(err)
	}
	otherDB, err := nxstore.Open(otherRoot, "other")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { otherDB.Close() })
	other := directory.New(otherDB)
	o, err := other.Register("Owner", "secret")
	if err != nil || !o.OK {
		t.Fatal(err)
	}
	same, err := other.Create(o.Account.AID, bytes16(1), 0, "同名", 1, 1, 1)
	if err != nil || !same.OK || same.Person.CID == first.Person.CID && same.Person.Name != "同名" {
		t.Fatalf("另一世界应能用同显示名 %+v %v", same, err)
	}
	c1, err := namedCount(db, aid, "同名")
	c2, err2 := namedCount(otherDB, o.Account.AID, "同名")
	if err != nil || err2 != nil || c1 != 1 || c2 != 1 {
		t.Fatalf("两世界应各一份 同名：%d %d %v %v", c1, c2, err, err2)
	}
}

func namedCount(db *nxstore.DB, aid int64, name string) (int, error) {
	people, err := db.People(aid)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, p := range people {
		if p.Name == name {
			n++
		}
	}
	return n, nil
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [4]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func TestM0TransferVirtualStarter(t *testing.T) {
	db, dir := openDB(t)
	a, err := dir.Register("Alpha", "secret")
	if err != nil || !a.OK {
		t.Fatal(err)
	}
	b, err := dir.Register("Beta", "secret")
	if err != nil || !b.OK {
		t.Fatal(err)
	}
	pa, err := dir.Create(a.Account.AID, bytes16(1), 0, "甲", 1, 1, 1)
	if err != nil || !pa.OK {
		t.Fatal(err)
	}
	pb, err := dir.Create(b.Account.AID, bytes16(1), 0, "乙", 1, 1, 1)
	if err != nil || !pb.OK {
		t.Fatal(err)
	}
	ha, err := db.Holdings(pa.Person.CID)
	if err != nil || len(ha) != 2 || ha[1].Tpl != 1011001 || ha[1].Slot != 2 || ha[1].Bind != nxstore.BindStarter || ha[0].Tpl != 1001001 || ha[0].Slot != 1 || ha[0].Rev != 1 {
		t.Fatalf("战士起装 %+v %v", ha, err)
	}
	mage, err := dir.Create(a.Account.AID, bytes16(11), 0, "法", 1, 1, 2)
	if err != nil || !mage.OK {
		t.Fatal(err)
	}
	hm, err := db.Holdings(mage.Person.CID)
	if err != nil || len(hm) != 2 || hm[1].Tpl != 1031001 || hm[0].Tpl != 1003001 || hm[0].Slot != 1 {
		t.Fatalf("法师起装 %+v %v", hm, err)
	}
	archer, err := dir.Create(a.Account.AID, bytes16(12), 0, "弓", 2, 2, 3)
	if err != nil || !archer.OK {
		t.Fatal(err)
	}
	hr, err := db.Holdings(archer.Person.CID)
	if err != nil || len(hr) != 2 || hr[1].Tpl != 1053001 || hr[0].Tpl != 1002001 || hr[0].Slot != 1 {
		t.Fatalf("弓手起装 %+v %v", hr, err)
	}
	if coin, err := db.Coin(pa.Person.CID); err != nil || coin != 0 {
		t.Fatalf("起步 AQUA %d %v", coin, err)
	}
	// B04/07：起装角色绑定，移交接口拒绝；移交机制改用无绑定虚拟物验证。
	bound, err := dir.Transfer(a.Account.AID, bytes16(2), ha[0].IID, pb.Person.CID, 1)
	if err != nil || bound.Code != contract.CodeBound {
		t.Fatalf("起装移交应拒 code=%d err=%v", bound.Code, err)
	}
	if still, err := db.Holdings(pa.Person.CID); err != nil || len(still) != 2 || still[0].IID != ha[0].IID || still[0].Rev != 1 {
		t.Fatalf("起装应留在本人手里 %+v %v", still, err)
	}
	v, err := db.GrantHolding(pa.Person.CID, 9000001, 3)
	if err != nil {
		t.Fatal(err)
	}
	db.Hook = func() error { return errors.New("cut") }
	if _, err := dir.Transfer(a.Account.AID, bytes16(2), v.IID, pb.Person.CID, 1); err == nil {
		t.Fatal("提交前中断应失败")
	}
	still, err := db.Holdings(pa.Person.CID)
	if err != nil || !holds(still, v.IID, 1) {
		t.Fatal("中断后虚拟物应留在交出方")
	}
	db.Hook = nil
	stale, err := dir.Transfer(a.Account.AID, bytes16(3), v.IID, pb.Person.CID, 9)
	if err != nil || stale.Code != contract.CodeRevision {
		t.Fatalf("过期修订 %d %v", stale.Code, err)
	}
	if still, err = db.Holdings(pa.Person.CID); err != nil || !holds(still, v.IID, 1) {
		t.Fatal("过期修订不得改归属")
	}
	moved, err := dir.Transfer(a.Account.AID, bytes16(2), v.IID, pb.Person.CID, 1)
	if err != nil || !moved.OK {
		t.Fatalf("移交 %v %+v", err, moved)
	}
	left, err := db.Holdings(pa.Person.CID)
	if err != nil || holds(left, v.IID, 2) || len(left) != 2 || left[0].IID != ha[0].IID || left[1].IID != ha[1].IID {
		t.Fatalf("交出方只应剩绑定起装 %+v %v", left, err)
	}
	right, err := db.Holdings(pb.Person.CID)
	if err != nil || !holds(right, v.IID, 2) {
		t.Fatalf("接收方 %+v", right)
	}
	again, err := dir.Transfer(a.Account.AID, bytes16(2), v.IID, pb.Person.CID, 1)
	if err != nil || !again.OK || again.Receipt.Tx != moved.Receipt.Tx {
		t.Fatal("同号同参应回原回执")
	}
	if right, err = db.Holdings(pb.Person.CID); err != nil || !holds(right, v.IID, 2) {
		t.Fatal("重放不得再移动")
	}
	diff, err := dir.Transfer(a.Account.AID, bytes16(2), v.IID, pa.Person.CID, 2)
	if err != nil || diff.Code != contract.CodeDiffOp {
		t.Fatalf("同号异参 %d %v", diff.Code, err)
	}
	if right, err = db.Holdings(pb.Person.CID); err != nil || !holds(right, v.IID, 2) {
		t.Fatal("拒绝后归属不变")
	}
	if out, err := dir.Credit(a.Account.AID, pa.Person.CID, 0, 0); err != nil || !out.OK {
		t.Fatal(err)
	}
	if out, err := dir.Credit(a.Account.AID, pa.Person.CID, 1, 0); err != nil || out.Code != contract.CodeRevision {
		t.Fatalf("余额不符 %d %v", out.Code, err)
	}
	if coin, err := db.Coin(pa.Person.CID); err != nil || coin != 0 {
		t.Fatalf("AQUA 被改成 %d", coin)
	}
}

func holds(list []nxstore.Holding, iid, rev int64) bool {
	for _, h := range list {
		if h.IID == iid && h.Rev == rev {
			return true
		}
	}
	return false
}

func TestM0TakeRebindsAndOldLeaveMisses(t *testing.T) {
	_, dir := openDB(t)
	out, err := dir.Register("Take", "secret")
	if err != nil || !out.OK {
		t.Fatal(err)
	}
	made, err := dir.Create(out.Account.AID, bytes16(1), 0, "接管者", 1, 1, 1)
	if err != nil || !made.OK {
		t.Fatal(err)
	}
	first := dir.BindConn()
	live, err := dir.Select(out.Account.AID, made.Person.CID, 0, false, first)
	if err != nil || !live.OK || dir.LiveCount() != 1 {
		t.Fatalf("进场 %+v %v", live, err)
	}
	second := dir.BindConn()
	busy, err := dir.Select(out.Account.AID, made.Person.CID, 0, false, second)
	if err != nil || busy.Code != contract.CodeBusy || dir.LiveCount() != 1 {
		t.Fatalf("未接管应忙 code=%d live=%d", busy.Code, dir.LiveCount())
	}
	taken, err := dir.Select(out.Account.AID, made.Person.CID, 0, true, second)
	if err != nil || !taken.OK || dir.LiveCount() != 1 {
		t.Fatalf("接管 %+v live=%d %v", taken, dir.LiveCount(), err)
	}
	oldLeave, err := dir.Leave(out.Account.AID, made.Person.CID, first)
	if err != nil || oldLeave.Code != contract.CodeScene || dir.LiveCount() != 1 {
		t.Fatalf("旧连接退出 code=%d live=%d", oldLeave.Code, dir.LiveCount())
	}
	left, err := dir.Leave(out.Account.AID, made.Person.CID, second)
	if err != nil || !left.OK || dir.LiveCount() != 0 {
		t.Fatalf("新连接退出 %+v live=%d", left, dir.LiveCount())
	}
}

func TestM0LateLeaveAfterTake(t *testing.T) {
	pack := mustPack(t)
	_, dir := openDB(t)
	srv := listen(t, pack, dir)
	defer srv.Close()
	c := dial(t, srv.Addr())
	hello(t, c)
	if writeRead(t, c, wire.MsgReg, authBody("Late", "secret")).ID != wire.MsgAuthOK {
		t.Fatal("注册失败")
	}
	_ = readFrame(t, c)
	rec := writeRead(t, c, wire.MsgCreate, createBody("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "迟到者", 1, 1, 1, 1))
	if rec.ID != wire.MsgReceipt {
		t.Fatalf("create %04x", rec.ID)
	}
	cid := fieldQ(t, rec.Body, 6)
	if writeRead(t, c, wire.MsgSelect, selectBody(cid, 0, false)).ID != wire.MsgPresence {
		t.Fatal("进场失败")
	}
	c2 := dial(t, srv.Addr())
	defer c2.Close()
	hello(t, c2)
	if writeRead(t, c2, wire.MsgLogin, authBody("Late", "secret")).ID != wire.MsgAuthOK {
		t.Fatal("第二连接登录失败")
	}
	_ = readFrame(t, c2)
	if writeRead(t, c2, wire.MsgSelect, selectBody(cid, 0, true)).ID != wire.MsgPresence || dir.LiveCount() != 1 {
		t.Fatal("接管失败")
	}
	late := writeRead(t, c, wire.MsgLeave, qBody(3, cid))
	if late.ID != wire.MsgReject || fieldU16(t, late.Body, 3) != contract.CodeScene || dir.LiveCount() != 1 {
		t.Fatalf("迟到离开 id=%04x live=%d", late.ID, dir.LiveCount())
	}
	defer c.Close()
}

func TestWestWellOpenMapClosed(t *testing.T) {
	pack := mustPack(t)
	var well *dataspec.NextPlace
	openMaps := 0
	for i := range pack.Places {
		pl := &pack.Places[i]
		if pl.Kind == "map" && pl.Open {
			openMaps++
		}
		if pl.Key == "cave.well" {
			well = pl
		}
	}
	if openMaps != 1 || well == nil || well.Name != "西井" || !well.Open {
		t.Fatalf("西井=%v openMaps=%d", well, openMaps)
	}
	if _, ok := pack.Maps["cave"]; ok {
		t.Fatal("未开放地图不应进入构造集")
	}
	if _, ok := pack.Maps["grassland"]; ok {
		t.Fatal("平原整图不进构造集")
	}
}

func mustPack(t *testing.T) *dataspec.NextPack {
	t.Helper()
	pack, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	return pack
}

func openDB(t *testing.T) (*nxstore.DB, *directory.Directory) {
	t.Helper()
	dir := t.TempDir()
	if err := nxstore.Init(dir, "next"); err != nil {
		t.Fatal(err)
	}
	db, err := nxstore.Open(dir, "next")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db, directory.New(db)
}

func listen(t *testing.T, pack *dataspec.NextPack, dir *directory.Directory) *gate.NxServer {
	t.Helper()
	srv, err := gate.ListenNx(gate.NxConfig{
		World: "next", Maps: "royalia", Addr: "127.0.0.1:0", Pack: pack, Dir: dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	return srv
}

func dial(t *testing.T, addr string) net.Conn {
	t.Helper()
	c, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func hello(t *testing.T, c net.Conn) {
	t.Helper()
	writeFrame(t, c, wire.MsgHello, 1, u16Body(1, contract.NextWire))
	welcome := readFrame(t, c)
	if welcome.ID != wire.MsgWelcome {
		t.Fatalf("welcome %04x", welcome.ID)
	}
	var b wire.Builder
	_ = b.Str(1, "next")
	b.U16(2, contract.NextWire)
	b.U32(3, contract.RequiredCaps)
	body, _ := b.Bytes()
	ready := writeRead(t, c, wire.MsgCaps, body)
	if ready.ID != wire.MsgReady {
		t.Fatalf("ready %04x", ready.ID)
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

func selectBody(cid, rev int64, take bool) []byte {
	var b wire.Builder
	b.Q(2, rev)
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

func writeRead(t *testing.T, c net.Conn, id uint16, body []byte) wire.Frame {
	t.Helper()
	writeFrame(t, c, id, 1, body)
	return readFrame(t, c)
}

func writeFrame(t *testing.T, c net.Conn, id, seq uint16, body []byte) {
	t.Helper()
	frame, err := wire.Encode(id, seq, body)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Write(frame); err != nil {
		t.Fatal(err)
	}
}

var frameRest sync.Map

func readFrame(t *testing.T, c net.Conn) wire.Frame {
	t.Helper()
	buf := restOf(c)
	tmp := make([]byte, 1024)
	for {
		f, n, err := wire.Decode(buf)
		if err == nil {
			keepRest(c, buf[n:])
			return f
		}
		if err != wire.ErrShort {
			t.Fatal(err)
		}
		_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
		rn, rerr := c.Read(tmp)
		if rn > 0 {
			buf = append(buf, tmp[:rn]...)
		}
		if rerr != nil {
			keepRest(c, buf)
			t.Fatal(rerr)
		}
	}
}

func restOf(c net.Conn) []byte {
	v, ok := frameRest.Load(c)
	if !ok {
		return nil
	}
	return append([]byte(nil), v.([]byte)...)
}

func keepRest(c net.Conn, b []byte) {
	if len(b) == 0 {
		frameRest.Delete(c)
		return
	}
	frameRest.Store(c, append([]byte(nil), b...))
}

func mustParse(t *testing.T, body []byte) []wire.Field {
	t.Helper()
	fs, err := wire.Parse(body)
	if err != nil {
		t.Fatal(err)
	}
	return fs
}

func fieldMap(t *testing.T, body []byte) map[byte]wire.Field {
	t.Helper()
	return wire.FieldMap(mustParse(t, body))
}

func fieldU8(t *testing.T, body []byte, tag byte) byte {
	t.Helper()
	f := fieldMap(t, body)[tag]
	if len(f.Val) != 1 {
		t.Fatalf("tag %d 不是 u8", tag)
	}
	return f.Val[0]
}

func fieldU16(t *testing.T, body []byte, tag byte) int {
	t.Helper()
	v, ok := wire.U16(fieldMap(t, body)[tag])
	if !ok {
		t.Fatalf("tag %d 不是 u16", tag)
	}
	return int(v)
}

func fieldU32(t *testing.T, body []byte, tag byte) uint32 {
	t.Helper()
	v, ok := wire.U32(fieldMap(t, body)[tag])
	if !ok {
		t.Fatalf("tag %d 不是 u32", tag)
	}
	return v
}

func fieldQ(t *testing.T, body []byte, tag byte) int64 {
	t.Helper()
	m := fieldMap(t, body)
	lo, ok1 := wire.U32(m[tag])
	hi, ok2 := wire.U32(m[tag+1])
	if !ok1 || !ok2 {
		t.Fatalf("tag %d 不是 q", tag)
	}
	return contract.JoinQ(lo, hi)
}

func bytes16(b byte) []byte {
	out := make([]byte, 16)
	for i := range out {
		out[i] = b
	}
	return out
}
