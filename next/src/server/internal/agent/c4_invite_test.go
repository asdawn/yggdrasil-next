package agent_test

// P6 C4：内测白名单邀请码闸门（TODO 判据"非白名单连不上且有明确文案"）。
// 口径钉死三条：
//   ① -invite-codes 非空时，register 缺码/错码 → err43 + 可读文案，且**不落账号**
//     （先验码后建号——顺序反了白名单就成了"随便占坑"接口）；
//   ② 带对码 → 正常 auth_ok(is_new)，与 B1 注册链路无差别；
//   ③ 只挡注册：已建账号 login 不看码（内测中期加码不会把老人锁在门外），
//     flag 不开（InviteCodes 空）时全链路与旧行为逐字节一致（既有 B1 测试就是回归证明）。

import (
	"testing"
	"time"

	"reliquia/server/internal/agent"
	"reliquia/server/internal/gen"
)

func TestC4InviteWhitelist(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	addr, _, accts, stop := startGateAuth(t, s, func(o *agent.Options) {
		o.InviteCodes = []string{"friend-of-frost"}
	})
	defer stop()

	// ① 缺码 → err43，且账号表里不许出现半条记录
	a := helloAuth(t, addr, "inv-a", "NoCode")
	a.send(gen.MsgRegister, &gen.Register{Name: "NoCode", Pass: "hunter22"})
	if er := readErrFrame(a, 2*time.Second); er == nil || er.Code != gen.ErrInviteBad {
		t.Fatalf("无邀请码注册应 err43，got %+v", er)
	}
	if _, ok := accts.Get("nocode"); ok {
		t.Fatal("被拒的注册还是建了号（闸门顺序错了：必须先验码后建号）")
	}

	// ① 错码 → err43
	b := helloAuth(t, addr, "inv-b", "WrongCode")
	b.send(gen.MsgRegister, &gen.Register{Name: "WrongCode", Pass: "hunter22", Invite: "enemy-of-frost"})
	if er := readErrFrame(b, 2*time.Second); er == nil || er.Code != gen.ErrInviteBad {
		t.Fatalf("错邀请码应 err43，got %+v", er)
	}

	// ② 对码 → auth_ok(is_new)，账号落表
	c := helloAuth(t, addr, "inv-c", "Invited")
	c.send(gen.MsgRegister, &gen.Register{Name: "Invited", Pass: "hunter22", Invite: "friend-of-frost"})
	_, m := c.waitFor(4*time.Second, func(id uint16, msg any) bool { return id == gen.MsgAuthOk })
	ao, ok := m.(*gen.AuthOk)
	if !ok || ao.IsNew != 1 || ao.Name != "Invited" {
		t.Fatalf("带对码应正常建号，got %+v ok=%v", m, ok)
	}
	if _, ok := accts.Get("invited"); !ok {
		t.Fatal("对码注册没落账号表")
	}

	// ③ 已建账号 login 不看码（白名单只挡"进新人"，不锁"老人回家"）
	d := helloAuth(t, addr, "inv-d", "Invited")
	d.send(gen.MsgLogin, &gen.Login{Name: "Invited", Pass: "hunter22"})
	if _, m := d.waitFor(4*time.Second, func(id uint16, msg any) bool { return id == gen.MsgAuthOk }); m == nil {
		t.Fatal("老账号无码登录被挡了（闸门越界：只该挡 register）")
	}

	a.conn.Close()
	b.conn.Close()
	c.conn.Close()
	d.conn.Close()
}
