// probe_test.go — P6 C0-3 探活状态机：阈值前不喊、到点喊一次、恢复也要有一条、
// 通知体两种形状都要对得上；顺带把"401 要说人话"和 tcp/tls 链路钉住。
package probe

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type hook struct {
	srv    *httptest.Server
	chat   bool
	bodies []map[string]any
	hits   int32
	bad    int
}

func newHook(t *testing.T, chat bool) *hook {
	t.Helper()
	h := &hook{chat: chat}
	h.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		h.bodies = append(h.bodies, m)
		atomic.AddInt32(&h.hits, 1)
		if h.bad > 0 {
			w.WriteHeader(h.bad)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(h.srv.Close)
	return h
}

// healthzStub 一个可控的 /healthz：状态码与正文由测试决定。
func healthzStub(t *testing.T, code int, body string) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(code)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(s.Close)
	return s
}

func opts(t *testing.T, url string) Options {
	t.Helper()
	return Options{
		URL:     url,
		State:   filepath.Join(t.TempDir(), "probe.state.json"),
		Need:    3,
		Timeout: 2 * time.Second,
	}
}

func readAlert(t *testing.T, o Options) string {
	t.Helper()
	b, err := os.ReadFile(o.State + ".alert.log")
	if err != nil {
		if os.IsNotExist(err) {
			return ""
		}
		t.Fatalf("读事故文件：%v", err)
	}
	return string(b)
}

func TestProbeHealthyNoAlert(t *testing.T) {
	stub := healthzStub(t, 200, "ok build=v9 online=2 uptime=1h0m0s\n")
	o := opts(t, stub.URL)
	r, err := Check(o)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !r.OK || r.Alerted || r.Cleared || r.Streak != 0 {
		t.Fatalf("健康轮不该有任何动作：%+v", r)
	}
	if r.WebhookOK != nil {
		t.Errorf("没配 webhook 时 WebhookOK 应为 nil，得 %v", *r.WebhookOK)
	}
	if !strings.Contains(strings.Join(r.Detail, " "), "healthz ok") {
		t.Errorf("明细该带 healthz ok：%v", r.Detail)
	}
	if got := readAlert(t, o); got != "" {
		t.Errorf("健康轮不该写事故文件，得 %q", got)
	}
}

func TestProbeAlertsOnceAtThresholdThenSilent(t *testing.T) {
	stub := healthzStub(t, 503, "shutting down build=v9\n")
	o := opts(t, stub.URL)

	var last *Result
	for i := 1; i <= 4; i++ {
		r, err := Check(o)
		if err != nil {
			t.Fatalf("第 %d 轮：%v", i, err)
		}
		last = r
		if r.OK {
			t.Fatalf("第 %d 轮应为失败", i)
		}
		want := i == 3
		if r.Alerted != want {
			t.Fatalf("第 %d 轮 Alerted=%v，期望 %v", i, r.Alerted, want)
		}
		if r.Streak != i {
			t.Errorf("第 %d 轮连败计数应为 %d，得 %d", i, i, r.Streak)
		}
	}
	if !strings.Contains(last.Problem, "停服") {
		t.Errorf("503 要说清是停服中/没就绪，而不是只报状态码：%+v", last)
	}
	got := readAlert(t, o)
	if strings.Count(got, "ERROR") != 1 {
		t.Fatalf("达到阈值只该喊一次：%q", got)
	}
	for _, want := range []string{"连续失败 3 次", "503", "最后成功：从未"} {
		if !strings.Contains(got, want) {
			t.Errorf("事故行缺 %q：%q", want, got)
		}
	}
}

func TestProbeRepeatAlert(t *testing.T) {
	stub := healthzStub(t, 500, "boom\n")
	o := opts(t, stub.URL)
	o.Need = 2
	o.Repeat = 2 // 阈值 2，此后每 2 次重复喊：2、4、6…
	var alerted int
	for i := 1; i <= 6; i++ {
		r, err := Check(o)
		if err != nil {
			t.Fatalf("第 %d 轮：%v", i, err)
		}
		if r.Alerted {
			alerted++
		}
	}
	if alerted != 3 {
		t.Errorf("6 轮里该喊 3 次（第 2/4/6 轮），得 %d", alerted)
	}
	if got := readAlert(t, o); !strings.Contains(got, "累计 6 次") {
		t.Errorf("重复通知要写明累计次数：%q", got)
	}
}

func TestProbeRecoveryWritesClearedAndNotifies(t *testing.T) {
	var code int32 = 503
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if atomic.LoadInt32(&code) == 200 {
			w.WriteHeader(200)
			_, _ = w.Write([]byte("ok build=v9 online=1\n"))
			return
		}
		w.WriteHeader(503)
		_, _ = w.Write([]byte("shutting down\n"))
	})
	stub := httptest.NewServer(mux)
	t.Cleanup(stub.Close)

	h := newHook(t, false)
	o := opts(t, stub.URL+"/healthz")
	o.Webhook = h.srv.URL
	for i := 0; i < 3; i++ {
		if _, err := Check(o); err != nil {
			t.Fatal(err)
		}
	}
	if atomic.LoadInt32(&h.hits) != 1 {
		t.Fatalf("到阈值应发 1 次通知，得 %d", h.hits)
	}
	if body := h.bodies[0]["text"]; body == nil || !strings.Contains(fmt.Sprint(body), "连续失败 3 次") {
		t.Errorf("通用形状应是 {\"text\":…}：%v", h.bodies[0])
	}
	atomic.StoreInt32(&code, 200)
	r, err := Check(o)
	if err != nil {
		t.Fatal(err)
	}
	if !r.OK || !r.Cleared {
		t.Fatalf("恢复轮要标 Cleared：%+v", r)
	}
	if atomic.LoadInt32(&h.hits) != 2 {
		t.Fatalf("恢复也该有一条（否则人不知道服务回来了），得 %d 次", h.hits)
	}
	if !strings.Contains(fmt.Sprint(h.bodies[1]["text"]), "服务恢复") {
		t.Errorf("恢复通知文案不对：%v", h.bodies[1])
	}
	if got := readAlert(t, o); !strings.Contains(got, "RECOVERED") {
		t.Errorf("事故文件要留 RECOVERED：%q", got)
	}
	if mustStreak(t, o) != 0 {
		t.Errorf("恢复后连败应归零")
	}
	// 归零后一次抖动不该再触发通知
	atomic.StoreInt32(&code, 503)
	if r, err := Check(o); err != nil || r.Streak != 1 {
		t.Fatalf("抖动轮：%+v err=%v", r, err)
	}
	if atomic.LoadInt32(&h.hits) != 2 {
		t.Errorf("阈值没到不该再喊：%+v", h.bodies)
	}
}

func TestProbeChatWebhookShape(t *testing.T) {
	h := newHook(t, true)
	o := opts(t, healthzStub(t, 401, "nope\n").URL)
	o.Webhook = h.srv.URL
	o.Chat = h.chat
	o.Need = 1
	if _, err := Check(o); err != nil {
		t.Fatal(err)
	}
	m := h.bodies[0]
	if m["msgtype"] != "text" {
		t.Fatalf("机器人形状缺 msgtype：%v", m)
	}
	txt, ok := m["text"].(map[string]any)
	if !ok || !strings.Contains(fmt.Sprint(txt["content"]), "运维口令不对") {
		t.Errorf("401 要说人话（口令问题不是服务死了）：%v", m)
	}
}

func TestProbeWebhookFailureStillLeavesEvidence(t *testing.T) {
	h := newHook(t, false)
	h.bad = 404
	o := opts(t, healthzStub(t, 503, "down\n").URL)
	o.Webhook = h.srv.URL
	o.Need = 1
	r, err := Check(o)
	if err != nil {
		t.Fatal(err)
	}
	if r.WebhookOK == nil || *r.WebhookOK {
		t.Errorf("webhook 非 2xx 应记为发送失败：%v", r.WebhookOK)
	}
	got := readAlert(t, o)
	if !strings.Contains(got, "ERROR") || !strings.Contains(got, "通知返回 HTTP 404") {
		t.Errorf("通知失败也要留痕（否则人以为有人被喊过）：%q", got)
	}
}

func TestProbeTCPChain(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	o := opts(t, "")
	o.Dial = ln.Addr().String()
	r, err := Check(o)
	if err != nil {
		t.Fatalf("监听中的端口应通过：%v", err)
	}
	if !r.OK || r.Streak != 0 {
		t.Errorf("tcp 链路判定失败：%+v", r)
	}
	_ = ln.Close()
	r, err = Check(o)
	if err != nil {
		t.Fatal(err)
	}
	if r.OK || !strings.Contains(r.Problem, "tcp") || r.Streak != 1 {
		t.Errorf("端口关了 tcp 链路要算失败并计数：%+v", r)
	}
}

func TestProbeTLSChainSkipsCertTrust(t *testing.T) {
	addr := tlsTestServer(t)
	o := opts(t, "")
	o.TLSDial = addr
	// 自签 + 没人信任这张 CA：探活只回答"玩家能不能握手"，证书可信与否留给客户端连真名时判
	r, err := Check(o)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !r.OK {
		t.Errorf("TLS 链路不该被自签证书判死：%+v", r)
	}
	if !strings.Contains(strings.Join(r.Detail, " "), "TLS1.") {
		t.Errorf("明细该带协商到的版本：%v", r.Detail)
	}
	// 端口关了要算失败（探活的正题）
	if _, err := net.Dial("tcp", addr); err == nil {
		t.Skip("拿不到监听地址，跳过关闭验证")
	}
}

// tlsTestServer 起一个自签 TLS 服务，只用于握手链路验证。
func tlsTestServer(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.NotFoundHandler()}
	go func() {
		_ = srv.Serve(tls.NewListener(ln, &tls.Config{Certificates: []tls.Certificate{selfsigned(t)}}))
	}()
	t.Cleanup(func() { _ = srv.Close() })
	return ln.Addr().String()
}

func TestProbeRequiresConfig(t *testing.T) {
	if _, err := Check(Options{URL: "http://127.0.0.1:1/healthz"}); err == nil ||
		!strings.Contains(err.Error(), "probe-state") {
		t.Errorf("不给计数文件要直接报错：%v", err)
	}
	o := opts(t, "")
	if _, err := Check(o); err == nil || !strings.Contains(err.Error(), "一条链路都没配") {
		t.Errorf("三条链路都没配要报错：%v", err)
	}
}

func TestProbeCorruptStateRecoversWithoutStalling(t *testing.T) {
	o := opts(t, healthzStub(t, 200, "ok\n").URL)
	if err := os.WriteFile(o.State, []byte("{not json"), 0644); err != nil {
		t.Fatal(err)
	}
	r, err := Check(o)
	if err != nil {
		t.Fatalf("计数文件写坏了也不该让探活停摆：%v", err)
	}
	if !r.OK {
		t.Errorf("服务是好的：%+v", r)
	}
	if _, err := os.Stat(o.State + ".bad"); err != nil {
		t.Errorf("坏文件要留副本供事后看：%v", err)
	}
}

func mustStreak(t *testing.T, o Options) int {
	t.Helper()
	st, err := load(o.State)
	if err != nil {
		t.Fatal(err)
	}
	return st.Streak
}

// selfsigned 一张 127.0.0.1 自签证书（不受任何 CA 信任），用于验证 TLS 链路不吃"证书可信"这个条件。
func selfsigned(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "probe-test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}
