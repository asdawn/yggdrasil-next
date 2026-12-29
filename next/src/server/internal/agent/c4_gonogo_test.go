package agent_test

// P6 C4 Go/No-Go：进场成功必须落一条 kind=login 审计事件，且会话起止累计计数（断连率分子分母）。
// 判据（TODO 上线线）：次日回访/活跃全从 login 事件算，断连率从 /stats 的 conns_total/disconnects_total 算——
// 这条测试钉死"数据源真的在写"，否则运营看盘全是 0。

import (
	"path/filepath"
	"testing"
	"time"

	"reliquia/server/internal/account"
	"reliquia/server/internal/agent"
	"reliquia/server/internal/audit"
	"reliquia/server/internal/gate"
	"reliquia/server/internal/world"
)

func TestC4GoNoGoLoginAuditAndSessCounters(t *testing.T) {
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
	g, err := gate.Listen("127.0.0.1:0", ds, mgr, agent.Options{
		AllowGM: true, Accounts: as, TopLogin: true,
		IdleTimeout: 30 * time.Second, HelloTimeout: 5 * time.Second, BuildVer: "test",
	}, lg)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	addr := g.Addr()

	if tot, done := mgr.SessTotals(); tot != 0 || done != 0 {
		t.Fatalf("起服即应 0/0，got %d/%d", tot, done)
	}

	c := helloAuth(t, addr, "gng", "Relic")
	register(t, c, "Relic", "hunter22")
	enterB1(t, c, "Relic", 1)

	// 进场成功：会话累计 +1（分母）。
	deadline := time.Now().Add(2 * time.Second)
	for {
		if tot, _ := mgr.SessTotals(); tot >= 1 {
			break
		}
		if time.Now().After(deadline) {
			tot, done := mgr.SessTotals()
			t.Fatalf("进场后 conns_total 应 ≥1，got %d/%d", tot, done)
		}
		time.Sleep(20 * time.Millisecond)
	}

	// login 事件必须已落盘（kind=login，who=角色名）。
	// EntitySelf 在 mgr.Enter 内就下发了，而 Ev 在其后一行——轮询等它落盘，别读早了。
	deadline = time.Now().Add(2 * time.Second)
	for !auditHasLogin(t, adir, "relic") {
		if time.Now().After(deadline) {
			t.Fatal("进场成功没写 kind=login 审计事件（次日回访/活跃的数据源断了）")
		}
		time.Sleep(20 * time.Millisecond)
	}

	// 关连接 → 会话结束累计 +1（分子）。
	c.conn.Close()
	deadline = time.Now().Add(3 * time.Second)
	for {
		if _, done := mgr.SessTotals(); done >= 1 {
			break
		}
		if time.Now().After(deadline) {
			tot, done := mgr.SessTotals()
			t.Fatalf("断连后 disconnects_total 应 ≥1，got %d/%d", tot, done)
		}
		time.Sleep(20 * time.Millisecond)
	}
	tot, done := mgr.SessTotals()
	if done > tot {
		t.Fatalf("断连率分子不能大于分母：%d/%d", done, tot)
	}
}

// auditHasLogin 扫流水目录，找一条 kind=login 且 who（小写）匹配的行。
func auditHasLogin(t *testing.T, dir, whoLower string) bool {
	t.Helper()
	fs, err := audit.Files(dir)
	if err != nil {
		t.Fatalf("流水目录读不了：%v", err)
	}
	for _, p := range fs {
		es, _, err := audit.Load(p)
		if err != nil {
			continue
		}
		for _, e := range es {
			if e.Kind == "login" && toLower(e.Who) == whoLower {
				return true
			}
		}
	}
	return false
}

func toLower(s string) string {
	b := []byte(s)
	for i := range b {
		if b[i] >= 'A' && b[i] <= 'Z' {
			b[i] += 'a' - 'A'
		}
	}
	return string(b)
}
