// c0_ops_test.go — P6 C0-2 判据：运维口挪出回环就必须有口令，且 /healthz 也跟着要口令。
//
// 原来"没配口令就只放行回环"看似安全，实际部署时是另一种坏：端口开着、外面谁都进不来、
// /healthz 还照常裸奔回 build 与 online。监控脚本以为一切正常，人却在门外。
// 现在改成起服即失败，把这件事变成"没配好就别开公网"。
package opsapi

import (
	"net/http"
	"strings"
	"testing"
)

func serveSnap(t *testing.T, o Options) *Server {
	t.Helper()
	if o.Snapshot == nil {
		o.Snapshot = func() Snapshot { return fakeSnap(true) }
	}
	if o.Addr == "" {
		o.Addr = "127.0.0.1:0" // RequireAuth 判的是"配置上的监听口径"，与实际绑哪无关
	}
	s, err := Listen(o)
	if err != nil {
		t.Fatalf("Listen：%v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestC0PublicBindRequiresCreds(t *testing.T) {
	// 非回环 + 口令不全：三种缺法都要拒（只给用户名＝把默认口令留给人猜）
	for _, tc := range []struct{ user, pass string }{{"", ""}, {"op", ""}, {"", "hunter2"}} {
		_, err := Listen(Options{Addr: "0.0.0.0:0", RequireAuth: true, User: tc.user, Pass: tc.pass,
			Snapshot: func() Snapshot { return fakeSnap(true) }})
		if err == nil {
			t.Fatalf("user=%q pass=%q：非回环口应当拒绝启动", tc.user, tc.pass)
		}
		if !strings.Contains(err.Error(), "口令") {
			t.Errorf("报错要指出缺口令：%v", err)
		}
	}
	// 回环口没口令照旧放行：本机开发天天跑，把它打死只会逼人把鉴权整个关掉
	s, err := Listen(Options{Addr: "127.0.0.1:0", Snapshot: func() Snapshot { return fakeSnap(true) }})
	if err != nil || s == nil {
		t.Fatalf("回环免鉴权被破坏：%v %v", s, err)
	}
	_ = s.Close()
	// 非回环但口令齐全 → 允许（deploy/run.sh 就是这么跑的）
	if _, err := Listen(Options{Addr: "127.0.0.1:0", RequireAuth: true, User: "op", Pass: "s",
		Snapshot: func() Snapshot { return fakeSnap(true) }}); err != nil {
		t.Fatalf("口令齐了还拒：%v", err)
	}
}

func TestC0HealthzAuthFollowsBind(t *testing.T) {
	open := serveSnap(t, Options{}) // 回环：/healthz 免鉴权（既有行为，锁住别改坏）
	if code, body := get(t, "http://"+open.Addr()+"/healthz", "", ""); code != http.StatusOK || !strings.HasPrefix(body, "ok build=") {
		t.Fatalf("回环探活：%d %q", code, body)
	}

	pub := serveSnap(t, Options{RequireAuth: true, User: "op", Pass: "secret"})
	if code, body := get(t, "http://"+pub.Addr()+"/healthz", "", ""); code != http.StatusUnauthorized {
		t.Fatalf("公网口匿名 /healthz 应 401，得 %d %q", code, body)
	}
	if code, body := get(t, "http://"+pub.Addr()+"/healthz?format=json", "op", "wrong"); code != http.StatusUnauthorized {
		t.Fatalf("口令错也要 401，得 %d %q", code, body)
	}
	if code, body := get(t, "http://"+pub.Addr()+"/healthz?format=json", "op", "secret"); code != http.StatusOK ||
		!strings.Contains(body, `"ready": true`) {
		t.Fatalf("带口令的 JSON 探活：%d %q", code, body)
	}
	// /stats 仍走同一闸门（别出现"healthz 收紧了、stats 忘了"）
	if code, _ := get(t, "http://"+pub.Addr()+"/stats", "", ""); code != http.StatusUnauthorized {
		t.Fatalf("/stats 匿名应 401，得 %d", code)
	}
}

func TestC0StatsTextShowsDeployFacts(t *testing.T) {
	s := fakeSnap(true)
	s.PublicAddr = "game.example.com:7789"
	s.TLSEnabled = true
	s.TLSConns = 2
	s.TLSFailures = 1
	txt := StatsText(s)
	for _, want := range []string{"玩家连接地址 game.example.com:7789（TLS）", "TLS：在线 2，握手失败累计 1"} {
		if !strings.Contains(txt, want) {
			t.Errorf("文本报表缺 %q：\n%s", want, txt)
		}
	}
	s.TLSEnabled = false
	s.TLSConns = 0
	s.TLSFailures = 0
	if txt = StatsText(s); !strings.Contains(txt, "TLS：未启用") {
		t.Errorf("没开 TLS 时要把话说死：\n%s", txt)
	}
	// 本机开发（未公告对外地址）不要凭空多出一行"玩家连接地址 （TLS）"
	s.PublicAddr = ""
	if txt = StatsText(s); strings.Contains(txt, "玩家连接地址") {
		t.Errorf("未公告时不该打印公告行：\n%s", txt)
	}
	// JSON 侧脚本要能拿到（部署清单里 curl /stats | jq 靠它）
	s.PublicAddr = "game.example.com:7789"
	s.TLSEnabled = true
	s.TLSConns = 2
	s.TLSFailures = 1
	srv := serveSnap(t, Options{User: "op", Pass: "s", Snapshot: func() Snapshot { return s }})
	_, body := get(t, "http://"+srv.Addr()+"/stats?format=json", "op", "s")
	for _, key := range []string{`"public_addr": "game.example.com:7789"`, `"tls_enabled": true`, `"tls_failures": 1`} {
		if !strings.Contains(body, key) {
			t.Errorf("JSON 缺 %s：\n%s", key, body)
		}
	}
}
