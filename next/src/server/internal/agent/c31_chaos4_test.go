// c31_chaos4_test.go — C3 混沌四类 × 20 轮（TODO_上线版本 §C3："握手期断线 / SUSPENDED 顶号 /
// reloadlua·reloadspec 与战斗并发 / 跳图掉线"）。
//
// 判据三条，每条测试各自钉死：
//
//	无死锁   —— 混沌全程，见证客户端必须能照常进场/收帧（waitFor 带死线，卡住即红）；
//	无双存档 —— 同一 cred 世界内实体恒 ≤1（PlayerEIDs），离场后归零（无幽灵实体/无跨图分身）；
//	无泄漏   —— 20 轮打完 goroutine 数回落到基线+余量（runtime.NumGoroutine 轮询）。
package agent_test

import (
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"reliquia/server/internal/gen"
	"reliquia/server/internal/tlv"
	"reliquia/server/internal/world"
)

const chaosRounds = 20

// chaosGoroutinesBack 轮询等 goroutine 回落到 base+margin；10s 不回即泄漏。
func chaosGoroutinesBack(t *testing.T, base int, margin int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	cur := runtime.NumGoroutine()
	for time.Now().Before(deadline) {
		cur = runtime.NumGoroutine()
		if cur <= base+margin {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Errorf("goroutine 泄漏：基线 %d(+%d)，10s 后仍 %d", base, margin, cur)
}

// chaosEnter 是 enter 的混沌版：全套件并跑时 actor 有排队抖动，进场死线放到 8s。
// （判据是"能进"，不是"3s 内能进"，别把负载当死锁。）
func chaosEnter(t *testing.T, addr, cred, name string, class uint8) (*client, *gen.EntitySelf) {
	t.Helper()
	c := dial(t, addr, cred)
	c.send(gen.MsgHello, &gen.Hello{ProtoVer: uint16(gen.ProtoVer), Cred: cred})
	c.waitFor(8*time.Second, func(id uint16, m any) bool { return id == gen.MsgWelcome })
	c.send(gen.MsgCharEnter, &gen.CharEnter{Name: name, Class: class})
	_, self := c.waitFor(8*time.Second, func(id uint16, m any) bool { return id == gen.MsgEntitySelf })
	return c, self.(*gen.EntitySelf)
}

// chaosWitness 死锁探针：全新客户端 3s 内必须走完 hello→welcome→entity_self。
// 任何一条混沌把世界层/网关锁死，这里先炸。
func chaosWitness(t *testing.T, addr string, tag string) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		// 独立 t 不能并发用，直接手搓带死线的三步链
		c, err := net.Dial("tcp", addr)
		if err != nil {
			t.Errorf("见证 %s dial: %v", tag, err)
			return
		}
		defer c.Close()
		f, err := tlv.AppendFrame(nil, gen.MsgHello, 0, 1, (&gen.Hello{ProtoVer: uint16(gen.ProtoVer), Cred: "w_" + tag}).EncodeBody())
		if err != nil {
			t.Errorf("见证 %s frame: %v", tag, err)
			return
		}
		c.SetDeadline(time.Now().Add(3 * time.Second))
		if _, err := c.Write(f); err != nil {
			t.Errorf("见证 %s write: %v", tag, err)
			return
		}
		sentEnter := false
		for {
			id, _ := readFrame(c, t)
			switch id {
			case gen.MsgWelcome:
				if !sentEnter {
					sentEnter = true
					f2, _ := tlv.AppendFrame(nil, gen.MsgCharEnter, 0, 1, (&gen.CharEnter{Name: "W_" + tag, Class: 1}).EncodeBody())
					if _, err := c.Write(f2); err != nil {
						t.Errorf("见证 %s enter: %v", tag, err)
						return
					}
				}
			case gen.MsgEntitySelf:
				return
			case 0:
				t.Errorf("见证 %s 卡死：3s 内没走到 entity_self（死锁红灯）", tag)
				return
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(8 * time.Second):
		t.Fatalf("见证 %s 超时未归——服务端疑似死锁", tag)
	}
}

// TestC3ChaosHandshakeDrop 握手期断线 ×20：拨完就走 / 半帧 hello / 整帧不读 / 垃圾字节，
// 四种死法穿插打，中途每 5 轮放一次见证探针，最后查会话计数与 goroutine 回落。
func TestC3ChaosHandshakeDrop(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	addr, mgr, stop := startGateMaps(t, s, t.TempDir(), "royalia")
	defer stop()

	// 基线：先走一遍完整会话让常驻协程（tick/writer）就位，再取样。
	warm, _ := chaosEnter(t, addr, "warm2", "warm2", 1)
	time.Sleep(300 * time.Millisecond)
	base := runtime.NumGoroutine()

	for i := 0; i < chaosRounds; i++ {
		c, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatalf("第 %d 轮 dial: %v", i, err)
		}
		cred := "hs_" + string(rune('a'+i%26))
		f, err := tlv.AppendFrame(nil, gen.MsgHello, 0, 1, (&gen.Hello{ProtoVer: uint16(gen.ProtoVer), Cred: cred}).EncodeBody())
		if err != nil {
			c.Close()
			t.Fatalf("第 %d 轮组帧: %v", i, err)
		}
		switch i % 4 {
		case 0: // 连上就走，一个字节不发
		case 1: // hello 只写半帧（截断在 TLV 中间）
			c.Write(f[:len(f)/2])
		case 2: // hello 写全，不读 welcome 就断
			c.Write(f)
		case 3: // 垃圾字节冒充协议
			c.Write([]byte{0xFF, 0xFE, 0x01, 0x02, 'x', 'y', 'z'})
		}
		c.Close()
		if i%5 == 4 {
			chaosWitness(t, addr, "hs")
		}
	}
	// 会话计数闭环：握手期死掉的连接不得占着 online/会话名额。
	// 注意 warm2 还在线，名额闭环要在它也离场后再查。
	warm.conn.Close()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		total, done := mgr.SessTotals()
		if total == done {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if total, done := mgr.SessTotals(); total != done {
		t.Errorf("会话未闭环：total=%d done=%d（握手期断线漏了收尾）", total, done)
	}
	// 收尾：握手期死掉的连接一个在线位都不许留（见证客户端在探针里已自关，warm 上面已关；
	// 关完全部转 SUSPENDED，byCred 必须归零——留下任何数都是幽灵）。
	deadline2 := time.Now().Add(3 * time.Second)
	n := mgr.Map("royalia").PlayerCount()
	for time.Now().Before(deadline2) && n != 0 {
		time.Sleep(100 * time.Millisecond)
		n = mgr.Map("royalia").PlayerCount()
	}
	if n != 0 {
		t.Errorf("收尾 royalia PlayerCount=%d ≠ 0（握手期断线漏了幽灵在线位）", n)
	}
	chaosGoroutinesBack(t, base, 12)
}

// TestC3ChaosSuspendedTakeover SUSPENDED 顶号 ×20：进场→出手→**不告而别**（挂起）→
// 同 cred 再进接管。判据：接管必须复用原 EID（换 EID=双实体前兆）、世界内同 cred 恒 1、
// 新端活着可玩。TTL 拉 120s，把"到期离场"排除掉，专打接管位。
func TestC3ChaosSuspendedTakeover(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	s.Get().Config.Session.SuspendTTL = 120
	addr, mgr, stop := startGateMaps(t, s, t.TempDir(), "royalia")
	defer stop()
	base := runtime.NumGoroutine()

	for i := 0; i < chaosRounds; i++ {
		c1, self1 := chaosEnter(t, addr, "susp", "Susp", 1)
		gmOf(c1, "spawnmob")
		c1.send(gen.MsgAction, &gen.Action{Act: 1})
		c1.conn.Close() // 不告而别 → SUSPENDED

		c2, self2 := chaosEnter(t, addr, "susp", "Susp", 1) // 顶号接管
		if self2.Eid != self1.Eid {
			t.Fatalf("第 %d 轮接管换了 EID：%08x → %08x（接管位没命中=双实体风险）", i, self1.Eid, self2.Eid)
		}
		if eids := mgr.PlayerEIDs("susp"); len(eids) != 1 {
			t.Fatalf("第 %d 轮同 cred 实体数 %d ≠ 1（双存档形态）", i, len(eids))
		}
		// 新端必须活着：ping→pong 一个来回
		c2.send(gen.MsgPing, &gen.Ping{T: uint32(time.Now().UnixMilli())})
		c2.waitFor(2*time.Second, func(id uint16, m any) bool { return id == gen.MsgPong })
		c2.conn.Close()
		if i%5 == 4 {
			chaosWitness(t, addr, "tk")
		}
	}
	// 收尾：每轮 c2 都是裸关 → 全部转 SUSPENDED，byCred 归零（>0=幽灵）。
	// 末轮 Close 的 Suspend 是异步的，先轮询再判。
	deadline := time.Now().Add(3 * time.Second)
	n := mgr.Map("royalia").PlayerCount()
	for time.Now().Before(deadline) && n != 0 {
		time.Sleep(100 * time.Millisecond)
		n = mgr.Map("royalia").PlayerCount()
	}
	if n != 0 {
		t.Errorf("收尾 royalia PlayerCount=%d ≠ 0（接管链漏了在线位回收）", n)
	}
	chaosGoroutinesBack(t, base, 12)
}

// TestC3ChaosReloadVsCombat reloadlua·reloadspec 与战斗并发 ×20：两个号挂机平A，
// 每轮换一次 lua 表再交替热载 lua/数值表。判据：热载炸不出死锁（见证能进）、在线者
// 持续收得到帧（伤害/同步）、byCred 不重不漏、goroutine 回落。
func TestC3ChaosReloadVsCombat(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	dir := t.TempDir()
	luaPath := filepath.Join(dir, "combat.lua")
	if err := os.WriteFile(luaPath, []byte(sprintfLua(12345)), 0o644); err != nil {
		t.Fatal(err)
	}
	addr, mgr, stop := startGateLua(t, s, filepath.Join(dir, "save"), luaPath, "royalia")
	defer stop()
	mgr.SetOpsHooks(world.OpsHooks{
		ReloadSpec: func() error { return s.Load(filepath.Join(repoRoot(), "settings", "dataspec")) },
	})
	base := runtime.NumGoroutine()

	a, _ := chaosEnter(t, addr, "rc_a", "rc_a", 1)
	b, _ := chaosEnter(t, addr, "rc_b", "rc_b", 2)
	gmOf(a, "heal")
	gmOf(b, "heal")
	gmOf(a, "spawnmob")
	gmOf(b, "spawnmob")

	for i := 0; i < chaosRounds; i++ {
		a.send(gen.MsgAction, &gen.Action{Act: 1}) // 挂机平A，300ms/下
		b.send(gen.MsgAction, &gen.Action{Act: 1})
		if err := os.WriteFile(luaPath, []byte(sprintfLua(12345+100*i)), 0o644); err != nil {
			t.Fatal(err)
		}
		if i%2 == 0 {
			gmOf(a, "reloadlua")
		} else {
			gmOf(b, "reloadspec")
		}
		time.Sleep(60 * time.Millisecond)
	}
	// 打完还活着：两边 3s 内都必须继续收帧（伤害事件或实体同步，任一即证明 tick 链没锁死）
	alive := func(c *client) bool {
		return poll(c, 3*time.Second, func(id uint16, m any) bool {
			return id == gen.MsgDamageEvent || id == gen.MsgEntitySync || id == gen.MsgChatPack
		})
	}
	if !alive(a) {
		t.Errorf("rc_a 热载并发后收不到帧——战斗链或广播链被锁死")
	}
	if !alive(b) {
		t.Errorf("rc_b 热载并发后收不到帧")
	}
	if n := mgr.Map("royalia").PlayerCount(); n != 2 {
		t.Errorf("royalia PlayerCount=%d ≠ 2（reload 把 byCred 洗坏了）", n)
	}
	for _, cred := range []string{"rc_a", "rc_b"} {
		if eids := mgr.PlayerEIDs(cred); len(eids) != 1 {
			t.Errorf("%s 实体数 %d ≠ 1", cred, len(eids))
		}
	}
	chaosWitness(t, addr, "rl")
	a.conn.Close()
	b.conn.Close()
	chaosGoroutinesBack(t, base, 12)
}

// TestC3ChaosJumpDrop 跳图掉线 ×20：goto 之后在 handoff 的三个不同窗口掐线
// （发令即断 / 收到 enter_scene 就断 / 落地 150ms 后断）。TTL=1s 让每轮挂起到期真离场，
// 判据：离场后全图玩家实体归零（源图/目标图都不留幽灵）、同 cred 实体数归零、见证可进。
func TestC3ChaosJumpDrop(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	s.Get().Config.Session.SuspendTTL = 1
	keys := []string{"royalia", "grassland", "elfwood"}
	addr, mgr, stop := startGateMaps(t, s, t.TempDir(), keys...)
	defer stop()
	base := runtime.NumGoroutine()

	totalPlayers := func() int {
		n := 0
		for _, m := range mgr.MapsForTest() {
			n += m.PlayerCount()
		}
		return n
	}

	for i := 0; i < chaosRounds; i++ {
		c, _ := chaosEnter(t, addr, "jd", "Jd", 1)
		target := keys[(i+1)%len(keys)]
		gmOf(c, "goto "+target)
		switch i % 3 {
		case 0: // 发令即断：handoff 队列里掐
		case 1: // 收到 enter_scene（目标图落地帧）就断；actor 饱和时 goto 会合法回滚
			// （postCritical 200ms 抢不进队列 → rollbackJump），所以这里 poll 不 waitFor——
			// 断线窗口照掐，幽灵判据与跳图成败无关。
			poll(c, 3*time.Second, func(id uint16, m any) bool { return id == gen.MsgEnterScene })
		case 2: // 落地 150ms 后断：让目标图先跑一拍
			time.Sleep(150 * time.Millisecond)
		}
		c.conn.Close()
		// TTL 1s 到期 → 真离场。轮询等归零；不归零=幽灵实体（源图没摘干净或 handoff 双写）。
		deadline := time.Now().Add(4 * time.Second)
		// detach 与目标图入队之间可能短暂为零。跨过一个采样间隔再确认，
		// 若目标图已接手，仍在原来的 4 秒期限内等待它完成挂起和离场。
		empty := false
		for {
			n := totalPlayers()
			if n == 0 && empty {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("第 %d 轮（断在窗口 %d）离场后全图玩家实体未稳定归零，仍有 %d", i, i%3, n)
			}
			empty = n == 0
			time.Sleep(100 * time.Millisecond)
		}
		if eids := mgr.PlayerEIDs("jd"); len(eids) != 0 {
			t.Fatalf("第 %d 轮 PlayerEIDs 残留 %v", i, eids)
		}
		if i%5 == 4 {
			chaosWitness(t, addr, "jd")
		}
	}
	chaosGoroutinesBack(t, base, 12)
}
