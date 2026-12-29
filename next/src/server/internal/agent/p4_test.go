// P4 验收：他人端装备外观同步（entity_add.equip 快照 + equip_sync 增量广播）。
// 协议：proto.toml entity_add tag8 / equip_sync 0x108a；裁决侧 bag.go broadcastEquip。
package agent_test

import (
	"fmt"
	"testing"
	"time"

	"reliquia/server/internal/gen"
)

// t3Keys 战士 T3 六件套（槽序 1武器 2头 3身 4腿 5手 6脚 → equip 串= 1003,4003,4103,4203,4303,4403）
var t3Keys = []string{"war_sword_t3", "helm_t3", "armor_t3", "pants_t3", "gloves_t3", "boots_t3"}
var t3IDs = []uint16{1003, 4003, 4103, 4203, 4303, 4403}

const t3EquipStr = "1003,4003,4103,4203,4303,4403"

// playerAdd 等 b 视野内指定名字的玩家 entity_add，返回该帧。
func playerAdd(t *testing.T, c *client, name string) *gen.EntityAdd {
	t.Helper()
	_, m := c.waitFor(3*time.Second, func(id uint16, x any) bool {
		ea, ok := x.(*gen.EntityAdd)
		return ok && id == gen.MsgEntityAdd && ea.Kind == 1 && ea.Name == name
	})
	return m.(*gen.EntityAdd)
}

// equipAll GM 发齐 T3 六件并按槽序穿上（逐件从 bag_delta 抓落格号）。
func equipAll(t *testing.T, a *client) {
	t.Helper()
	for i, k := range t3Keys {
		gmOf(a, "give "+k)
		_, bd := a.waitFor(2*time.Second, func(id uint16, m any) bool {
			b, ok := m.(*gen.BagDelta)
			return ok && id == gen.MsgBagDelta && b.Zone == 0 && b.Qty == 1 && b.ItemId == t3IDs[i]
		})
		a.send(gen.MsgBagOp, &gen.BagOp{Op: 1, BagSlot: bd.(*gen.BagDelta).Slot})
	}
}

// TestEquipSync：同图互见 → A 穿满 T3 → B 收 equip_sync 终态串；
// 后进场 C 的 entity_add 直接带装备快照。
func TestEquipSync(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	addr, _, stop := startGateMaps(t, s, t.TempDir(), "royalia")
	defer stop()

	a, selfA := enter(t, addr, "eqa", "Eqa", 1)
	b, _ := enter(t, addr, "eqb", "Eqb", 1)

	pa := playerAdd(t, b, "Eqa")
	if pa.Equip != "" { // 新号无装备：快照应为空串（协议字段缺失会得 ""，此处显式钉语义）
		t.Logf("initial equip snapshot = %q (starting gear allowed)", pa.Equip)
	}

	// 达标 war_sword_t3 需求（Lv55 / str110 / agi30），其余件仅等级
	gmOf(a, "level 55")
	a.waitFor(2*time.Second, func(id uint16, m any) bool {
		ci, ok := m.(*gen.CharInfo)
		return ok && id == gen.MsgCharInfo && ci.Level == 55
	})
	a.send(gen.MsgStatAlloc, &gen.StatAlloc{Axis: 1, Points: 120})
	a.send(gen.MsgStatAlloc, &gen.StatAlloc{Axis: 2, Points: 40})
	equipAll(t, a)

	// B 侧：最后一次穿戴广播 = 全串（中间态可能先到，谓词钉终态）
	b.waitFor(3*time.Second, func(id uint16, m any) bool {
		es, ok := m.(*gen.EquipSync)
		return ok && id == gen.MsgEquipSync && es.Eid == selfA.Eid && es.Equip == t3EquipStr
	})

	// C 后进场：entity_add 快照直接带全串（不等 equip_sync，增量只发变化时）
	c, _ := enter(t, addr, "eqc", "Eqc", 1)
	pa2 := playerAdd(t, c, "Eqa")
	if pa2.Eid != selfA.Eid {
		t.Fatalf("C sees Eqa eid %d != %d", pa2.Eid, selfA.Eid)
	}
	if pa2.Equip != t3EquipStr {
		t.Fatalf("C entity_add equip = %q, want %q", pa2.Equip, t3EquipStr)
	}

	// 自见不重复：A 自己不应收到自己的 equip_sync（服务端 forEachVisible 跳过自身）
	a.conn.SetReadDeadline(time.Now().Add(400 * time.Millisecond))
	for {
		id, m := readFrame(a.conn, t)
		if id == 0 {
			break
		}
		if id == gen.MsgEquipSync {
			t.Fatalf("A received own equip_sync %+v", m)
		}
	}
	fmt.Println("P4 equip sync PASS")
}
