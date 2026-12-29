// P3 验收：聊天频道（TestChatChannels）、组队闭环+经验分享+掉落保护（TestPartyFlow）、
// 弹道/AoE 表现帧（TestProjectileAndAoe）、Lua 热载（TestLuaHotReload）。
package agent_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"reliquia/server/internal/agent"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/gate"
	"reliquia/server/internal/gen"
	"reliquia/server/internal/world"
)

// poll 非致命轮收（waitFor 超时会 Fatal；P3 帧序含 RNG 分支需容忍重试）。
func poll(c *client, timeout time.Duration, want func(id uint16, m any) bool) bool {
	dead := time.Now().Add(timeout)
	for time.Now().Before(dead) {
		c.conn.SetReadDeadline(time.Now().Add(250 * time.Millisecond))
		id, msg := readFrame(c.conn, c.t)
		if id == 0 {
			continue // 本窗超时，续等
		}
		if want(id, msg) {
			return true
		}
	}
	return false
}

// TestChatChannels 附近频道=同图 AOI（含自己回显）、world 频道跨图可达、500ms 冷却 err25、
// 控制字符剥离+trim。
func TestChatChannels(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	addr, _, stop := startGateMaps(t, s, t.TempDir(), "royalia", "grassland")
	defer stop()
	idGr := mapID(t, s, "grassland")

	a, _ := enter(t, addr, "chat_a", "ChA", 1)
	b, _ := enter(t, addr, "chat_b", "ChB", 1)
	c, _ := enter(t, addr, "chat_c", "ChC", 1)
	gmOf(c, "goto grassland")
	waitScene(t, c, idGr)

	// 附近：a/b 互收（b 需先看到 a——同图出生 AOI 覆盖）
	a.send(gen.MsgChat, &gen.Chat{Channel: 1, Text: "  near-1\n "})
	for _, w := range []*client{a, b} {
		_, m := w.waitFor(2*time.Second, func(id uint16, x any) bool {
			cp, ok := x.(*gen.ChatPack)
			return ok && id == gen.MsgChatPack && cp.Text == "near-1" && cp.Channel == 1
		})
		if m.(*gen.ChatPack).SrcName != "ChA" {
			t.Fatalf("chat src=%q want ChA", m.(*gen.ChatPack).SrcName)
		}
	}
	// 跨图 c 不应收到附近频道（短暂窗内轮询，出现即失败）
	if poll(c, 600*time.Millisecond, func(id uint16, x any) bool {
		cp, ok := x.(*gen.ChatPack)
		return ok && cp.Text == "near-1"
	}) {
		t.Fatal("跨图玩家收到 nearby 频道")
	}

	// world：c 在草原仍可达（dir 出口登记）
	time.Sleep(600 * time.Millisecond) // 冷却窗
	a.send(gen.MsgChat, &gen.Chat{Channel: 2, Text: "world-1"})
	for _, w := range []*client{a, b, c} {
		w.waitFor(2*time.Second, func(id uint16, x any) bool {
			cp, ok := x.(*gen.ChatPack)
			return ok && id == gen.MsgChatPack && cp.Channel == 2 && cp.Text == "world-1"
		})
	}

	// 冷却：500ms 内第二条 → err25
	a.send(gen.MsgChat, &gen.Chat{Channel: 1, Text: "fast-2"})
	wantErr(a, 25)

	// 空串/纯控制字符：静默丢弃（不占冷却、不广播）
	time.Sleep(600 * time.Millisecond)
	a.send(gen.MsgChat, &gen.Chat{Channel: 1, Text: " \x01\x02 "})
	a.send(gen.MsgChat, &gen.Chat{Channel: 1, Text: "still-ok"}) // 未被上一条占用冷却 → 不应 err25
	gotEcho := false
	dead := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(dead) && !gotEcho {
		a.conn.SetReadDeadline(dead)
		id, x := readFrame(a.conn, a.t)
		if id == 0 {
			break
		}
		if e, ok := x.(*gen.Error); ok && id == gen.MsgError && e.Code == 25 {
			t.Fatal("空消息不应占用冷却")
		}
		if cp, ok := x.(*gen.ChatPack); ok && id == gen.MsgChatPack && cp.Text == "still-ok" {
			gotEcho = true
		}
	}
	if !gotEcho {
		t.Fatal("未收到 still-ok 回显")
	}
	t.Log("P3 chat PASS")
}

// expOf GM level（不改 Exp）触发 char_info 读取当前经验。
func expOf(t *testing.T, c *client) uint32 {
	t.Helper()
	gmOf(c, "level 1")
	_, m := c.waitFor(2*time.Second, func(id uint16, x any) bool {
		_, ok := x.(*gen.CharInfo)
		return ok && id == gen.MsgCharInfo
	})
	return m.(*gen.CharInfo).Exp
}

// TestPartyFlow 创建→邀请→接受→花名册→经验分享→队伍掉落保护→离队解散。
func TestPartyFlow(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	addr, _, stop := startGateMaps(t, s, t.TempDir(), "elfwood", "royalia") // 出生=elfwood（有怪可杀/可掉）
	defer stop()

	a, _ := enter(t, addr, "p_a", "Pa", 1)
	b, _ := enter(t, addr, "p_b", "Pb", 1) // 队外
	c, _ := enter(t, addr, "p_c", "Pc", 1) // 将入队

	// 创建：event2（自己）+ event5 花名册头 + self 行
	a.send(gen.MsgPartyOp, &gen.PartyOp{Op: 1})
	a.waitFor(2*time.Second, func(id uint16, x any) bool {
		v, ok := x.(*gen.PartyState)
		return ok && id == gen.MsgPartyState && v.Event == 2 && v.Size == 1
	})
	a.waitFor(2*time.Second, func(id uint16, x any) bool {
		v, ok := x.(*gen.PartyState)
		return ok && id == gen.MsgPartyState && v.Event == 5
	})
	a.waitFor(2*time.Second, func(id uint16, x any) bool {
		v, ok := x.(*gen.PartyMember)
		return ok && id == gen.MsgPartyMember && v.Name == "Pa" && v.Self == 1
	})

	// 邀请非队长成员无效闸门：c 未入队先查询 → err24
	c.send(gen.MsgPartyOp, &gen.PartyOp{Op: 6})
	wantErr(c, 24)

	// 邀请 + 接受
	a.send(gen.MsgPartyOp, &gen.PartyOp{Op: 2, Target: "Pc"})
	c.waitFor(2*time.Second, func(id uint16, x any) bool {
		v, ok := x.(*gen.PartyState)
		return ok && id == gen.MsgPartyState && v.Event == 1 && v.Name == "Pa"
	})
	c.send(gen.MsgPartyOp, &gen.PartyOp{Op: 3})
	a.waitFor(2*time.Second, func(id uint16, x any) bool {
		v, ok := x.(*gen.PartyState)
		return ok && id == gen.MsgPartyState && v.Event == 2 && v.Name == "Pc"
	})
	// 双方花名册 size=2，且 a 能看到 c 的行
	for _, w := range []*client{a, c} {
		w.waitFor(2*time.Second, func(id uint16, x any) bool {
			v, ok := x.(*gen.PartyState)
			return ok && id == gen.MsgPartyState && v.Event == 5 && v.Size == 2
		})
	}
	a.waitFor(2*time.Second, func(id uint16, x any) bool {
		v, ok := x.(*gen.PartyMember)
		return ok && id == gen.MsgPartyMember && v.Name == "Pc" && v.Self == 0
	})

	// 经验分享：c 同图同视野 → 吃 a 击杀的 50%
	// 同步锚点：GM 命令在同一 agent 串行入队，故"等 a 自己的 CharInfo"即证明击杀已结算，
	// 否则 a 的 killnearest 与 c 的读取在 map actor 队列上竞态（全套连跑时曾偶发失败）。
	cExp0, aExp0 := expOf(t, c), expOf(t, a)
	gmOf(a, "spawnmob")
	gmOf(a, "killnearest")
	if expOf(t, a) <= aExp0 {
		t.Fatal("击杀者未获得经验（击杀未结算？）")
	}
	if expOf(t, c) <= cExp0 {
		t.Fatal("队友未获得组队经验分享")
	}

	// 队伍掉落保护：a 掉 gem_bless；队外 b → err17；队内 c → 入包
	gmOf(a, "drop gem_bless 0 3")
	_, ad := b.waitFor(3*time.Second, func(id uint16, x any) bool {
		ea, ok := x.(*gen.EntityAdd)
		return ok && id == gen.MsgEntityAdd && ea.Kind == 4 && ea.Model == 5001
	})
	dropEid := ad.(*gen.EntityAdd).Eid
	b.send(gen.MsgAction, &gen.Action{Act: 10, Target: dropEid})
	wantErr(b, 17)
	c.waitFor(3*time.Second, func(id uint16, x any) bool {
		ea, ok := x.(*gen.EntityAdd)
		return ok && id == gen.MsgEntityAdd && ea.Eid == dropEid
	})
	c.send(gen.MsgAction, &gen.Action{Act: 10, Target: dropEid})
	c.waitFor(3*time.Second, func(id uint16, x any) bool {
		bd, ok := x.(*gen.BagDelta)
		return ok && id == gen.MsgBagDelta && bd.ItemId == 5001 && bd.Qty >= 3
	})

	// 队长离开 → 解散事件4 给 c
	a.send(gen.MsgPartyOp, &gen.PartyOp{Op: 5})
	c.waitFor(2*time.Second, func(id uint16, x any) bool {
		v, ok := x.(*gen.PartyState)
		return ok && id == gen.MsgPartyState && v.Event == 4
	})
	t.Log("P3 party PASS")
}

// TestProjectileAndAoe 法师一转前槽1火球（line）→ projectile_event 先行、伤害帧延后；
// 一转学雷爆（circle）→ skill_area 先行。elfwood 实战（含 kdir 断言）。
func TestProjectileAndAoe(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	addr, _, stop := startGateMaps(t, s, t.TempDir(), "royalia", "elfwood")
	defer stop()
	idRy, idEw := mapID(t, s, "royalia"), mapID(t, s, "elfwood")

	a, _ := enter(t, addr, "aoe_a", "AoeA", 2) // 法师

	// ---- 弹道段（Lv80 防被反杀；面板×1.2 打 2200HP 低级怪不致死，可读延后伤害）----
	gmOf(a, "level 80")
	gmOf(a, "goto elfwood")
	waitScene(t, a, idEw)
	gmOf(a, "spawnmob")
	_, ad := a.waitFor(3*time.Second, func(id uint16, x any) bool {
		ea, ok := x.(*gen.EntityAdd)
		return ok && id == gen.MsgEntityAdd && ea.Kind == 2
	})
	mob := ad.(*gen.EntityAdd).Eid
	gmOf(a, "heal")
	a.send(gen.MsgAction, &gen.Action{Act: 2, Skill: 1, Target: mob})
	_, pfm := a.waitFor(2*time.Second, func(id uint16, x any) bool {
		return id == gen.MsgProjectileEvent
	})
	pe := pfm.(*gen.ProjectileEvent)
	if pe.Dst != mob || pe.Skill != 1 || pe.Flight == 0 {
		t.Fatalf("projectile %+v", pe)
	}
	var de *gen.DamageEvent
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		a.conn.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		id, x := readFrame(a.conn, a.t)
		if ev, ok := x.(*gen.DamageEvent); ok && id == gen.MsgDamageEvent && ev.Dst == mob && ev.Flags&4 != 0 {
			de = ev
			break
		}
	}
	if de == nil {
		t.Fatal("弹道后未收到技能伤害帧")
	}
	if de.Flags&1 == 0 && de.Dmg == 0 {
		t.Fatalf("命中却零伤害 %+v", de)
	}
	if de.Flags&1 == 0 && de.Kdir > 7 {
		t.Fatalf("命中帧 kdir=%d（应 0..7）", de.Kdir)
	}

	// ---- 转职段（王都命运祭司，同 TestJobChange 流程）----
	gmOf(a, "goto royalia")
	waitScene(t, a, idRy)
	a.send(gen.MsgMoveIntent, &gen.MoveIntent{Dir: 4})
	time.Sleep(450 * time.Millisecond)
	a.send(gen.MsgMoveIntent, &gen.MoveIntent{Dir: 8})
	_, nm := a.waitFor(3*time.Second, func(id uint16, x any) bool {
		ea, ok := x.(*gen.EntityAdd)
		return ok && id == gen.MsgEntityAdd && ea.Kind == 3 && ea.Model == 3104
	})
	npc := nm.(*gen.EntityAdd).Eid
	a.send(gen.MsgNpcTalk, &gen.NpcTalk{Eid: npc})
	a.waitFor(2*time.Second, func(id uint16, x any) bool {
		v, ok := x.(*gen.JobDialog)
		return ok && id == gen.MsgJobDialog && v.Stage == 2
	})
	gmOf(a, "level 80")
	gmOf(a, "gold 500000")
	a.send(gen.MsgNpcTalk, &gen.NpcTalk{Eid: npc})
	a.waitFor(2*time.Second, func(id uint16, x any) bool {
		v, ok := x.(*gen.JobDialog)
		return ok && id == gen.MsgJobDialog && v.State == 1
	})
	a.send(gen.MsgJobOp, &gen.JobOp{Op: 1, Stage: 2})
	a.waitFor(2*time.Second, func(id uint16, x any) bool {
		v, ok := x.(*gen.JobDialog)
		return ok && id == gen.MsgJobDialog && v.State == 2
	})
	gmOf(a, "jobkill 200")
	a.waitFor(2*time.Second, func(id uint16, x any) bool {
		v, ok := x.(*gen.JobDialog)
		return ok && id == gen.MsgJobDialog && v.State == 3
	})
	a.send(gen.MsgJobOp, &gen.JobOp{Op: 2, Stage: 2})
	a.waitFor(2*time.Second, func(id uint16, x any) bool {
		v, ok := x.(*gen.CharInfo)
		return ok && id == gen.MsgCharInfo && v.Stage == 2
	})
	gmOf(a, "give book_mage_2")
	_, bd := a.waitFor(2*time.Second, func(id uint16, x any) bool {
		v, ok := x.(*gen.BagDelta)
		return ok && id == gen.MsgBagDelta && v.ItemId == 6202
	})
	a.send(gen.MsgBagOp, &gen.BagOp{Op: 4, BagSlot: bd.(*gen.BagDelta).Slot})
	a.waitFor(2*time.Second, func(id uint16, x any) bool {
		v, ok := x.(*gen.CharInfo)
		return ok && id == gen.MsgCharInfo && v.Skills&0x02 != 0
	})

	// ---- AoE 段：雷爆 circle → skill_area 先于伤害帧 ----
	gmOf(a, "goto elfwood")
	waitScene(t, a, idEw)
	// spawnmob 常把同一只（上一段没打死）再拖到脚边：按落点(出生+1格)取 eid，不按"新 eid"过滤
	gmOf(a, "spawnmob")
	_, ad = a.waitFor(3*time.Second, func(id uint16, x any) bool {
		ea, ok := x.(*gen.EntityAdd)
		return ok && id == gen.MsgEntityAdd && ea.Kind == 2 && ea.X == 516 && ea.Y == 512
	})
	mob2 := ad.(*gen.EntityAdd).Eid
	gmOf(a, "heal")
	a.send(gen.MsgAction, &gen.Action{Act: 2, Skill: 2, Target: mob2})
	_, sam := a.waitFor(2*time.Second, func(id uint16, x any) bool {
		return id == gen.MsgSkillArea
	})
	sa := sam.(*gen.SkillArea)
	if sa.Kind != 1 || sa.Radius < 8 || sa.Skill != 2 {
		t.Fatalf("skill_area %+v（circle 半径应 ≥2 格=8 四分之一格）", sa)
	}
	a.waitFor(3*time.Second, func(id uint16, x any) bool {
		ev, ok := x.(*gen.DamageEvent)
		return ok && id == gen.MsgDamageEvent && ev.Dst == mob2 && ev.Flags&4 != 0
	})
	t.Log("P3 projectile/aoe PASS")
}

// lo≥100 视为怪方攻击（面板区间），固定 1 点磨血防止低级测试号被脚本值反杀。
const luaFixedDmg = `
function roll_hit(sr, block, r) return true end
function roll_damage(lo, hi, mult, def, r)
  if lo >= 100 then return 1 end
  return %d
end
function crit_roll(agi, r) return false end
`

// startGateLua 带 LuaScript 的 gate（startGateMaps 无该参数，其余同构）。
func startGateLua(t *testing.T, s *dataspec.Store, saveDir, luaPath string, keys ...string) (string, *world.Manager, func()) {
	t.Helper()
	mgr := world.NewManager(world.ManagerOptions{
		Spec: s, Keys: keys, AllowGM: true, SaveDir: saveDir,
		Logger: testLogger(), LuaScript: luaPath,
	})
	g, err := gate.Listen("127.0.0.1:0", s, mgr, agent.Options{AllowGM: true}, testLogger())
	if err != nil {
		mgr.StopAll()
		t.Fatal(err)
	}
	return g.Addr(), mgr, func() { g.Close(); mgr.StopAll() }
}

// waitSkillDmg 轮询玩家平A伤害帧取伤害值（spawnmob 续怪，直到出现 want 值或超时）。
func waitDmg(c *client, timeout time.Duration, want uint16) bool {
	return poll(c, timeout, func(id uint16, x any) bool {
		ev, ok := x.(*gen.DamageEvent)
		return ok && id == gen.MsgDamageEvent && ev.Flags&1 == 0 && ev.Dmg == want
	})
}

// TestLuaHotReload 启动注入 Lua 表 → 伤害走脚本值；GM reloadlua 热载新表即生效；
// 坏表加载失败 → err26 且旧表保留（在线不受影响）。
func TestLuaHotReload(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	dir := t.TempDir()
	luaPath := filepath.Join(dir, "combat.lua")
	if err := os.WriteFile(luaPath, []byte(sprintfLua(12345)), 0o644); err != nil {
		t.Fatal(err)
	}
	addr, mgr, stop := startGateLua(t, s, filepath.Join(dir, "save"), luaPath, "elfwood")
	defer stop()

	a, _ := enter(t, addr, "lua_a", "LuaA", 1)
	gmOf(a, "heal")
	gmOf(a, "spawnmob")
	a.send(gen.MsgAction, &gen.Action{Act: 1}) // 挂机平A：300ms/下
	if !waitDmg(a, 4*time.Second, 12345) {
		mgr.StopAll()
		t.Fatal("Lua 表伤害 12345 未生效")
	}

	// 换新表 + GM 热载（伤害仍须一发秒怪，否则低级号被反击致死断流）
	if err := os.WriteFile(luaPath, []byte(sprintfLua(15000)), 0o644); err != nil {
		t.Fatal(err)
	}
	gmOf(a, "reloadlua")
	a.waitFor(2*time.Second, func(id uint16, x any) bool {
		cp, ok := x.(*gen.ChatPack)
		return ok && id == gen.MsgChatPack && cp.SrcName == "SYS"
	})
	for i := 0; i < 4; i++ { // 高伤秒怪后需续怪
		gmOf(a, "heal")
		gmOf(a, "spawnmob")
		if waitDmg(a, 3*time.Second, 15000) {
			break
		}
		if i == 3 {
			t.Fatal("热载后伤害未变为 15000")
		}
	}

	// 坏表：加载失败 err26，旧表（15000）继续生效
	if err := os.WriteFile(luaPath, []byte("!!! syntax error"), 0o644); err != nil {
		t.Fatal(err)
	}
	gmOf(a, "reloadlua")
	wantErr(a, 26)
	for i := 0; i < 4; i++ {
		gmOf(a, "heal")
		gmOf(a, "spawnmob")
		if waitDmg(a, 3*time.Second, 15000) {
			t.Log("P3 lua hot-reload PASS")
			return
		}
	}
	t.Fatal("坏表回退后旧 Lua 表未保留")
}

func sprintfLua(dmg int) string {
	return fmt.Sprintf(luaFixedDmg, dmg)
}
