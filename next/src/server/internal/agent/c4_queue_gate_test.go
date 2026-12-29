package agent_test

// P6 C4 满员排队端到端（TODO 判据："`-map-cap 1` 下第二个号看到的是『排队中』而不是『错误 31』"）。
// 世界层单测（world/c4_queue_test.go）钉机制，这里钉真链路：
//   ① cap=1 时第二个号 char_enter 后收到 notice（含"排队中"），**不是** err31 错误帧；
//   ② 第一个号断线（挂起腾位）后，排队号被自动放进世界（entity_self 到手），全程没重发 char_enter。

import (
	"strings"
	"testing"
	"time"

	"reliquia/server/internal/account"
	"reliquia/server/internal/agent"
	"reliquia/server/internal/gate"
	"reliquia/server/internal/gen"
	"reliquia/server/internal/world"
)

func TestC4MapFullQueueEndToEnd(t *testing.T) {
	var spec dataspecLoader
	ds := spec.load(t)
	as, err := account.Open(t.TempDir() + "/accounts.json")
	if err != nil {
		t.Fatal(err)
	}
	lg := testLogger()
	mgr := world.NewManager(world.ManagerOptions{
		Spec: ds, Keys: []string{"royalia"}, AllowGM: true,
		SaveDir: t.TempDir(), Logger: lg,
		MaxPlayers: 1, QueueWait: 20 * time.Second,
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

	// 第一个号占满唯一的坑。
	a := helloAuth(t, g.Addr(), "q-first", "First")
	register(t, a, "First", "hunter22")
	enterB1(t, a, "First", 1)

	// ② 第二个号：char_enter 后应看到"排队中"notice，而不是 err31。
	b := helloAuth(t, g.Addr(), "q-second", "Second")
	register(t, b, "Second", "hunter22")
	b.send(gen.MsgCharEnter, &gen.CharEnter{Name: "Second", Class: 1})
	deadline := time.Now().Add(4 * time.Second)
	queued := false
	for !queued && time.Now().Before(deadline) {
		id, m := b.waitFor(time.Until(deadline), func(id uint16, msg any) bool {
			if id == gen.MsgNotice {
				return strings.Contains(msg.(*gen.Notice).Text, "排队中")
			}
			return id == gen.MsgError // err31 会当场判死
		})
		if m == nil {
			break
		}
		if id == gen.MsgError {
			t.Fatalf("满员第二个号应排队而不是吃错误帧，got %+v", m)
		}
		queued = true
	}
	if !queued {
		t.Fatal("4s 内没等到「排队中」notice")
	}

	// ② 第一个号断线 → 挂起腾位 → 排队号被自动放行（不重发 char_enter）。
	a.conn.Close()
	if _, m := b.waitFor(6*time.Second, func(id uint16, msg any) bool { return id == gen.MsgEntitySelf }); m == nil {
		t.Fatal("腾位后排队号应被自动放进世界（entity_self）")
	}
	b.conn.Close()
}
