// P6 §7 切口 3/4 验收：身份闸门（-strict-auth / -auth-secret）与心跳判死。
// 零值 Options 必须保持开发期放行语义，否则 net_smoke / robot 全链路受影响。
package agent_test

import (
	"crypto/sha256"
	"encoding/hex"
	"net"
	"strings"
	"testing"
	"time"

	"reliquia/server/internal/agent"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/gate"
	"reliquia/server/internal/gen"
	"reliquia/server/internal/tlv"
	"reliquia/server/internal/world"
)

// startGateOpts 带 agent.Options 起 gate（strict-auth / idle-timeout 用例专用）。
func startGateOpts(t *testing.T, s *dataspec.Store, opts agent.Options) (addr string, stop func()) {
	t.Helper()
	mgr := world.NewManager(world.ManagerOptions{
		Spec: s, Keys: []string{"elfwood"}, SaveDir: t.TempDir(), Logger: testLogger(),
	})
	g, err := gate.Listen("127.0.0.1:0", s, mgr, opts, testLogger())
	if err != nil {
		mgr.StopAll()
		t.Fatal(err)
	}
	return g.Addr(), func() { g.Close(); mgr.StopAll() }
}

// hello 发一条登录帧（token 空=首连）。
func hello(c *client, cred, token string) {
	c.send(gen.MsgHello, &gen.Hello{ProtoVer: uint16(gen.ProtoVer), Cred: cred, Token: token})
}

// readErrFrame 读到下一条 error 帧（跳过其它帧）；连接先断或超时返回 nil。
func readErrFrame(c *client, d time.Duration) *gen.Error {
	c.t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		c.conn.SetReadDeadline(deadline)
		id, _, _, body, err := tlv.ReadFrame(c.conn)
		if err != nil {
			return nil
		}
		if id == gen.MsgError {
			var e gen.Error
			e.DecodeBody(body)
			return &e
		}
	}
	return nil
}

// waitClosed 等待服务端断连；返回非 nil 表示超时（连接仍开着）。
func waitClosed(c *client, d time.Duration) error {
	c.t.Helper()
	c.conn.SetReadDeadline(time.Now().Add(d))
	for {
		_, _, _, _, err := tlv.ReadFrame(c.conn)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				return err // 超时=连接还活着
			}
			return nil // EOF / reset = 已断
		}
	}
}

// legacyToken 客户端在无私钥时可自行算出的旧凭证（sha256 口径，P6 前=唯一口径）。
func legacyToken(cred string) string {
	sum := sha256.Sum256([]byte("reliquia-token:" + strings.ToLower(strings.TrimSpace(cred))))
	return hex.EncodeToString(sum[:])[:16]
}

// TestDevModeIgnoresStaleToken：开发模式（无账号表）下旧自报 token 不再有意义——
// 不校验也不放行报错，只是记账；真正的凭证校验在 B1 账号模式（见 b1_test.go）。
func TestDevModeIgnoresStaleToken(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	addr, stop := startGateOpts(t, s, agent.Options{})
	defer stop()

	a := dial(t, addr, "dev")
	hello(a, "alice", "0123456789abcdef")
	_, w := a.waitFor(2*time.Second, func(id uint16, m any) bool { return id == gen.MsgWelcome })
	got := w.(*gen.Welcome)
	if got.Token != legacyToken("alice") && got.Token != "" {
		t.Fatalf("dev 模式 welcome.token 应为空或旧派生值，got %q", got.Token)
	}
	if got.AuthMode != 0 {
		t.Fatalf("无账号表时 auth_mode 应为 0，got %d", got.AuthMode)
	}
	// 未登录也能 char_enter（开发链路）
	a.send(gen.MsgCharEnter, &gen.CharEnter{Name: "alice", Class: 1})
	a.waitFor(3*time.Second, func(id uint16, m any) bool { return id == gen.MsgEntitySelf })
	a.conn.Close()
}

// TestStrictAuthRejectsEmptyCred：-strict-auth（开发模式）下空 cred 直接 err8 断连。
func TestStrictAuthRejectsEmptyCred(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	addr, stop := startGateOpts(t, s, agent.Options{StrictAuth: true})
	defer stop()

	a := dial(t, addr, "nocred")
	hello(a, "  ", "")
	er := readErrFrame(a, 2*time.Second)
	if er == nil || er.Code != 8 {
		t.Fatalf("want err8, got %+v", er)
	}
	if er.Message == "" {
		t.Fatal("err8 必须带可读原因（客户端 toast 直接显示）")
	}
	if err := waitClosed(a, 2*time.Second); err != nil {
		t.Fatalf("rejected conn not closed: %v", err)
	}
}

// TestStrictAuthBindsCharName：hello.cred=alice 却进场 Bob → err8（否则任何人可读写他人存档）。
func TestStrictAuthBindsCharName(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	addr, stop := startGateOpts(t, s, agent.Options{StrictAuth: true})
	defer stop()

	a := dial(t, addr, "spoofer")
	hello(a, "alice", "")
	a.waitFor(2*time.Second, func(id uint16, m any) bool { return id == gen.MsgWelcome })
	a.send(gen.MsgCharEnter, &gen.CharEnter{Name: "Bob", Class: 1})
	er := readErrFrame(a, 2*time.Second)
	if er == nil || er.Code != 8 {
		t.Fatalf("want err8 for name mismatch, got %+v", er)
	}

	// 同名的大小写/首尾空白差异必须放行（客户端 cred=角色名，历史用例是 alice/Alice）
	b := dial(t, addr, "ok")
	hello(b, " Alice ", "")
	b.waitFor(2*time.Second, func(id uint16, m any) bool { return id == gen.MsgWelcome })
	b.send(gen.MsgCharEnter, &gen.CharEnter{Name: "Alice", Class: 1})
	b.waitFor(3*time.Second, func(id uint16, m any) bool { return id == gen.MsgEntitySelf })
	b.conn.Close()
}

// TestHelloTimeoutDropsSilentConn：只建 TCP 不发 hello → HelloTimeout 后服务端断连。
func TestHelloTimeoutDropsSilentConn(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	addr, stop := startGateOpts(t, s, agent.Options{HelloTimeout: 200 * time.Millisecond})
	defer stop()

	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, _, _, _, err := tlv.ReadFrame(c); err == nil {
		t.Fatal("silent conn received a frame")
	} else if ne, ok := err.(net.Error); ok && ne.Timeout() {
		t.Fatalf("silent conn still open after hello timeout: %v", err)
	}
}

// TestIdleTimeoutReleasesHalfOpen：认证后静默 → IdleTimeout 判死，且走的是托管离场
// （同 cred 重连接管同一实体，eid 不变）——不是僵在图里、也不是直接删档。
func TestIdleTimeoutReleasesHalfOpen(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	s.Get().Config.Session.SuspendTTL = 300 // 托管窗口拉长，便于验证接管
	addr, stop := startGateOpts(t, s, agent.Options{IdleTimeout: 300 * time.Millisecond})
	defer stop()

	a := dial(t, addr, "halfopen")
	hello(a, "carol", "")
	a.waitFor(2*time.Second, func(id uint16, m any) bool { return id == gen.MsgWelcome })
	a.send(gen.MsgCharEnter, &gen.CharEnter{Name: "carol", Class: 1})
	_, self := a.waitFor(3*time.Second, func(id uint16, m any) bool { return id == gen.MsgEntitySelf })
	eid := self.(*gen.EntitySelf).Eid

	if err := waitClosed(a, 3*time.Second); err != nil {
		t.Fatalf("idle conn not released: %v", err)
	}

	b := dial(t, addr, "recon")
	hello(b, "carol", "")
	b.waitFor(2*time.Second, func(id uint16, m any) bool { return id == gen.MsgWelcome })
	b.send(gen.MsgCharEnter, &gen.CharEnter{Name: "carol", Class: 1})
	_, self2 := b.waitFor(3*time.Second, func(id uint16, m any) bool { return id == gen.MsgEntitySelf })
	if got := self2.(*gen.EntitySelf).Eid; got != eid {
		t.Fatalf("接管失败：重连 eid %08x != 原 %08x（判死走了错误离场路径）", got, eid)
	}
	b.conn.Close()
}
