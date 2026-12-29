// gate_c3_test.go — C3 补测：连接闸门的**下行语义**与 TLS 口的**抗探测**。
//
// 与 agent 包 TestB2GateConnCap 的分工：那边压"500 并发下不超编"，这里钉
// "被拒的那条连接到底收到了什么"——明文口必须先到一条能看懂的 err31 再断
// （脚本客户端拿不到原因只会疯狂重试），TLS 口反之**绝不能**发明文帧
// （对方还在等握手，明文=握手损坏，玩家读到的是天书报错）。
// 另一半：TLS 口被明文探测打中后监听器必须活着——"一次探测关掉公网口"
// 正是攻击者想要的（明文口还在，服务看起来活着）。
package gate

import (
	"crypto/tls"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"reliquia/server/internal/agent"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/gen"
	"reliquia/server/internal/repo"
	"reliquia/server/internal/selfcert"
	"reliquia/server/internal/tlv"
	"reliquia/server/internal/world"
)

func c3Gate(t *testing.T, maxConns int) (*Gate, *world.Manager) {
	t.Helper()
	var s dataspec.Store
	if err := s.Load(filepath.Join(repo.Root(), "settings", "dataspec")); err != nil {
		t.Fatalf("dataspec: %v", err)
	}
	lg := log.New(io.Discard, "", 0)
	mgr := world.NewManager(world.ManagerOptions{
		Spec: &s, Keys: []string{"royalia"}, AllowGM: true, SaveDir: t.TempDir(), Logger: lg,
	})
	g, err := Listen("127.0.0.1:0", &s, mgr, agent.Options{
		AllowGM: true, MaxConns: maxConns, HelloTimeout: 30 * time.Second, IdleTimeout: 30 * time.Second,
	}, lg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { g.Close(); mgr.StopAll() })
	return g, mgr
}

func TestC3PlainOverflowSendsErr31(t *testing.T) {
	g, _ := c3Gate(t, 1)

	// 第一条占坑（不发 hello，靠 30s hello 超时留在计数里）
	hold, err := net.Dial("tcp", g.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer hold.Close()
	// 等 gate 计数落定
	deadline := time.Now().Add(2 * time.Second)
	for g.Conns() < 1 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if g.Conns() != 1 {
		t.Fatalf("Conns=%d，应 1", g.Conns())
	}

	// 第二条必须收到 err31（带"连接数已满"人话）后被关
	second, err := net.Dial("tcp", g.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	_ = second.SetReadDeadline(time.Now().Add(3 * time.Second))
	msgID, _, _, body, err := tlv.ReadFrame(second)
	if err != nil {
		t.Fatalf("超限连接没拿到帧：%v", err)
	}
	if msgID != gen.MsgError {
		t.Fatalf("下行 %04x，应为 error 帧", msgID)
	}
	var er gen.Error
	er.DecodeBody(body)
	if er.Code != gen.ErrBusy || !contains(er.Message, "已满") {
		t.Errorf("err=%d %q，应为 err31 + 容量文案", er.Code, er.Message)
	}
	// 帧后连接即关：再读应 io.EOF
	if _, _, _, _, err := tlv.ReadFrame(second); err == nil {
		t.Error("err31 后连接未关闭（客户端会挂在半开上）")
	}
	if g.Rejected() != 1 {
		t.Errorf("Rejected=%d，应 1", g.Rejected())
	}
	// 帧读尽后 agent 侧协程收尾，计数应回落
	hold.Close()
	deadline = time.Now().Add(3 * time.Second)
	for g.Conns() > 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if g.Conns() != 0 {
		t.Errorf("连接关闭后 Conns=%d，应归零（onClose 漏还=容量水位假满）", g.Conns())
	}
}

func TestC3TLSOverflowAndProbe(t *testing.T) {
	g, _ := c3Gate(t, 1)

	// 自签证书写到临时目录（SAN=localhost/127.0.0.1，与 server/tls 同源生成器）
	dir := t.TempDir()
	bundle, err := selfcert.Generate([]string{"localhost", "127.0.0.1"}, 3)
	if err != nil {
		t.Fatal(err)
	}
	if err := bundle.Write(dir); err != nil {
		t.Fatal(err)
	}
	tlsAddr := "127.0.0.1:0"
	if err := g.AddTLS(tlsAddr, filepath.Join(dir, "server.crt"), filepath.Join(dir, "server.key"), 2*time.Second); err != nil {
		t.Fatal(err)
	}
	if !g.TLSEnabled() || g.TLSAddr() == "" {
		t.Fatal("AddTLS 后 TLSEnabled/TLSAddr 应就位")
	}

	// 明文口占满名额
	hold, err := net.Dial("tcp", g.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer hold.Close()
	deadline := time.Now().Add(2 * time.Second)
	for g.Conns() < 1 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}

	// TLS 口超限：只关不发（收到任何明文数据都算事故）
	tc, err := net.Dial("tcp", g.TLSAddr())
	if err != nil {
		t.Fatal(err)
	}
	defer tc.Close()
	_ = tc.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, err := tc.Read(make([]byte, 16))
	if n != 0 || err == nil {
		t.Errorf("TLS 超限口读到 %d 字节明文（应直接断，err31 只属于明文口）", n)
	}
	if g.Rejected() != 1 {
		t.Errorf("TLS 拒连应计 Rejected，现 %d", g.Rejected())
	}

	// 腾出名额后，明文探测打 TLS 口 → TLSFailures 涨、监听器活着、真 TLS 还能连
	hold.Close()
	for g.Conns() > 0 && time.Now().Before(deadline.Add(3*time.Second)) {
		time.Sleep(20 * time.Millisecond)
	}
	probe, err := net.Dial("tcp", g.TLSAddr())
	if err != nil {
		t.Fatal(err)
	}
	_, _ = probe.Write([]byte("GET / HTTP/1.1\r\n\r\n")) // 典型扫描器行为
	_ = probe.Close()
	deadline = time.Now().Add(3 * time.Second)
	for g.TLSFailures() < 1 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if g.TLSFailures() < 1 {
		t.Fatal("明文探测未被 TLSFailures 计数")
	}

	pool, err := bundle.Pool()
	if err != nil {
		t.Fatal(err)
	}
	tconn, err := tls.Dial("tcp", g.TLSAddr(), &tls.Config{RootCAs: pool, ServerName: "localhost"})
	if err != nil {
		t.Fatalf("探测后 TLS 口应仍可用，握手失败=监听器被关： %v", err)
	}
	_ = tconn.Close()
}

func contains(s, sub string) bool { return osContains(s, sub) }

// 小垫片：避免测试引 strings 之外更多依赖（保持文件只测 gate）。
func osContains(s, sub string) bool {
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

var _ = os.Stdout // 预留：失败时如需 dump 日志可接上
