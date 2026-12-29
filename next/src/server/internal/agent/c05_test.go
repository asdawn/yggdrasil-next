// P6 C0-5 端到端：玩家自己改口令（验旧口令→轮换 token→新口令能重登）与注销（口令+打字确认）。
// 判据：没有我们插手，用户能改口令并重新登录。store 层口径在 account/c05_test.go。
package agent_test

import (
	"testing"
	"time"

	"reliquia/server/internal/gen"
	"reliquia/server/internal/tlv"
	"reliquia/server/internal/world"
)

// nextAuthFrame 窗口内只挑"自助相关"的四类帧，其余（每 tick 的 sync/bag）丢弃。
// 写循环读取而不是 recv 一帧：在世界的会话一直在推流量，"下一帧=回执"这个假设不存在。
func nextAuthFrame(c *client, d time.Duration) (uint16, any) {
	c.t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		c.conn.SetReadDeadline(deadline)
		id, _, _, body, err := tlv.ReadFrame(c.conn)
		if err != nil {
			return 0, nil // 超时/EOF：调用方按"没等到"处理
		}
		switch id {
		case gen.MsgError, gen.MsgAccountState, gen.MsgAuthOk, gen.MsgKick:
			return id, decodeMsg(id, body)
		}
	}
	return 0, nil
}

func sendPasswd(t *testing.T, c *client, old, newPass string) {
	t.Helper()
	c.send(gen.MsgPasswd, &gen.Passwd{Old: old, New: newPass})
}

func sendClose(t *testing.T, c *client, pass, word string) {
	t.Helper()
	c.send(gen.MsgCloseAccount, &gen.CloseAccount{Pass: pass, Word: word})
}

// mustAccountState 等到一条 account_state（超时即失败），并按 kind 断言。
func mustAccountState(t *testing.T, c *client, wantKind uint8) *gen.AccountState {
	t.Helper()
	id, m := nextAuthFrame(c, 4*time.Second)
	if id != gen.MsgAccountState {
		t.Fatalf("应收到 account_state(kind=%d)，got id=0x%04x %+v", wantKind, id, m)
	}
	as := m.(*gen.AccountState)
	if as.Kind != wantKind {
		t.Fatalf("account_state.kind=%d，期望 %d（text=%q）", as.Kind, wantKind, as.Text)
	}
	return as
}

func mustErrCode(t *testing.T, c *client, want uint16, why string) {
	t.Helper()
	id, m := nextAuthFrame(c, 4*time.Second)
	if id != gen.MsgError {
		t.Fatalf("%s：应收到 error %d，got id=0x%04x %+v", why, want, id, m)
	}
	if e := m.(*gen.Error); e.Code != want {
		t.Fatalf("%s：错误码应为 %d，got %d（%s）", why, want, e.Code, e.Message)
	}
}

func TestC05PasswdSelfService(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	addr, _, accts, stop := startGateAuth(t, s, nil)
	defer stop()

	// 未登录就改密：给"请先登录"而不是断线（客户端可能在欢迎屏就点了按钮）
	x := helloAuth(t, addr, "pre", "Alice")
	sendPasswd(t, x, "whatever", "new-pass-2")
	mustErrCode(t, x, gen.ErrAuthNeeded, "未登录改密")
	x.conn.Close()

	a := helloAuth(t, addr, "owner", "Alice")
	ao := register(t, a, "Alice", "old-pass-1")
	enterB1(t, a, "Alice", 1)

	// 旧口令不对 → err28，且不改任何东西（token 原样可用）
	sendPasswd(t, a, "guess-me", "new-pass-2")
	mustErrCode(t, a, gen.ErrBadPassword, "旧口令错")
	sendPasswd(t, a, "old-pass-1", "old-pass-1")
	mustErrCode(t, a, gen.ErrBadPassword, "新旧相同")
	if r, _ := accts.Get("alice"); r.Token != ao.Token {
		t.Fatal("两次失败的改密把 token 动了（玩家会被莫名踢下线）")
	}

	sendPasswd(t, a, "old-pass-1", "new-pass-2")
	as := mustAccountState(t, a, 1)
	if as.Token == "" || as.Token == ao.Token {
		t.Fatalf("改密成功应下发轮换后的新 token：len=%d", len(as.Token))
	}
	if as.TokenVer != ao.TokenVer+1 || as.Text == "" {
		t.Fatalf("token_ver/文案不对：ver=%d text=%q", as.TokenVer, as.Text)
	}

	// 旧 token 免密重连必须失效（这是"其它端被踢下来"的唯一凭据）
	b := helloAuth(t, addr, "old-token", "Alice")
	b.send(gen.MsgLogin, &gen.Login{Name: "Alice", Token: ao.Token})
	mustErrCode(t, b, gen.ErrBadPassword, "旧 token 免密")
	b.conn.Close()

	// 判据本体：新口令能重新登录
	c2 := helloAuth(t, addr, "new-pass", "Alice")
	c2.send(gen.MsgLogin, &gen.Login{Name: "Alice", Pass: "new-pass-2"})
	id, m := nextAuthFrame(c2, 4*time.Second)
	if id != gen.MsgAuthOk {
		t.Fatalf("新口令登录应 auth_ok，got id=0x%04x %+v", id, m)
	}
	if ok := m.(*gen.AuthOk); ok.TokenVer != as.TokenVer+1 || ok.Token == as.Token {
		t.Fatalf("口令登录应再轮换一次 token：ver=%d（改密后 %d）same_token=%v", ok.TokenVer, as.TokenVer, ok.Token == as.Token)
	}
	c2.conn.Close()
	a.conn.Close()
}

func TestC05CloseAccountNeedsTwoConfirmations(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	addr, mgr, accts, stop := startGateAuth(t, s, nil)
	defer stop()

	a := helloAuth(t, addr, "owner", "Bob")
	ao := register(t, a, "Bob", "bob-pass-1")
	enterB1(t, a, "Bob", 1)
	// 先掉一次线：SUSPENDED 落盘（world/suspend.go），这样"删档"断言删的是一个真存在过的存档。
	// 顺带盖住最难受的那种玩家：练完级直接关窗口，第二天想注销——人在接管表里。
	a.conn.Close()
	waitCharSaved(t, mgr, "Bob")

	b := helloAuth(t, addr, "re", "Bob")
	b.send(gen.MsgLogin, &gen.Login{Name: "Bob", Token: ao.Token})
	if id, m := nextAuthFrame(b, 4*time.Second); id != gen.MsgAuthOk {
		t.Fatalf("同 token 免密重连应成功接管，got id=0x%04x %+v", id, m)
	}
	enterB1(t, b, "Bob", 1)

	// 确认串不对（打错名字）→ err42，账号与存档都不动
	sendClose(t, b, "bob-pass-1", "Bobby")
	mustErrCode(t, b, gen.ErrCloseConfirm, "确认串不符")
	// 串对了但口令错 → err28，仍然不删
	sendClose(t, b, "wrong-pass", " BOB ")
	mustErrCode(t, b, gen.ErrBadPassword, "口令错")
	if _, ok := accts.Get("bob"); !ok {
		t.Fatal("失败的注销把账号删了")
	}
	if mgr.CharMapKey("Bob") == "" {
		t.Fatal("失败的注销动了角色存档")
	}

	sendClose(t, b, "bob-pass-1", " BOB ")
	as := mustAccountState(t, b, 2)
	if as.Token != "" {
		t.Fatal("注销回执不该带 token")
	}
	// 随后是"账号已注销"的错误帧 + 断连（客户端据此停自动重连）
	mustErrCode(t, b, gen.ErrAuthFailed, "注销后断连")
	if id, m := nextAuthFrame(b, 2*time.Second); id != 0 {
		t.Fatalf("注销后连接应结束，还收到 0x%04x %+v", id, m)
	}
	if _, ok := accts.Get("bob"); ok {
		t.Fatal("账号记录还在表里")
	}
	// 这条是"先摘实体、后删档"的顺序锚：反过来 actor 的收尾落盘会把档写回来
	if got := mgr.CharMapKey("Bob"); got != "" {
		t.Fatalf("角色存档没删干净（还能读到 map_key=%q）", got)
	}
	// 注销过的昵称：登录说"没有账号"，而不是"口令错"——玩家据此知道自己是真注销了
	c2 := helloAuth(t, addr, "after", "Bob")
	c2.send(gen.MsgLogin, &gen.Login{Name: "Bob", Pass: "bob-pass-1"})
	mustErrCode(t, c2, gen.ErrAccountUnknown, "注销后重登")
	c2.conn.Close()
}

// waitCharSaved 等 SUSPENDED 落盘真的把存档写出来（异步，最长 3s）。
func waitCharSaved(t *testing.T, mgr *world.Manager, cred string) {
	t.Helper()
	for i := 0; i < 60; i++ {
		if mgr.CharMapKey(cred) != "" {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("掉线后 %s 的存档始终没落盘（后面「删档」的断言就没有意义了）", cred)
}
