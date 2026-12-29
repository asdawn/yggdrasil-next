package agent_test

// P6 C4 封禁管理面（TODO 判据"封一个号，他重登进不来且有文案"）。
// 口径钉死四条：
//   ① GM `ban <账号名>` → 在线端立刻吃 kick reason=3（封禁），进度挂起落盘；
//   ② 账号表落 banned:true（重启读回同一字段=封禁跨重启生效）；
//   ③ 封禁期间口令登录与 token 免密登录都被 err44（ErrBanned）挡下，带人话文案；
//   ④ `unban` → 原凭证恢复可用（封禁不删档不销毁口令），审计留 kind=ban 两行。

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"reliquia/server/internal/account"
	"reliquia/server/internal/agent"
	"reliquia/server/internal/audit"
	"reliquia/server/internal/gate"
	"reliquia/server/internal/gen"
	"reliquia/server/internal/world"
)

func TestC4BanUnbanFlow(t *testing.T) {
	var spec dataspecLoader
	ds := spec.load(t)
	adir := t.TempDir()
	au, auErr := audit.New(adir)
	if auErr != nil {
		t.Fatal(auErr)
	}
	defer au.Close()

	as, err := account.Open(filepath.Join(t.TempDir(), "accounts.json"))
	if err != nil {
		t.Fatal(err)
	}
	lg := testLogger()
	mgr := world.NewManager(world.ManagerOptions{
		Spec: ds, Keys: []string{"royalia", "elfwood"}, AllowGM: true,
		SaveDir: t.TempDir(), Logger: lg, Audit: au,
	})
	defer mgr.StopAll()
	online := agent.NewOnlineRegistry()
	g, err := gate.Listen("127.0.0.1:0", ds, mgr, agent.Options{
		AllowGM: true, Accounts: as, Online: online, TopLogin: true,
		IdleTimeout: 30 * time.Second, HelloTimeout: 5 * time.Second, BuildVer: "test",
	}, lg)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	// 与 main.go 同一形状的 Ban 钩子（写表 → 踢在线 → 审计）。
	mgr.SetOpsHooks(world.OpsHooks{Ban: func(name string, on bool) (string, error) {
		rec, err := as.SetBanned(name, on)
		if err != nil {
			return "", err
		}
		kicked := false
		if on {
			kicked = online.Kick(rec.Name, 3, "账号已被封禁（有误请联系管理员）")
		}
		au.Ev("ban", rec.Display, map[string]any{"on": on, "kicked": kicked})
		return fmt.Sprintf("已%s %s（在线踢下线=%v）", map[bool]string{true: "封禁", false: "解封"}[on], rec.Display, kicked), nil
	}})

	// GM 与受害者都进场。
	gmc := helloAuth(t, g.Addr(), "ban-gm", "Admin")
	register(t, gmc, "Admin", "hunter22")
	enterB1(t, gmc, "Admin", 1)
	vic := helloAuth(t, g.Addr(), "ban-vic", "Victim")
	register(t, vic, "Victim", "hunter22")
	enterB1(t, vic, "Victim", 1)

	// ① ban → 在线端吃 kick reason=3
	gmc.send(gen.MsgGmCmd, &gen.GmCmd{Cmd: "ban Victim"})
	id, m := readFrameWait(vic, 4*time.Second, gen.MsgKick)
	if id != gen.MsgKick {
		t.Fatalf("在线被封者应立刻收到 kick 帧，got id=0x%04x msg=%+v", id, m)
	}
	if k := m.(*gen.Kick); k.Reason != 3 {
		t.Fatalf("封禁踢人应为 reason=3，got %+v", k)
	}
	vic.conn.Close()

	// GM 侧应有 SYS 回执（人话，含"封禁"）。
	if !waitSysChat(t, gmc, "封禁", 4*time.Second) {
		t.Fatal("GM 没收到 ban 的 SYS 回执")
	}

	// ② 账号表落了 banned（= 落盘字段，重启读回同一份）
	rec, ok := as.Get("victim")
	if !ok || !rec.Banned {
		t.Fatalf("账号表未见 banned 位：ok=%v rec=%+v", ok, rec)
	}

	// ③ 口令登录被 err44 挡下
	v2 := helloAuth(t, g.Addr(), "ban-v2", "Victim")
	v2.send(gen.MsgLogin, &gen.Login{Name: "Victim", Pass: "hunter22"})
	if er := readErrFrame(v2, 3*time.Second); er == nil || er.Code != gen.ErrBanned {
		t.Fatalf("封禁期口令登录应 err44，got %+v", er)
	}
	v2.conn.Close()
	// token 免密同样被挡（封禁不是"换个凭证就绕过去"）
	v3 := helloAuth(t, g.Addr(), "ban-v3", "Victim")
	v3.send(gen.MsgLogin, &gen.Login{Name: "Victim", Token: rec.Token})
	if er := readErrFrame(v3, 3*time.Second); er == nil || er.Code != gen.ErrBanned {
		t.Fatalf("封禁期 token 登录应 err44，got %+v", er)
	}
	v3.conn.Close()

	// ④ unban → 原口令直接能登（凭证没被销毁）
	gmc.send(gen.MsgGmCmd, &gen.GmCmd{Cmd: "unban Victim"})
	if !waitSysChat(t, gmc, "解封", 4*time.Second) {
		t.Fatal("GM 没收到 unban 的 SYS 回执")
	}
	if r2, _ := as.Get("victim"); r2.Banned {
		t.Fatal("unban 后账号表仍是 banned")
	}
	v4 := helloAuth(t, g.Addr(), "ban-v4", "Victim")
	v4.send(gen.MsgLogin, &gen.Login{Name: "Victim", Pass: "hunter22"})
	if _, m := v4.waitFor(4*time.Second, func(id uint16, msg any) bool { return id == gen.MsgAuthOk }); m == nil {
		t.Fatal("解封后原口令应能登录")
	}
	v4.conn.Close()

	// 审计：kind=ban 两行（封 + 解），kind=kick reason=3 一行（踢在线那次）。
	if !auditHasKinds(t, adir, []string{"ban", "ban"}, []string{"kick"}) {
		t.Fatal("审计流水缺 ban/kick 事件")
	}
	gmc.conn.Close()
}

// waitSysChat 等到一条包含 sub 的 SYS 聊天回执（GM 指令的答复走 ChatPack Channel=1 SrcName=SYS）。
func waitSysChat(t *testing.T, c *client, sub string, timeout time.Duration) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		_, m := c.waitFor(time.Until(deadline), func(id uint16, msg any) bool {
			if id != gen.MsgChatPack {
				return false
			}
			cp, ok := msg.(*gen.ChatPack)
			return ok && cp.SrcName == "SYS" && contains(cp.Text, sub)
		})
		if m != nil {
			return true
		}
		return false
	}
	return false
}

func contains(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

// auditHasKinds 粗校验：流水里 kind=ban 至少 wantBan 行、kind=kick 至少 wantKick 行。
func auditHasKinds(t *testing.T, dir string, banKinds, kickKinds []string) bool {
	t.Helper()
	fs, err := audit.Files(dir)
	if err != nil {
		t.Fatal(err)
	}
	nBan, nKick := 0, 0
	for _, p := range fs {
		es, _, err := audit.Load(p)
		if err != nil {
			continue
		}
		for _, e := range es {
			switch e.Kind {
			case "ban":
				nBan++
			case "kick":
				nKick++
			}
		}
	}
	return nBan >= len(banKinds) && nKick >= len(kickKinds)
}
