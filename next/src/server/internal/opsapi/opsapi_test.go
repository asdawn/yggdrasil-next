// opsapi_test.go — P6 B4 判据：运维口只读、鉴权兜底、pprof 默认不暴露。
//
// 三条会真出事的判据：① /stats 无口令时只能本机看（否则端口扫描=服务器体检报告公开）；
// ② pprof 能读进程内存，没显式开就要 404，开了还要鉴权；
// ③ /healthz 免鉴权但一个数值都不给（外部探活要知道"活着"，不需要知道"多少人在线"）。
package opsapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"reliquia/server/internal/world"
)

// fakeSnap 一份"王都正常、洞穴吃帧"的快照（排序口径由 world.Metrics 负责，这里照抄）。
func fakeSnap(ready bool) Snapshot {
	return Snapshot{
		Uptime: 2 * time.Minute, BuildVer: "v-test", ProtoVer: 6, Digest: "9fb75016f8777db7",
		Conns: 3, MaxConns: 128, Rejected: 1, Online: 2, Ready: ready, MaintLeft: 42,
		Line:    "metrics up=2m0s conns=3 online=2 gor=9 build=v-test | cave P2/120 E30 tick 3.0/9.0/20.0ms 预算18% slow4 save 2×1.5/2.0ms",
		Alert:   "cave tick p99=9.0ms（预算 18%，慢帧 4）",
		LogPath: "logs/reliquia-20261212.log", LogErrors: 0,
		AuditPath: "savedb/audit-20261212.jsonl", AuditErrs: 0,
		Maps: []world.MapStats{
			{Key: "cave", Players: 2, Mobs: 20, TickBudgetMS: 50, TickAvgMS: 3, TickP99MS: 9, TickMaxMS: 20, SlowTicks: 4, Queued: 1, QueueCap: 1024, SaveN: 2, SaveAvgMS: 1.5, SaveMaxMS: 2},
			{Key: "royalia", Players: 1, Mobs: 18, TickBudgetMS: 50, TickAvgMS: .4, TickP99MS: 1, TickMaxMS: 2},
		},
	}
}

func serve(t *testing.T, o Options) *Server {
	t.Helper()
	if o.Snapshot == nil {
		o.Snapshot = func() Snapshot { return fakeSnap(true) }
	}
	o.Addr = "127.0.0.1:0"
	s, err := Listen(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func get(t *testing.T, url, user, pass string) (int, string) {
	t.Helper()
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if user != "" {
		req.SetBasicAuth(user, pass)
	}
	c := &http.Client{Timeout: 5 * time.Second}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestStatsAuth(t *testing.T) {
	s := serve(t, Options{User: "op", Pass: "secret"})
	base := "http://" + s.Addr()

	if code, body := get(t, base+"/stats", "", ""); code != http.StatusUnauthorized {
		t.Fatalf("无凭证应 401，得 %d：%s", code, body)
	}
	if code, body := get(t, base+"/stats", "op", "wrong"); code != http.StatusUnauthorized {
		t.Fatalf("错口令应 401，得 %d：%s", code, body)
	}
	code, body := get(t, base+"/stats", "op", "secret")
	if code != http.StatusOK {
		t.Fatalf("鉴权后应 200，得 %d：%s", code, body)
	}
	for _, want := range []string{"reliquia build=v-test", "dataspec=9fb75016f8777db7", "ALERT cave", "conns=3/128", "MAINT 维护倒计时剩余 42 秒", "cave", "royalia", "9.00ms", "18%", "logs/reliquia-"} {
		if !strings.Contains(body, want) {
			t.Fatalf("报表缺 %q：\n%s", want, body)
		}
	}
	if !strings.Contains(body, "save n×avg") {
		t.Fatal("缺存档耗时列")
	}
	t.Logf("文本报表：\n%s", body)
}

func TestStatsJSON(t *testing.T) {
	s := serve(t, Options{User: "op", Pass: "secret"})
	code, body := get(t, "http://"+s.Addr()+"/stats?format=json", "op", "secret")
	if code != http.StatusOK {
		t.Fatalf("code=%d %s", code, body)
	}
	var got Snapshot
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("JSON 不可解析：%v\n%s", err, body)
	}
	if got.BuildVer != "v-test" || len(got.Maps) != 2 || got.Maps[0].Key != "cave" || !got.Ready {
		t.Fatalf("字段不对：%+v", got)
	}
	if got.Maps[0].BudgetP99() < 17 {
		t.Fatalf("预算占比应由服务端算：%.1f%%", got.Maps[0].BudgetP99())
	}
	// 键名口径：uptime 是 ns（time.Duration 的原生单位，标成秒会骗脚本）；
	// 图统计用 snake_case，别把 Go 字段名当 API。
	if !strings.Contains(body, `"uptime_ns"`) || strings.Contains(body, `"uptime_s":`) {
		t.Fatalf("uptime 单位标注不对：%s", body[:200])
	}
	if !strings.Contains(body, `"tick_p99_ms"`) || !strings.Contains(body, `"queue_cap"`) {
		t.Fatalf("maps 段未使用稳定键名：%s", body[:400])
	}
	if !strings.Contains(body, `"maint_seconds_left": 42`) {
		t.Fatalf("维护倒计时未进 JSON：%s", body[:400])
	}
	// Accept: application/json 同样给 JSON（脚本不会拼 query）
	req, _ := http.NewRequest("GET", "http://"+s.Addr()+"/stats", nil)
	req.SetBasicAuth("op", "secret")
	req.Header.Set("Accept", "application/json")
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "json") {
		t.Fatalf("Accept 没被认：%s", ct)
	}
}

func TestNoCredsIsLoopbackOnly(t *testing.T) {
	// 不配口令 = 只放行本机（RemoteAddr 判定，httptest 造不出远端，直接测闸门函数）
	o := Options{}
	for _, tc := range []struct {
		remote string
		ok     bool
	}{
		{"127.0.0.1:52100", true}, {"[::1]:52100", true}, {"localhost:1", true},
		{"10.0.0.5:52100", false}, {"192.168.1.7:1", false}, {"8.8.8.8:53", false}, {"", false},
	} {
		r := httptest.NewRequest("GET", "/stats", nil)
		r.RemoteAddr = tc.remote
		if got := o.checkAuth(r); got != tc.ok {
			t.Fatalf("RemoteAddr=%s 放行=%v，期望 %v", tc.remote, got, tc.ok)
		}
	}
	// 配了口令后，回环不再免鉴权（同机上的别的进程也算外人）
	o2 := Options{User: "op", Pass: "s"}
	r := httptest.NewRequest("GET", "/stats", nil)
	r.RemoteAddr = "127.0.0.1:1"
	if o2.checkAuth(r) {
		t.Fatal("有口令时匿名回环请求不该放行")
	}
	r.SetBasicAuth("op", "s")
	if !o2.checkAuth(r) {
		t.Fatal("口令对了该放行")
	}
}

func TestPPROFGated(t *testing.T) {
	off := serve(t, Options{User: "op", Pass: "secret"}) // 默认不开
	if code, _ := get(t, "http://"+off.Addr()+"/debug/pprof/", "op", "secret"); code != http.StatusNotFound {
		t.Fatalf("未开 pprof 时不该有这个路由，得 %d", code)
	}
	on := serve(t, Options{User: "op", Pass: "secret", PPROF: true})
	if code, _ := get(t, "http://"+on.Addr()+"/debug/pprof/", "", ""); code != http.StatusUnauthorized {
		t.Fatalf("pprof 无凭证应 401，得 %d", code)
	}
	code, body := get(t, "http://"+on.Addr()+"/debug/pprof/?debug=1", "op", "secret")
	if code != http.StatusOK || !strings.Contains(body, "goroutine") {
		t.Fatalf("pprof 首页不对：%d len=%d", code, len(body))
	}
}

func TestHealthz(t *testing.T) {
	s := serve(t, Options{}) // healthz 永不鉴权
	code, body := get(t, "http://"+s.Addr()+"/healthz", "", "")
	if code != http.StatusOK || !strings.HasPrefix(body, "ok build=v-test") {
		t.Fatalf("healthz：%d %q", code, body)
	}
	if strings.Contains(body, "9fb75016") || strings.Contains(body, "cave") {
		t.Fatalf("healthz 泄露了数值表/图名：%q", body)
	}
	// 关服中（Ready=false）→ 503，探活脚本才会把人摘掉
	s2 := serve(t, Options{Snapshot: func() Snapshot { return fakeSnap(false) }})
	if code, body := get(t, "http://"+s2.Addr()+"/healthz", "", ""); code != http.StatusServiceUnavailable || !strings.Contains(body, "shutting down") {
		t.Fatalf("停服中 healthz：%d %q", code, body)
	}
	// C0-3：JSON 分支与文本分支同一状态码口径。探活脚本用 ?format=json 时，
	// 如果停服中仍回 200，监控就会在"正在关服"时报健康——这是假绿。
	if code, body := get(t, "http://"+s2.Addr()+"/healthz?format=json", "", ""); code != http.StatusServiceUnavailable || !strings.Contains(body, `"ready": false`) {
		t.Fatalf("JSON 探活：%d %q", code, body)
	}
}

func TestCloseIdempotentAndBadProvider(t *testing.T) {
	if err := (*Server)(nil).Close(); err != nil {
		t.Fatalf("nil Close：%v", err)
	}
	s := serve(t, Options{})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("重复 Close：%v", err)
	}
	// 空地址 = 不开运维口（部署方没配就不该报错）
	s2, err := Listen(Options{})
	if err != nil || s2 != nil {
		t.Fatalf("Addr=\"\" 应返回 (nil,nil)，得 %v %v", s2, err)
	}
	if _, err := Listen(Options{Addr: "127.0.0.1:0"}); err == nil {
		t.Fatal("缺 Snapshot 提供者要报错，别静默给空报表")
	}
}
