// P6 C0-1 传输安全验收：TLS 口端到端能进场、明文探测打不死监听器、
// 握手超时会归还连接名额、-require-tls 的地址判定不放过 ":7777"。
//
// 这四条各自对应一个真实故障形状：
//   - 端到端     ：只测"握手成功"不够，口令/register 才是我们要保护的那一帧。
//   - 明文探测   ：naive 写法（tls.NewListener + Accept err 即 return）在这里必炸，
//     而且炸完明文口还活着，看起来"服务正常"，实际 PC 端全连不上。
//   - 握手超时   ：不设 deadline 的话，半开连接绕过 -max-conns 且永远占 fd。
//   - 地址判定   ：`-listen :7777` 的人以为自己在本机跑，其实绑的是 0.0.0.0。
package agent_test

import (
	"crypto/tls"
	"log"
	"net"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"reliquia/server/internal/account"
	"reliquia/server/internal/agent"
	"reliquia/server/internal/gate"
	"reliquia/server/internal/gen"
	"reliquia/server/internal/selfcert"
	"reliquia/server/internal/tlv"
	"reliquia/server/internal/world"
)

// c0Bundle 签一套本地证书（localhost + 127.0.0.1），返回内容与目录。
func c0Bundle(t *testing.T) (*selfcert.Bundle, string) {
	t.Helper()
	b, err := selfcert.Generate([]string{"localhost", "127.0.0.1"}, 30)
	if err != nil {
		t.Fatalf("selfcert.Generate: %v", err)
	}
	dir := t.TempDir()
	if err := b.Write(dir); err != nil {
		t.Fatalf("Write: %v", err)
	}
	// 0600 这条只在 Linux（部署目标）上断言：Windows 的 Go 把模式位映射到只读属性，
	// 实测写 0600 回读是 0666，本机跑会一直假红。Linux 上这是"能不能被人读走私钥"的真判据。
	if st, err := os.Stat(b.KeyPath); err == nil && runtime.GOOS != "windows" && st.Mode().Perm()&0o077 != 0 {
		t.Errorf("server.key 权限 %o，应为 0600（拿到它就能冒充服务器）", st.Mode().Perm())
	}
	return b, dir
}

// c0Gate 起一个"明文口 + 账号表"的 gate（与内测部署同形状，不是空壳）。
// 返回 sink 而不是 *log.Logger：断言要看的是落进 sink 的行（与 b1/b2 同一套写法）。
func c0Gate(t *testing.T, maxConns int) (*gate.Gate, *world.Manager, *account.Store, *lineSink) {
	t.Helper()
	sink := &lineSink{}
	lg := log.New(sink, "reliquia ", 0)
	var spec dataspecLoader
	s := spec.load(t)
	mgr := world.NewManager(world.ManagerOptions{
		Spec: s, Keys: []string{"royalia", "grassland"}, AllowGM: true, SaveDir: t.TempDir(), Logger: lg,
	})
	as, err := account.Open(t.TempDir() + "/accounts.json")
	if err != nil {
		t.Fatalf("account.Open: %v", err)
	}
	g, err := gate.Listen("127.0.0.1:0", s, mgr, agent.Options{
		AllowGM: true, Accounts: as, TopLogin: true, MaxConns: maxConns,
		HelloTimeout: 20 * time.Second, IdleTimeout: 20 * time.Second,
	}, lg)
	if err != nil {
		t.Fatalf("gate.Listen: %v", err)
	}
	return g, mgr, as, sink
}

// c0DialTLS 用 CA 锚（不是 InsecureSkipVerify）连 TLS 口——验不过就等于没测。
func c0DialTLS(t *testing.T, addr string, b *selfcert.Bundle) *client {
	t.Helper()
	pool, err := b.Pool()
	if err != nil {
		t.Fatalf("Pool: %v", err)
	}
	c, err := tls.Dial("tcp", addr, &tls.Config{RootCAs: pool, ServerName: "localhost"})
	if err != nil {
		t.Fatalf("tls.Dial %s: %v", addr, err)
	}
	return &client{t: t, conn: c, name: "tls"}
}

func c0WaitConns(t *testing.T, cond func() bool, why string) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("等待超时：%s", why)
}

func TestC0TLSEndToEnd(t *testing.T) {
	b, dir := c0Bundle(t)
	g, mgr, as, lg := c0Gate(t, 8)
	defer func() { g.Close(); mgr.StopAll() }()

	if err := g.AddTLS("127.0.0.1:0", dir+"/server.crt", dir+"/server.key", 3*time.Second); err != nil {
		t.Fatalf("AddTLS: %v", err)
	}
	if !g.TLSEnabled() || g.TLSAddr() == "" {
		t.Fatalf("TLSEnabled=%v addr=%q", g.TLSEnabled(), g.TLSAddr())
	}
	if g.TLSAddr() == g.Addr() {
		t.Fatalf("TLS 口与明文口同址 %s（两个监听必须分开，否则明文轨没法留给固件）", g.TLSAddr())
	}

	c := c0DialTLS(t, g.TLSAddr(), b)
	defer c.conn.Close()
	c.send(gen.MsgHello, &gen.Hello{ProtoVer: uint16(gen.ProtoVer), Cred: "tls-user", Ver: "test-cli"})
	_, m := c.waitFor(2*time.Second, func(id uint16, msg any) bool { return id == gen.MsgWelcome })
	if w := m.(*gen.Welcome); w.AuthMode != 1 {
		t.Fatalf("TLS 连上的 welcome.auth_mode=%d，应为 1（账号模式不因传输加密而退化）", w.AuthMode)
	}
	// 这一条才是 C0-1 的靶心：口令必须只在加密通道上出现。
	ok := register(t, c, "TlsGuy", "tls-pass-1")
	if ok.Name != "TlsGuy" || len(ok.Token) < 32 {
		t.Fatalf("auth_ok over TLS 异常：%+v", ok)
	}
	if self := enterB1(t, c, "TlsGuy", 1); self.Eid == 0 {
		t.Fatal("TLS 连接 char_enter 后没拿到实体")
	}
	if g.TLSConns() != 1 {
		t.Errorf("TLSConns=%d，应为 1", g.TLSConns())
	}
	if as.Count() != 1 {
		t.Errorf("账号表计数=%d，应为 1（注册真的落到了 TLS 那条连接上）", as.Count())
	}
	if strings.Contains(lg.String(), "口令") || strings.Contains(lg.String(), "tls-pass-1") {
		t.Error("日志里出现了口令明文——注册路径不得把 pass 写进日志")
	}

	// 断开后 TLS 计数必须归还：漏减会让 /stats 的连接数永远虚高（B6 在明文口上
	// 因 defer 实参提前求值吃过同形状的亏，这里是同一个坑的另一种写法）。
	c.conn.Close()
	c0WaitConns(t, func() bool { return g.TLSConns() == 0 && g.Conns() == 0 },
		"关闭 TLS 连接后 tlsConns/conns 未归零")
	if !strings.Contains(lg.String(), "TLS gate listening") {
		t.Errorf("日志缺 TLS 口留痕：%s", lg.String())
	}
}

func TestC0TLSPlainProbeDoesNotKillListener(t *testing.T) {
	b, dir := c0Bundle(t)
	g, mgr, _, lg := c0Gate(t, 8)
	defer func() { g.Close(); mgr.StopAll() }()
	if err := g.AddTLS("127.0.0.1:0", dir+"/server.crt", dir+"/server.key", 3*time.Second); err != nil {
		t.Fatal(err)
	}

	// 拿明文 TLV 帧喂 TLS 口（扫描器/连错端口的人就是这个行为）。
	raw, err := net.Dial("tcp", g.TLSAddr())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	f, _ := tlv.AppendFrame(nil, gen.MsgHello, 0, 1, (&gen.Hello{ProtoVer: uint16(gen.ProtoVer), Cred: "probe"}).EncodeBody())
	_ = raw.SetWriteDeadline(time.Now().Add(time.Second))
	_, _ = raw.Write(f)
	buf := make([]byte, 32)
	_ = raw.SetReadDeadline(time.Now().Add(3 * time.Second))
	if n, rerr := raw.Read(buf); rerr == nil && n > 0 {
		t.Errorf("明文探测竟然读到了 %d 字节下行（TLS 口不该回业务帧）", n)
	}
	_ = raw.Close()

	c0WaitConns(t, func() bool { return g.TLSFailures() >= 1 }, "明文探测未被计入手势失败数")
	if g.Conns() != 0 {
		t.Errorf("握手失败后 conns=%d，应归还为 0", g.Conns())
	}
	// 关键：监听器还活着，正经 TLS 客户端照常进场
	c := c0DialTLS(t, g.TLSAddr(), b)
	defer c.conn.Close()
	c.send(gen.MsgHello, &gen.Hello{ProtoVer: uint16(gen.ProtoVer), Cred: "after-probe"})
	if _, m := c.waitFor(2*time.Second, func(id uint16, msg any) bool { return id == gen.MsgWelcome }); m == nil {
		t.Fatal("探测之后 TLS 口不再回 welcome（监听器被一次握手失败打死）")
	}
	if txt := lg.String(); !strings.Contains(txt, "TLS 握手失败") {
		t.Errorf("日志缺握手失败留痕：%s", txt)
	}
}

func TestC0TLSHandshakeTimeoutReleasesSlot(t *testing.T) {
	b, dir := c0Bundle(t)
	g, mgr, _, _ := c0Gate(t, 2) // 上限 2：握手挂着不放就会把口占死
	defer func() { g.Close(); mgr.StopAll() }()
	if err := g.AddTLS("127.0.0.1:0", dir+"/server.crt", dir+"/server.key", 400*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	var keep []net.Conn
	for i := 0; i < 2; i++ {
		c, err := net.Dial("tcp", g.TLSAddr()) // 只连不发：模拟半开/Syn 后不动
		if err != nil {
			t.Fatalf("dial %d: %v", i, err)
		}
		keep = append(keep, c)
	}
	c0WaitConns(t, func() bool { return g.Conns() == 0 && g.TLSFailures() >= 2 },
		"握手超时后连接名额未归还（conns="+strconv.Itoa(int(g.Conns()))+" fail="+strconv.Itoa(int(g.TLSFailures()))+"）")
	for _, c := range keep {
		_ = c.Close()
	}
	// 名额归还的证明：现在还能正常握手并进场（必须用同一套证书——AddTLS 已经把
	// 证书读进内存了，这时再往 dir 里换证书只会让"客户端锚"和"服务端叶"对不上）
	c := c0DialTLS(t, g.TLSAddr(), b)
	defer c.conn.Close()
	c.send(gen.MsgHello, &gen.Hello{ProtoVer: uint16(gen.ProtoVer), Cred: "free-slot"})
	if _, m := c.waitFor(2*time.Second, func(id uint16, msg any) bool { return id == gen.MsgWelcome }); m == nil {
		t.Fatal("两个超时连接把口占死后，正经 TLS 客户端连不上")
	}
}

func TestC0PlainAddrAllowed(t *testing.T) {
	cases := []struct {
		addr  string
		req   bool
		valid bool
		why   string
	}{
		{"127.0.0.1:7777", true, true, "回环，只影响本机"},
		{"localhost:7777", true, true, "localhost 等价回环"},
		{":7777", true, false, "空 host = 绑所有网卡，最容易误以为安全的一种写法"},
		{"0.0.0.0:7777", true, false, "明确全网卡"},
		{"192.168.1.20:7777", true, false, "局域网地址"},
		{"[::1]:7777", true, true, "IPv6 回环"},
		{"[::]:7777", true, false, "IPv6 任意地址"},
		{"0.0.0.0:7777", false, true, "未开 require-tls 就不拦（开发期默认行为不变）"},
	}
	for _, c := range cases {
		err := gate.PlainAddrAllowed(c.addr, c.req)
		if (err == nil) != c.valid {
			t.Errorf("PlainAddrAllowed(%q, requireTLS=%v) err=%v，期望 valid=%v（%s）", c.addr, c.req, err, c.valid, c.why)
		}
	}
	// 回环判定的独立锚：IsLoopbackAddr 与上面必须一致，否则 WARN 逻辑在骗人
	for addr, want := range map[string]bool{
		"127.0.0.1:7777": true, "localhost:7777": true, "[::1]:1": true,
		":7777": false, "0.0.0.0:7777": false, "10.0.0.5:7777": false,
	} {
		if got := gate.IsLoopbackAddr(addr); got != want {
			t.Errorf("IsLoopbackAddr(%q)=%v，应为 %v", addr, got, want)
		}
	}
}

func TestC0AddTLSBadInputs(t *testing.T) {
	g, mgr, _, _ := c0Gate(t, 8)
	defer func() { g.Close(); mgr.StopAll() }()

	// 证书文件不存在：要说清是哪两个文件，而不是 crypto 层的 open 错误
	if err := g.AddTLS("127.0.0.1:0", "nope.crt", "nope.key", 0); err == nil ||
		!strings.Contains(err.Error(), "nope.crt") {
		t.Fatalf("缺证书时错误信息不可用：%v", err)
	}
	// 证书/私钥不配对：LoadX509KeyPair 会报，不能悄悄起一个"开了 TLS 但没人连得上"的服
	_, dir := c0Bundle(t)
	b2, err := selfcert.Generate([]string{"localhost"}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if err := b2.Write(dir); err != nil { // 覆盖 cert 但留旧 key？Write 会两个都写，故手工错配
		t.Fatal(err)
	}
	b3, err := selfcert.Generate([]string{"localhost"}, 10)
	if err != nil {
		t.Fatal(err)
	}
	mixed := dir + "/mixed.crt"
	mixedKey := dir + "/mixed.key"
	if err := os.WriteFile(mixed, b2.Cert, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mixedKey, b3.Key, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := g.AddTLS("127.0.0.1:0", mixed, mixedKey, 0); err == nil {
		t.Fatal("证书与私钥不配对却启动成功（客户端只会看到连不上，且没有一句人话）")
	}
	if g.TLSEnabled() {
		t.Error("AddTLS 失败后不应留下半开状态")
	}
}
