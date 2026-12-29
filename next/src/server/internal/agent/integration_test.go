// M0 出口验收：两个 TCP 客户端同图互见 8 向移动，同步延迟 <100ms。
// 覆盖：hello→welcome（digest）→ char_enter→entity_self/enter_scene →
//
//	entity_add 互见 → move_intent → 对端 entity_sync。
package agent_test

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reliquia/server/internal/agent"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/gate"
	"reliquia/server/internal/gen"
	"reliquia/server/internal/repo"
	"reliquia/server/internal/tlv"
	"reliquia/server/internal/world"
)

type client struct {
	t    *testing.T
	conn net.Conn
	name string
}

func dial(t *testing.T, addr, name string) *client {
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("%s dial: %v", name, err)
	}
	return &client{t: t, conn: c, name: name}
}

func (c *client) send(msgID uint16, m interface{ EncodeBody() []byte }) {
	f, err := tlv.AppendFrame(nil, msgID, 0, 1, m.EncodeBody())
	if err != nil {
		c.t.Fatalf("%s frame: %v", c.name, err)
	}
	c.conn.SetWriteDeadline(time.Now().Add(time.Second))
	if _, err := c.conn.Write(f); err != nil {
		c.t.Fatalf("%s write: %v", c.name, err)
	}
}

// recv 在 timeout 内收取下一帧并解码到对应消息结构。
func (c *client) recv(timeout time.Duration) (uint16, any) {
	c.conn.SetReadDeadline(time.Now().Add(timeout))
	id, _, _, body, err := tlv.ReadFrame(c.conn)
	if err != nil {
		if os.Getenv("MU_TEST_TRACE") != "" {
			c.t.Logf("%s recv timeout at id search", c.name)
		}
		c.t.Fatalf("%s read: %v", c.name, err)
	}
	if os.Getenv("MU_TEST_TRACE") != "" {
		c.t.Logf("%s <- 0x%04x %+v", c.name, id, decodeMsg(id, body))
	}
	return id, decodeMsg(id, body)
}

// readFrame 非致命版（超时返回 0,nil），供轮询循环用。
func readFrame(c net.Conn, t *testing.T) (uint16, any) {
	t.Helper()
	id, _, _, body, err := tlv.ReadFrame(c)
	if err != nil {
		return 0, nil
	}
	return id, decodeMsg(id, body)
}

func decodeMsg(id uint16, body []byte) any {
	switch id {
	case gen.MsgWelcome:
		var m gen.Welcome
		m.DecodeBody(body)
		return &m
	case gen.MsgPong:
		var m gen.Pong
		m.DecodeBody(body)
		return &m
	case gen.MsgEnterScene:
		var m gen.EnterScene
		m.DecodeBody(body)
		return &m
	case gen.MsgEntitySelf:
		var m gen.EntitySelf
		m.DecodeBody(body)
		return &m
	case gen.MsgEntityAdd:
		var m gen.EntityAdd
		m.DecodeBody(body)
		return &m
	case gen.MsgEntitySync:
		var m gen.EntitySync
		m.DecodeBody(body)
		return &m
	case gen.MsgEntityDel:
		var m gen.EntityDel
		m.DecodeBody(body)
		return &m
	case gen.MsgError:
		var m gen.Error
		m.DecodeBody(body)
		return &m
	case gen.MsgMapInfo:
		var m gen.MapInfo
		m.DecodeBody(body)
		return &m
	case gen.MsgCharInfo:
		var m gen.CharInfo
		m.DecodeBody(body)
		return &m
	case gen.MsgDamageEvent:
		var m gen.DamageEvent
		m.DecodeBody(body)
		return &m
	case gen.MsgPkState: // P6 B6
		var m gen.PkState
		m.DecodeBody(body)
		return &m
	case gen.MsgSkillCd: // P6 B6-2
		var m gen.SkillCd
		m.DecodeBody(body)
		return &m
	case gen.MsgBuffSync: // P6 B6-4：增益上栈/刷新/到期收尾（漏 case = 端到端断言永远"没收到"）
		var m gen.BuffSync
		m.DecodeBody(body)
		return &m
	case gen.MsgRepairResult: // P6 B6-3
		var m gen.RepairResult
		m.DecodeBody(body)
		return &m
	case gen.MsgMixResult: // P6 B6-5：翅膀合成回执（漏 case = 端到端只能断言到 bag_delta，账单文案就测不到）
		var m gen.MixResult
		m.DecodeBody(body)
		return &m
	case gen.MsgSelfUpdate:
		var m gen.SelfUpdate
		m.DecodeBody(body)
		return &m
	case gen.MsgDeathNotice:
		var m gen.DeathNotice
		m.DecodeBody(body)
		return &m
	case gen.MsgMobHp:
		var m gen.MobHp
		m.DecodeBody(body)
		return &m
	case gen.MsgBagDelta:
		var m gen.BagDelta
		m.DecodeBody(body)
		return &m
	case gen.MsgNpcMenu:
		var m gen.NpcMenu
		m.DecodeBody(body)
		return &m
	case gen.MsgShopEntry:
		var m gen.ShopEntry
		m.DecodeBody(body)
		return &m
	case gen.MsgEnhanceResult:
		var m gen.EnhanceResult
		m.DecodeBody(body)
		return &m
	case gen.MsgJobDialog:
		var m gen.JobDialog
		m.DecodeBody(body)
		return &m
	case gen.MsgChatPack: // P3
		var m gen.ChatPack
		m.DecodeBody(body)
		return &m
	case gen.MsgPartyState:
		var m gen.PartyState
		m.DecodeBody(body)
		return &m
	case gen.MsgPartyMember:
		var m gen.PartyMember
		m.DecodeBody(body)
		return &m
	case gen.MsgProjectileEvent:
		var m gen.ProjectileEvent
		m.DecodeBody(body)
		return &m
	case gen.MsgSkillArea:
		var m gen.SkillArea
		m.DecodeBody(body)
		return &m
	case gen.MsgEquipSync: // P4
		var m gen.EquipSync
		m.DecodeBody(body)
		return &m
	case gen.MsgAuthOk: // P6 B1
		var m gen.AuthOk
		m.DecodeBody(body)
		return &m
	case gen.MsgKick: // P6 B1
		var m gen.Kick
		m.DecodeBody(body)
		return &m
	case gen.MsgNotice: // P6 B4
		var m gen.Notice
		m.DecodeBody(body)
		return &m
	case gen.MsgRedirectUpdate: // P6 B5
		var m gen.RedirectUpdate
		m.DecodeBody(body)
		return &m
	case gen.MsgAccountState: // P6 C0-5：改密/注销的结果帧
		var m gen.AccountState
		m.DecodeBody(body)
		return &m
	default:
		return nil
	}
}

// waitFor 轮收直至出现谓词满意的消息（跳过无关帧）。
func (c *client) waitFor(timeout time.Duration, want func(id uint16, msg any) bool) (uint16, any) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		id, msg := c.recv(time.Until(deadline))
		if want(id, msg) {
			return id, msg
		}
	}
	c.t.Fatalf("%s: timed out waiting for message", c.name)
	return 0, nil
}

func repoRoot() string {
	return repo.Root()
}

func startGate(t *testing.T, s *dataspec.Store, saveDir string) (addr string, stop func()) {
	t.Helper()
	addr, _, stop = startGateMaps(t, s, saveDir, "elfwood")
	return
}

// startGateMaps P2：多图为常态（Manager 路由）；单图测试传一个 key 即可。
func startGateMaps(t *testing.T, s *dataspec.Store, saveDir string, keys ...string) (addr string, mgr *world.Manager, stop func()) {
	t.Helper()
	mgr = world.NewManager(world.ManagerOptions{
		Spec: s, Keys: keys, AllowGM: true, SaveDir: saveDir, Logger: testLogger(),
	})
	g, err := gate.Listen("127.0.0.1:0", s, mgr, agent.Options{AllowGM: true}, testLogger())
	if err != nil {
		mgr.StopAll()
		t.Fatal(err)
	}
	return g.Addr(), mgr, func() { g.Close(); mgr.StopAll() }
}

func TestM0TwoClientsSeeMovement(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	s.Get().Config.Session.SuspendTTL = 1 // P2：断线先进 SUSPENDED，到期才真正离场
	addr, stop := startGate(t, s, t.TempDir())
	defer stop()

	a := dial(t, addr, "alice")
	a.send(gen.MsgHello, &gen.Hello{ProtoVer: uint16(gen.ProtoVer), Platform: 0, Tier: 0, Cred: "alice"})
	_, w := a.waitFor(time.Second, func(id uint16, msg any) bool { return id == gen.MsgWelcome })
	if got := w.(*gen.Welcome).SpecDigest; got != s.Get().Digest {
		t.Fatalf("welcome digest %q != spec %q", got, s.Get().Digest)
	}
	a.send(gen.MsgCharEnter, &gen.CharEnter{Name: "Alice", Class: 1})
	_, selfA := a.waitFor(time.Second, func(id uint16, msg any) bool { return id == gen.MsgEntitySelf })
	eidA := selfA.(*gen.EntitySelf).Eid

	b := dial(t, addr, "bob")
	b.send(gen.MsgHello, &gen.Hello{ProtoVer: uint16(gen.ProtoVer), Platform: 0, Tier: 2, Cred: "bob"})
	b.waitFor(time.Second, func(id uint16, msg any) bool { return id == gen.MsgWelcome })
	b.send(gen.MsgCharEnter, &gen.CharEnter{Name: "Bob", Class: 3})
	b.waitFor(time.Second, func(id uint16, msg any) bool { return id == gen.MsgEntitySelf })

	// 互见 entity_add
	_, addB := a.waitFor(time.Second, func(id uint16, msg any) bool {
		return id == gen.MsgEntityAdd && msg.(*gen.EntityAdd).Name == "Bob"
	})
	_, addA := b.waitFor(time.Second, func(id uint16, msg any) bool {
		return id == gen.MsgEntityAdd && msg.(*gen.EntityAdd).Name == "Alice"
	})
	if addA.(*gen.EntityAdd).Eid != eidA {
		t.Fatalf("bob sees alice eid %08x != %08x", addA.(*gen.EntityAdd).Eid, eidA)
	}
	if addB.(*gen.EntityAdd).Kind != 1 || addB.(*gen.EntityAdd).Model != 3 {
		t.Fatalf("bob add wrong: %+v", addB)
	}

	// alice 向东（dir=2）持续移动，bob 应在 100ms 内看到同步位移
	a.send(gen.MsgMoveIntent, &gen.MoveIntent{Dir: 2, Seq: 1, T: 0})
	start := time.Now()
	var lastX uint16
	syncs := 0
	for time.Since(start) < 500*time.Millisecond && syncs < 5 {
		id, msg := b.recv(500 * time.Millisecond)
		if id == gen.MsgEntitySync && msg.(*gen.EntitySync).Eid == eidA {
			if time.Since(start) > 100*time.Millisecond && syncs == 0 {
				t.Fatalf("first entity_sync late: %v", time.Since(start))
			}
			lastX = msg.(*gen.EntitySync).X
			syncs++
		}
	}
	if syncs == 0 {
		t.Fatal("bob never saw alice entity_sync")
	}
	if first, _ := b.recv(time.Second); first == gen.MsgError {
		t.Fatal("unexpected error frame")
	}
	if lastX <= uint16(128*4) { // elfwood 出生 (128,128)=512 个 1/4tile，向东必须已离开出生点
		t.Fatalf("alice x=%d did not move from birth", lastX)
	}
	fmt.Println("M0 ok: alice eid moved, bob received syncs:", syncs)

	// alice 断线 → SUSPENDED 1s 到期 → bob 收到 entity_del
	a.conn.Close()
	b.waitFor(4*time.Second, func(id uint16, msg any) bool {
		return id == gen.MsgEntityDel && msg.(*gen.EntityDel).Eid == eidA
	})
}

// TestElfwoodCombatSlice 仙踪林战斗竖切验收：
// map_info/char_info → gm level/spawnmob → 智能攻击 damage_event/mob_hp →
// killnearest 经验结算 self_update → stat_alloc → killme 死亡/act9 复活 → 离场存盘。
func TestElfwoodCombatSlice(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	saveDir := t.TempDir()
	addr, stop := startGate(t, s, saveDir)
	defer stop()

	a := dial(t, addr, "combat")
	a.send(gen.MsgHello, &gen.Hello{ProtoVer: uint16(gen.ProtoVer), Platform: 0, Tier: 0, Cred: "combat"})
	a.waitFor(time.Second, func(id uint16, m any) bool { return id == gen.MsgWelcome })
	a.send(gen.MsgCharEnter, &gen.CharEnter{Name: "Combat", Class: 1})
	// 统一进场序列：enter_scene → map_info → char_info → entity_self → self_update（waitFor 消耗式，按序等）
	_, mi := a.waitFor(2*time.Second, func(id uint16, m any) bool { return id == gen.MsgMapInfo })
	if got := mi.(*gen.MapInfo).Biome; got != "forest" {
		t.Fatalf("map_info biome %q != forest", got)
	}
	_, ci := a.waitFor(2*time.Second, func(id uint16, m any) bool { return id == gen.MsgCharInfo })
	if ci.(*gen.CharInfo).Level != 1 {
		t.Fatalf("enter level %d != 1", ci.(*gen.CharInfo).Level)
	}
	_, self := a.waitFor(2*time.Second, func(id uint16, m any) bool { return id == gen.MsgEntitySelf })
	eid := self.(*gen.EntitySelf).Eid

	// 升到 60（仙踪林 45~85 级怪区）
	a.send(gen.MsgGmCmd, &gen.GmCmd{Cmd: "level 60"})
	_, ci60 := a.waitFor(2*time.Second, func(id uint16, m any) bool {
		return id == gen.MsgCharInfo && m.(*gen.CharInfo).Level == 60
	})
	freeWant := int(ci60.(*gen.CharInfo).Free)
	if freeWant < 5*59-10 {
		t.Fatalf("level 60 free=%d too low", freeWant)
	}

	// 拉最低级怪（叶灵 Lv45，1018）到脚边
	a.send(gen.MsgGmCmd, &gen.GmCmd{Cmd: "spawnmob"})

	// 智能攻击（target=0 自动选最近）：300ms 一刀，怪 eid 由 damage_event.dst 反推
	a.send(gen.MsgAction, &gen.Action{Act: 1, Target: 0})
	deadline := time.Now().Add(4 * time.Second)
	var mobEid uint32
	hits, dealt := 0, 0
	lowHp := false
	for time.Now().Before(deadline) && (hits < 3 || !lowHp) {
		a.conn.SetReadDeadline(time.Now().Add(4 * time.Second))
		_, m := readFrame(a.conn, t)
		switch v := m.(type) {
		case *gen.DamageEvent:
			if v.Src == eid && (mobEid == 0 || v.Dst == mobEid) {
				mobEid = v.Dst
				hits++
				if v.Flags&1 == 0 { // 非 miss
					dealt++
				}
			}
		case *gen.MobHp:
			if v.Eid == mobEid && mobEid != 0 && v.Hp < v.Max {
				lowHp = true
			}
		}
	}
	if mobEid == 0 || hits < 3 {
		t.Fatalf("only %d damage_events vs mob %08x in 4s (want >=3, cd 300ms)", hits, mobEid)
	}
	if dealt == 0 {
		t.Fatal("all hits missed at level 60 vs lv45 mob")
	}
	if !lowHp {
		t.Fatal("mob hp bar never dropped")
	}

	// 技能：slot1（战士 Power Strike）应带 DFSkill 标记并扣蓝
	a.send(gen.MsgAction, &gen.Action{Act: 2, Target: mobEid, Skill: 1})
	_, sk := a.waitFor(2*time.Second, func(id uint16, m any) bool {
		return id == gen.MsgDamageEvent && m.(*gen.DamageEvent).Flags&4 != 0 && m.(*gen.DamageEvent).Skill == 1
	})
	_ = sk

	// 击杀 → death_notice + 经验入账
	a.send(gen.MsgGmCmd, &gen.GmCmd{Cmd: "killnearest"})
	a.waitFor(2*time.Second, func(id uint16, m any) bool {
		return id == gen.MsgDeathNotice && m.(*gen.DeathNotice).Eid == mobEid
	})
	_, xp := a.waitFor(2*time.Second, func(id uint16, m any) bool {
		return id == gen.MsgSelfUpdate && m.(*gen.SelfUpdate).Exp > 0
	})
	if xp.(*gen.SelfUpdate).Level != 60 {
		t.Fatalf("unexpected level jump: %d", xp.(*gen.SelfUpdate).Level)
	}

	// 加点 10 力 → self_update free 减少
	a.send(gen.MsgStatAlloc, &gen.StatAlloc{Axis: 1, Points: 10})
	_, su := a.waitFor(2*time.Second, func(id uint16, m any) bool {
		return id == gen.MsgSelfUpdate && m.(*gen.SelfUpdate).Free < uint16(freeWant)
	})
	if got := su.(*gen.SelfUpdate).Free; got != uint16(freeWant-10) {
		t.Fatalf("free after alloc %d != %d", got, freeWant-10)
	}

	// 玩家阵亡 → death_notice(self) → act9 复活回出生点半血
	a.send(gen.MsgGmCmd, &gen.GmCmd{Cmd: "killme"})
	a.waitFor(2*time.Second, func(id uint16, m any) bool {
		return id == gen.MsgDeathNotice && m.(*gen.DeathNotice).Eid == eid
	})
	a.send(gen.MsgAction, &gen.Action{Act: 9})
	_, rs := a.waitFor(2*time.Second, func(id uint16, m any) bool { return id == gen.MsgEntitySelf })
	if rs.(*gen.EntitySelf).X != uint16(128*4) {
		t.Fatalf("respawn x=%d != birth 512", rs.(*gen.EntitySelf).X)
	}

	// 断线 → 落盘（等级/加点持久化）
	a.conn.Close()
	for i := 0; i < 40; i++ {
		if b, err := os.ReadFile(filepath.Join(saveDir, "char_combat.json")); err == nil && len(b) > 0 {
			if !strings.Contains(string(b), `"level": 60`) {
				t.Fatalf("save missing level: %s", b)
			}
			if !strings.Contains(string(b), `"alloc_str": 10`) {
				t.Fatalf("save missing alloc: %s", b)
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("char save file never appeared")
}

// TestItemsRoundTrip P0 物品地基验收：
// 基线面板 → gm give → bag_delta 落格 → 穿戴改面板（武器攻/防具防）→ 职业/等级需求拒绝 →
// 卸下回包 → 丢弃 → 断线存盘 → 重连全量下发（含装备区）。
func TestItemsRoundTrip(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	saveDir := t.TempDir()
	addr, stop := startGate(t, s, saveDir)
	defer stop()

	a := dial(t, addr, "items")
	a.send(gen.MsgHello, &gen.Hello{ProtoVer: uint16(gen.ProtoVer), Platform: 0, Tier: 0, Cred: "items"})
	a.waitFor(time.Second, func(id uint16, m any) bool { return id == gen.MsgWelcome })
	a.send(gen.MsgCharEnter, &gen.CharEnter{Name: "Items", Class: 1})
	_, ci0 := a.waitFor(2*time.Second, func(id uint16, m any) bool { return id == gen.MsgCharInfo })
	base := ci0.(*gen.CharInfo)
	// 战士 Lv1：atkMin=1+28·0.4+2=14，atkMax=14+7+5=26，def=20/20=1
	if base.AtkMin != 14 || base.AtkMax != 26 || base.Def != 1 {
		t.Fatalf("warrior lv1 base atk %d-%d def %d != 14-26 def 1", base.AtkMin, base.AtkMax, base.Def)
	}

	deltaWant := func(zone, slot uint8, item uint16, qty uint8) func(uint16, any) bool {
		return func(id uint16, m any) bool {
			bd, ok := m.(*gen.BagDelta)
			return ok && id == gen.MsgBagDelta && bd.Zone == zone && bd.Slot == slot && bd.ItemId == item && bd.Qty == qty
		}
	}
	give := func(key string) { a.send(gen.MsgGmCmd, &gen.GmCmd{Cmd: "give " + key}) }

	// 发武器 → 格 1
	give("war_sword_t1")
	a.waitFor(2*time.Second, deltaWant(0, 1, 1001, 1))
	// 发法杖（法师限定）→ 格 2；发 T2 剑（Lv28 需求）→ 格 3；发皮帽 → 格 4
	give("mage_staff_t1")
	a.waitFor(2*time.Second, deltaWant(0, 2, 1101, 1))
	give("war_sword_t2")
	a.waitFor(2*time.Second, deltaWant(0, 3, 1002, 1))
	give("helm_t1")
	a.waitFor(2*time.Second, deltaWant(0, 4, 4001, 1))

	// 穿戴铁脊短剑：格 1 清空、装备区武器位出现、面板 +6/+12
	a.send(gen.MsgBagOp, &gen.BagOp{Op: 1, BagSlot: 1})
	a.waitFor(2*time.Second, deltaWant(0, 1, 0, 0))
	a.waitFor(2*time.Second, deltaWant(1, 1, 1001, 1))
	_, ciSword := a.waitFor(2*time.Second, func(id uint16, m any) bool { return id == gen.MsgCharInfo })
	if got := ciSword.(*gen.CharInfo); got.AtkMin != 20 || got.AtkMax != 38 {
		t.Fatalf("after equip sword atk %d-%d != 20-38", got.AtkMin, got.AtkMax)
	}

	// 职业不符：法杖 → error 12
	a.send(gen.MsgBagOp, &gen.BagOp{Op: 1, BagSlot: 2})
	_, er := a.waitFor(2*time.Second, func(id uint16, m any) bool {
		return id == gen.MsgError && m.(*gen.Error).Code == 12
	})
	_ = er
	// 等级不足：T2 剑（Lv28）→ error 12
	a.send(gen.MsgBagOp, &gen.BagOp{Op: 1, BagSlot: 3})
	a.waitFor(2*time.Second, func(id uint16, m any) bool {
		return id == gen.MsgError && m.(*gen.Error).Code == 12
	})

	// 穿皮帽：def 1+4=5
	a.send(gen.MsgBagOp, &gen.BagOp{Op: 1, BagSlot: 4})
	a.waitFor(2*time.Second, deltaWant(1, 2, 4001, 1))
	_, ciHelm := a.waitFor(2*time.Second, func(id uint16, m any) bool {
		return id == gen.MsgCharInfo && m.(*gen.CharInfo).Def == 5
	})
	_ = ciHelm

	// 卸下武器 → 回最低空格 1，面板回基线
	a.send(gen.MsgBagOp, &gen.BagOp{Op: 2, EquipSlot: 1})
	a.waitFor(2*time.Second, deltaWant(1, 1, 0, 0))
	a.waitFor(2*time.Second, deltaWant(0, 1, 1001, 1))
	a.waitFor(2*time.Second, func(id uint16, m any) bool {
		got := m.(*gen.CharInfo)
		return id == gen.MsgCharInfo && got.AtkMin == 14 && got.AtkMax == 26 && got.Def == 5
	})

	// 丢弃法杖（格 2）
	a.send(gen.MsgBagOp, &gen.BagOp{Op: 3, BagSlot: 2})
	a.waitFor(2*time.Second, deltaWant(0, 2, 0, 0))

	// 断线存盘：剑（包内）+ 皮帽（装备区）+ T2 剑
	a.conn.Close()
	var saved []byte
	for i := 0; i < 40; i++ {
		if b, err := os.ReadFile(filepath.Join(saveDir, "char_items.json")); err == nil && strings.Contains(string(b), `"item": 1001`) {
			saved = b
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if saved == nil {
		t.Fatal("item save never persisted")
	}
	for _, want := range []string{`"bag"`, `"equip"`, `"item": 1002`, `"item": 4001`} {
		if !strings.Contains(string(saved), want) {
			t.Fatalf("save missing %s: %s", want, saved)
		}
	}

	// 重连：全量下发（装备区皮帽 + 背包 1001/1002，法杖已丢）
	b := dial(t, addr, "items2")
	b.send(gen.MsgHello, &gen.Hello{ProtoVer: uint16(gen.ProtoVer), Platform: 0, Tier: 0, Cred: "items"})
	b.waitFor(time.Second, func(id uint16, m any) bool { return id == gen.MsgWelcome })
	b.send(gen.MsgCharEnter, &gen.CharEnter{Name: "Items", Class: 1})
	b.waitFor(2*time.Second, func(id uint16, m any) bool { return id == gen.MsgCharInfo && m.(*gen.CharInfo).Def == 5 })
	b.waitFor(2*time.Second, deltaWant(1, 2, 4001, 1))
	b.waitFor(2*time.Second, deltaWant(0, 1, 1001, 1))
	b.waitFor(2*time.Second, deltaWant(0, 3, 1002, 1))
	b.conn.Close()
	fmt.Println("P0 items roundtrip PASS")
}

// TestDropPickupShopEnhance — P1 验收：NPC 货架买卖/卖出、掉落实体拾取与首拾保护、
// 技能书学习闸门、强化台 +1~+6 必成段 + 材料不足拒绝 + +7 失败降级路径（装备不消失）。
func TestDropPickupShopEnhance(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	saveDir := t.TempDir()
	addr, stop := startGate(t, s, saveDir)
	defer stop()

	a := dial(t, addr, "shopA")
	a.send(gen.MsgHello, &gen.Hello{ProtoVer: uint16(gen.ProtoVer), Cred: "shopA"})
	a.waitFor(time.Second, func(id uint16, m any) bool { return id == gen.MsgWelcome })
	a.send(gen.MsgCharEnter, &gen.CharEnter{Name: "ShopA", Class: 1})
	a.waitFor(2*time.Second, func(id uint16, m any) bool { return id == gen.MsgCharInfo })

	deltaWant := func(zone, slot uint8, item uint16, qty uint8) func(uint16, any) bool {
		return func(id uint16, m any) bool {
			bd, ok := m.(*gen.BagDelta)
			return ok && id == gen.MsgBagDelta && bd.Zone == zone && bd.Slot == slot && bd.ItemId == item && bd.Qty == qty
		}
	}
	itemDelta := func(item uint16, qty uint8) func(uint16, any) bool {
		return func(id uint16, m any) bool {
			bd, ok := m.(*gen.BagDelta)
			return ok && id == gen.MsgBagDelta && bd.Zone == 0 && bd.ItemId == item && bd.Qty == qty
		}
	}
	npcEid := func(model uint16) uint32 {
		_, m := a.waitFor(3*time.Second, func(id uint16, msg any) bool {
			ea, ok := msg.(*gen.EntityAdd)
			return ok && id == gen.MsgEntityAdd && ea.Kind == 3 && ea.Model == model
		})
		return m.(*gen.EntityAdd).Eid
	}
	gm := func(cmdStr string) { a.send(gen.MsgGmCmd, &gen.GmCmd{Cmd: cmdStr}) }

	// 出生点 ≤3 格的三件套 NPC（npcs.toml ew_*，elfwood 出生 128,128）
	shopEid := npcEid(3101)
	smithEid := npcEid(3102) // C3：强化台锻造师（ew_enhance@126,128，func=enhance，距出生 2 格）；seed 顺序 shop 先 enhance 后，连着捞不漏
	a.send(gen.MsgNpcTalk, &gen.NpcTalk{Eid: shopEid})
	_, menuM := a.waitFor(2*time.Second, func(id uint16, m any) bool {
		nm, ok := m.(*gen.NpcMenu)
		return ok && id == gen.MsgNpcMenu && nm.Mode == 1 && nm.Count > 0
	})
	menu := menuM.(*gen.NpcMenu)
	if int(menu.Count) < 8 { // ew_shop：T3 武器×3 + 防具×5（≥8 件）+ 宝石，货架下限哨兵
		t.Fatalf("ew_shop count %d too small", menu.Count)
	}
	_, se := a.waitFor(2*time.Second, func(id uint16, m any) bool { return id == gen.MsgShopEntry })
	if se.(*gen.ShopEntry).ItemId == 0 {
		t.Fatal("empty shop_entry")
	}

	// 买 5×辉石·命 → 格 1 堆叠；金币 1e8 - 100000
	gm("gold 100000000")
	a.waitFor(2*time.Second, func(id uint16, m any) bool {
		su, ok := m.(*gen.SelfUpdate)
		return ok && id == gen.MsgSelfUpdate && su.Gold == 100000000
	})
	a.send(gen.MsgShopBuy, &gen.ShopBuy{ItemId: 5001, Qty: 5})
	a.waitFor(2*time.Second, deltaWant(0, 1, 5001, 5))
	a.waitFor(2*time.Second, func(id uint16, m any) bool {
		su, ok := m.(*gen.SelfUpdate)
		return ok && id == gen.MsgSelfUpdate && su.Gold == 100000000-100000
	})
	// 买 T1 剑（非堆叠）→ 格 2；卖回 → 格 2 清空、+175（350/2）
	a.send(gen.MsgShopBuy, &gen.ShopBuy{ItemId: 1001, Qty: 1})
	a.waitFor(2*time.Second, deltaWant(0, 2, 1001, 1))
	a.send(gen.MsgShopSell, &gen.ShopSell{BagSlot: 2})
	a.waitFor(2*time.Second, deltaWant(0, 2, 0, 0))
	a.waitFor(2*time.Second, func(id uint16, m any) bool {
		su, ok := m.(*gen.SelfUpdate)
		return ok && id == gen.MsgSelfUpdate && su.Gold == 100000000-100000-350+175
	})
	// 非货架商品拒绝：helmet_t4（不在 ew_shop 货架）→ error 16
	a.send(gen.MsgShopBuy, &gen.ShopBuy{ItemId: 4004, Qty: 1})
	a.waitFor(2*time.Second, func(id uint16, m any) bool {
		return id == gen.MsgError && m.(*gen.Error).Code == 16
	})

	// 掉落实体：GM 造一件盔（owner=A，5s 首拾）→ A 拾取入格 2
	gm("drop helm_t1")
	dropEid := uint32(0)
	_, dm := a.waitFor(3*time.Second, func(id uint16, m any) bool {
		ea, ok := m.(*gen.EntityAdd)
		return ok && id == gen.MsgEntityAdd && ea.Kind == 4 && ea.Model == 4001
	})
	dropEid = dm.(*gen.EntityAdd).Eid
	a.send(gen.MsgAction, &gen.Action{Act: 10, Target: dropEid})
	a.waitFor(2*time.Second, deltaWant(0, 2, 4001, 1))

	// 首拾保护：B 抢拾 → error 17
	b := dial(t, addr, "shopB")
	b.send(gen.MsgHello, &gen.Hello{ProtoVer: uint16(gen.ProtoVer), Cred: "shopB"})
	b.waitFor(time.Second, func(id uint16, m any) bool { return id == gen.MsgWelcome })
	b.send(gen.MsgCharEnter, &gen.CharEnter{Name: "ShopB", Class: 3})
	b.waitFor(2*time.Second, func(id uint16, m any) bool { return id == gen.MsgCharInfo })
	// A 已拾走上一件；再造一件（owner=A）让 B 撞 5s 首拾保护
	gm("drop falcon_feather")
	drop2 := uint32(0)
	for drop2 == 0 {
		_, dm := a.waitFor(3*time.Second, func(id uint16, m any) bool {
			ea, ok := m.(*gen.EntityAdd)
			return ok && id == gen.MsgEntityAdd && ea.Kind == 4 && ea.Model == 5006
		})
		drop2 = dm.(*gen.EntityAdd).Eid
	}
	b.waitFor(3*time.Second, func(id uint16, m any) bool {
		ea, ok := m.(*gen.EntityAdd)
		return ok && id == gen.MsgEntityAdd && ea.Eid == drop2
	})
	b.send(gen.MsgAction, &gen.Action{Act: 10, Target: drop2})
	b.waitFor(2*time.Second, func(id uint16, m any) bool {
		return id == gen.MsgError && m.(*gen.Error).Code == 17
	})
	b.conn.Close()

	// 技能书（P2 闸门修订）：二段技能需一转 → 一转前读书 error 22；未学槽施放 error 21。
	// 一转后学习路径由 TestJobChange 验收。
	gm("give book_war_2")
	_, bd := a.waitFor(2*time.Second, itemDelta(6102, 1))
	bkSlot := bd.(*gen.BagDelta).Slot
	a.send(gen.MsgBagOp, &gen.BagOp{Op: 4, BagSlot: bkSlot})
	a.waitFor(2*time.Second, func(id uint16, m any) bool {
		return id == gen.MsgError && m.(*gen.Error).Code == 22
	})
	a.send(gen.MsgBagOp, &gen.BagOp{Op: 3, BagSlot: bkSlot}) // 丢弃腾格，保持后续格位断言不变
	a.waitFor(2*time.Second, deltaWant(0, bkSlot, 0, 0))
	a.send(gen.MsgAction, &gen.Action{Act: 2, Skill: 3})
	a.waitFor(2*time.Second, func(id uint16, m any) bool {
		return id == gen.MsgError && m.(*gen.Error).Code == 21
	})

	// 强化：补命石到 25 颗；+1~+6 rate=100 必成
	gm("give gem_bless 0 20")
	a.waitFor(2*time.Second, itemDelta(5001, 25))
	a.send(gen.MsgShopBuy, &gen.ShopBuy{ItemId: 1001, Qty: 1})
	a.waitFor(2*time.Second, deltaWant(0, 3, 1001, 1))
	for want := 1; want <= 6; want++ {
		a.send(gen.MsgEnhanceOp, &gen.EnhanceOp{NpcEid: smithEid, BagSlot: 3})
		_, em := a.waitFor(2*time.Second, func(id uint16, m any) bool {
			er, ok := m.(*gen.EnhanceResult)
			return ok && id == gen.MsgEnhanceResult && er.BagSlot == 3
		})
		er := em.(*gen.EnhanceResult)
		if er.Event != 1 || int(er.NewPlus) != want {
			t.Fatalf("enhance to +%d got event=%d plus=%d", want, er.Event, er.NewPlus)
		}
	}
	// 注：6 次耗石后的堆叠增量(19)已随循环内 EnhanceResult 一并到达并被吞掉，
	// 堆数正确性由 give 时的 25 断言 + 后续 error 19（材料校验读实时堆）间接保证。
	// +7 缺魂石 → error 19（先扣后判的回归防线：材料不足必须整单拒绝）
	a.send(gen.MsgEnhanceOp, &gen.EnhanceOp{NpcEid: smithEid, BagSlot: 3})
	a.waitFor(2*time.Second, func(id uint16, m any) bool {
		return id == gen.MsgError && m.(*gen.Error).Code == 19
	})
	// 给足混沌段材料（+10 需 bless/soul/harmony 各 1，cost 2M/次）
	gm("give gem_soul 0 30")
	a.waitFor(2*time.Second, itemDelta(5002, 30))
	gm("give gem_harmony 0 20")
	a.waitFor(2*time.Second, itemDelta(5004, 20))
	// +10 down_to_6 失败路径：每轮发一把全新 +9 武器独立掷 55%；
	// 30 轮全成概率 0.55^30 ≈ 2e-8，必见 event2 且装备保留（回落 +6）。
	sawFail := false
	for i := 0; i < 30 && !sawFail; i++ {
		gm("give war_sword_t1 9")
		_, gd := a.waitFor(2*time.Second, func(id uint16, m any) bool {
			b, ok := m.(*gen.BagDelta)
			return ok && id == gen.MsgBagDelta && b.Zone == 0 && b.ItemId == 1001 && b.Plus == 9 && b.Qty == 1
		})
		wSlot := gd.(*gen.BagDelta).Slot
		a.send(gen.MsgEnhanceOp, &gen.EnhanceOp{NpcEid: smithEid, BagSlot: wSlot})
		_, em := a.waitFor(3*time.Second, func(id uint16, m any) bool {
			er, ok := m.(*gen.EnhanceResult)
			return ok && id == gen.MsgEnhanceResult && er.BagSlot == wSlot
		})
		er := em.(*gen.EnhanceResult)
		if er.Event == 2 {
			sawFail = true
			if er.NewPlus != 6 {
				t.Fatalf("chaos +10 fail down_to_6 got plus=%d", er.NewPlus)
			}
		}
	}
	if !sawFail {
		t.Fatal("30 attempts at 65% never failed (rng broken?)")
	}
	a.conn.Close()
	fmt.Println("P1 drop/shop/enhance roundtrip PASS")
}

// ---------- P6 B6-5：翅膀合成端到端（mix_journal 帧记账）----------

// mixJournal 一次合成流程的帧账本。
//
// 合成连发多条帧且顺序不完全固定（逐格 bag_delta 先于 mix_result），而 waitFor 是消耗式读取——
// 等错一条就把后面那条永久读丢。所以这里先收进账本，再按断言查账。
type mixJournal struct {
	npcs  map[uint16]uint32 // NPC model → eid
	cells map[uint8]mixCell // 背包格（zone 0）→ 内容；qty=0 即删格
	errs  []*gen.Error      // 按序
	menus []*gen.NpcMenu    // 按序
	mixes []*gen.MixResult  // 按序
	level uint16            // self_update/char_info 的等级
	infos int               // char_info 帧数（面板重发次数）
}

type mixCell struct {
	item      uint16
	qty, plus uint8
}

func (j *mixJournal) push(id uint16, m any) {
	switch msg := m.(type) {
	case *gen.EntityAdd:
		if id == gen.MsgEntityAdd && msg.Kind == 3 {
			j.npcs[msg.Model] = msg.Eid
		}
	case *gen.Error:
		j.errs = append(j.errs, msg)
	case *gen.NpcMenu:
		j.menus = append(j.menus, msg)
	case *gen.MixResult:
		j.mixes = append(j.mixes, msg)
	case *gen.BagDelta:
		// 按格记账，不按件：宝石会跨格堆叠，"最后一格的 delta"不等于总量
		if id == gen.MsgBagDelta && msg.Zone == 0 {
			if msg.Qty == 0 {
				delete(j.cells, msg.Slot)
			} else {
				j.cells[msg.Slot] = mixCell{item: msg.ItemId, qty: msg.Qty, plus: msg.Plus}
			}
		}
	case *gen.SelfUpdate:
		if msg.Level > 0 && msg.Level > j.level {
			j.level = msg.Level
		}
	case *gen.CharInfo: // GM level 的回执走 char_info（面板才是玩家看见的那份）
		j.infos++
		if msg.Level > j.level {
			j.level = msg.Level
		}
	}
}

// countOf 该件在背包里的总量（跨格求和）。
func (j *mixJournal) countOf(item uint16) uint8 {
	var n uint8
	for _, c := range j.cells {
		if c.item == item {
			n += c.qty
		}
	}
	return n
}

// slotOf 该件所在的第一个格（0=不在包里）。
func (j *mixJournal) slotOf(item uint16) uint8 {
	for slot, c := range j.cells {
		if c.item == item {
			return slot
		}
	}
	return 0
}

// TestB65WingMixOverWire P6 B6-5 出口锚：TCP 帧一路走到 onMixOp 并回得来。
// 世界层锚（b6_mix_test.go）逐分支验裁决，这里钉四件事：
// 拒绝链（找错人 / 代数不存在 / 材料不足 / 关键格不合）都出声且不吞料、面板 mode=5+wing_mask、
// 真合成成功后翅膀落格、翅膀不上修理清单。
func TestB65WingMixOverWire(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	saveDir := t.TempDir()
	addr, stop := startGate(t, s, saveDir)
	defer stop()

	a := dial(t, addr, "mixA")
	a.send(gen.MsgHello, &gen.Hello{ProtoVer: uint16(gen.ProtoVer), Cred: "mixA"})
	a.waitFor(time.Second, func(id uint16, m any) bool { return id == gen.MsgWelcome })

	j := &mixJournal{npcs: map[uint16]uint32{}, cells: map[uint8]mixCell{}}
	gm := func(cmd string) { a.send(gen.MsgGmCmd, &gen.GmCmd{Cmd: cmd}) }
	// drain 收帧直到 want 成立或超时（非致命：超时由下面的断言报"缺哪一帧"）
	drain := func(d time.Duration, want func() bool) {
		t.Helper()
		deadline := time.Now().Add(d)
		for time.Now().Before(deadline) && !want() {
			a.conn.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
			j.push(readFrame(a.conn, t))
		}
	}
	// lastErr 取第 n 条 error（从 1 数），并校验文案
	codes := func() []uint16 {
		out := make([]uint16, 0, len(j.errs))
		for _, e := range j.errs {
			out = append(out, e.Code)
		}
		return out
	}
	lastErr := func(n int, code uint16, want string) {
		t.Helper()
		drain(2*time.Second, func() bool { return len(j.errs) >= n })
		if len(j.errs) < n {
			t.Fatalf("第 %d 条 error 没到（收到码 %v）", n, codes())
		}
		er := j.errs[n-1]
		if er.Code != code || !strings.Contains(er.Message, want) {
			t.Fatalf("error 期望 %d/%q，得 %d/%q", code, want, er.Code, er.Message)
		}
	}

	a.send(gen.MsgCharEnter, &gen.CharEnter{Name: "MixA", Class: 1})
	gm("level 120") // 1 级小号会被风语林的怪砍死；死人不在场，这条锚不测复活
	drain(4*time.Second, func() bool {
		return j.level >= 120 && j.npcs[3106] != 0 && j.npcs[3101] != 0 && j.npcs[3102] != 0
	})
	if j.level < 120 {
		t.Fatalf("GM level 没生效：%d", j.level)
	}
	mixEid, shopEid, smithEid := j.npcs[3106], j.npcs[3101], j.npcs[3102]
	row := s.Get().WingByGen(1)
	wing := s.Get().ItemByKey("wing_falcon")
	if row == nil || wing == nil {
		t.Fatal("gen1 配方或 wing_falcon 产出件没解析")
	}

	// 拒绝链（全在扣料之前，所以可以连着试）
	a.send(gen.MsgMixOp, &gen.MixOp{NpcEid: shopEid, Gen: 1})
	lastErr(1, gen.ErrItemUnknown, "不做翅膀")
	a.send(gen.MsgMixOp, &gen.MixOp{NpcEid: mixEid, Gen: 8})
	lastErr(2, gen.ErrMixGenBad, "没有第 8 代")
	a.send(gen.MsgMixOp, &gen.MixOp{NpcEid: mixEid, Gen: 1})
	lastErr(3, gen.ErrNeedMaterial, "材料不足")
	for slot, c := range j.cells {
		t.Fatalf("四条拒绝吃掉了一格材料：格 %d item=%d qty=%d", slot, c.item, c.qty)
	}

	// 面板：mode=5、配方条数、赛季开放位图（config.season=1 → 只有 1 代亮）
	a.send(gen.MsgNpcTalk, &gen.NpcTalk{Eid: mixEid})
	drain(2*time.Second, func() bool { return len(j.menus) > 0 })
	if len(j.menus) == 0 {
		t.Fatal("合成师没回 npc_menu")
	}
	menu := j.menus[len(j.menus)-1]
	if menu.NpcEid != mixEid || menu.Mode != 5 || menu.Count < 3 {
		t.Fatalf("面板不对：npc=%d mode=%d count=%d", menu.NpcEid, menu.Mode, menu.Count)
	}
	if menu.WingMask&1 == 0 || menu.WingMask&0x06 != 0 {
		t.Fatalf("wing_mask=%03b，赛季 1 该只亮 1 代", menu.WingMask)
	}

	// 关键件点名的两条拒绝要先有宝石（材料按行序判，宝石在前）
	give := func(key string, item uint16, plus, qty int) {
		t.Helper()
		// 目标量=发之前的总量+qty：只等"至少 qty 个"会在已有存货时立刻返回（假通过）
		pre := j.countOf(item)
		gm(fmt.Sprintf("give %s %d %d", key, plus, qty))
		drain(2*time.Second, func() bool { return j.countOf(item) >= pre+uint8(qty) })
		if got := j.countOf(item); got < pre+uint8(qty) {
			t.Fatalf("give %s 没落到背包（%d→%d，期望 ≥%d）", key, pre, got, pre+uint8(qty))
		}
	}
	give("gem_harmony", 5004, 0, 1)
	give("falcon_feather", 5006, 0, 2)
	a.send(gen.MsgMixOp, &gen.MixOp{NpcEid: mixEid, Gen: 1, KeySlot: 60})
	lastErr(4, gen.ErrBagSlotEmpty, "空的")
	a.send(gen.MsgMixOp, &gen.MixOp{NpcEid: mixEid, Gen: 1, KeySlot: j.slotOf(5004)})
	lastErr(5, gen.ErrMixKeyBad, "不是")
	if j.countOf(5004) != 1 || j.countOf(5006) != 2 {
		t.Fatalf("关键格被拒仍动了宝石：和谐 %d 隼羽 %d", j.countOf(5004), j.countOf(5006))
	}

	// 真合成：+9 关键件 → rate 走表（55+3×9=82），连试到成（12 次全败 ≈1e-10）
	var sawOK bool
	var lastRate uint8
	seenMix := 0
	for i := 0; i < 12 && !sawOK; i++ {
		give("war_sword_t1", 1001, 9, 1)
		give("gem_harmony", 5004, 0, 1)
		give("falcon_feather", 5006, 0, 2)
		wSlot := j.slotOf(1001)
		// 宝石是堆叠件，give 会并格——按"前后数量差"判吞料，不按"格子里还有没有"
		hPre, fPre := j.countOf(5004), j.countOf(5006)
		a.send(gen.MsgMixOp, &gen.MixOp{NpcEid: mixEid, Gen: 1, KeySlot: wSlot})
		drain(3*time.Second, func() bool { return len(j.mixes) > seenMix })
		if len(j.mixes) <= seenMix {
			t.Fatal("mix_op 没回 mix_result")
		}
		seenMix++
		mr := j.mixes[len(j.mixes)-1]
		lastRate = mr.Rate
		if mr.Gen != 1 {
			t.Fatalf("回执代数 %d", mr.Gen)
		}
		if want := uint8(row.RateAt(9)); mr.Rate != want {
			t.Fatalf("rate=%d，期望表值 %d（+9 的上浮没走 RateAt）", mr.Rate, want)
		}
		if !strings.Contains(mr.Text, "成功率") {
			t.Fatalf("账单没报成功率：%q", mr.Text)
		}
		if mr.Event == 2 {
			if !strings.Contains(mr.Text, "合成失败") || !strings.Contains(mr.Text, "保全") {
				t.Fatalf("失败账单要写明保全：%q", mr.Text)
			}
			if c := j.cells[wSlot]; c.item != 1001 || c.plus != 9 {
				t.Fatalf("1 代失败该原样保留 +9 武器：格 %d =%+v", wSlot, c)
			}
			continue
		}
		sawOK = true
		if mr.ItemId != uint16(wing.ID) || !strings.Contains(mr.Text, "合成成功") {
			t.Fatalf("成功回执不对：item=%d text=%q", mr.ItemId, mr.Text)
		}
		if got := j.countOf(5004); hPre > 0 && got >= hPre {
			t.Fatalf("合成成功但谐音石没扣（%d→%d）", hPre, got)
		}
		if got := j.countOf(5006); fPre >= 2 && got > fPre-2 {
			t.Fatalf("合成成功但隼羽没扣够 2 根（%d→%d）", fPre, got)
		}
	}
	if !sawOK {
		t.Fatalf("12 次 82%% 合成全失败（rng 或 rate 有鬼，last rate=%d）", lastRate)
	}
	if q := j.countOf(uint16(wing.ID)); q != 1 {
		t.Fatalf("翅膀落格数量 =%d，期望 1（bag_delta 缺失或重复合成）", q)
	}
	// 翅膀不吃耐久：修理清单不收它（走锻造师，职能对得上才轮到耐久判定）
	a.send(gen.MsgRepairOp, &gen.RepairOp{NpcEid: smithEid, Scope: 1, Slot: j.slotOf(uint16(wing.ID))})
	lastErr(6, gen.ErrItemUnknown, "没有耐久")
	a.conn.Close()
	fmt.Println("P6 B6-5 wing mix roundtrip PASS")
}
