// b6_dur_test.go — P6 B6-3 耐久/修理的网络侧锚点（磨损与扣款规则在 world/b6_dur_test.go 钉死）。
//
// 端到端只看三件事，它们走真连接才成立：
// ① 耐久变化是**随 bag_delta 增量**下来的（不是靠重推整包）——掌机端只有这一条窄通道；
// ② 归零的"掉面板 + 出声"真到了玩家眼前（notice + char_info 攻击回落），少发任一帧就是"属性被吞"；
// ③ 修理是花钱操作：锻造师受理、扣款、面板回来，重复点击收到的是 err36 而不是静默。
package agent_test

import (
	"strings"
	"testing"
	"time"

	"reliquia/server/internal/gen"
)

// TestB63WearRepairEndToEnd 穿武器 → GM dur 打坏 → 铁匠一键修理 → 再点报 err36。
func TestB63WearRepairEndToEnd(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	addr, _, stop := startGateMaps(t, s, t.TempDir(), "elfwood")
	defer stop()
	c, self := enter(t, addr, "dur_e2e", "DurE2E", 1)
	defer c.conn.Close()
	if self.Eid == 0 {
		t.Fatal("进场没拿到 entity_self")
	}
	// 进场那拍的 entity_add 先捞：NPC eid 只在推视野时给一次，后面任何一次收帧都补不回来。
	// AOI 分批推，NPC 未必和 self 同帧到，所以逐窗并进来等，凑齐就收手；
	// 先做别的收帧再回头找 NPC 一定捞空（第一版就栽在"先砍坏装备再找人"）。
	seen := collect(c, 900*time.Millisecond)
	have := map[uint16]uint32{} // 3102=锻造师（修理）3101=商店（职能反例）
	for i := 0; i < 8 && (have[3102] == 0 || have[3101] == 0); i++ {
		seen.merge(collect(c, 400*time.Millisecond))
		for _, md := range []uint16{3102, 3101} {
			if have[md] == 0 {
				have[md] = seen.npc(md)
			}
		}
	}
	swordID := uint16(0)
	for i := range s.Get().Items.Item {
		if it := &s.Get().Items.Item[i]; it.Key == "war_sword_t1" {
			swordID = uint16(it.ID)
			break
		}
	}
	if swordID == 0 {
		t.Fatal("items.toml 缺 war_sword_t1（本锚要用真行，不能凭空造 id）")
	}

	gmOf(c, "level 150")
	gmOf(c, "heal")
	gmOf(c, "give war_sword_t1")
	_, m := c.waitFor(3*time.Second, func(id uint16, x any) bool {
		bd, ok := x.(*gen.BagDelta)
		return ok && id == gen.MsgBagDelta && bd.Zone == 0 && bd.ItemId == swordID && bd.Qty == 1
	})
	if m == nil {
		t.Fatal("give 后没收到背包 bag_delta")
	}
	slot := m.(*gen.BagDelta).Slot
	c.send(gen.MsgBagOp, &gen.BagOp{Op: 1, BagSlot: slot}) // 穿上（服务端裁决需求）
	_, eq := c.waitFor(3*time.Second, func(id uint16, x any) bool {
		bd, ok := x.(*gen.BagDelta)
		return ok && id == gen.MsgBagDelta && bd.Zone == 1 && bd.ItemId == swordID
	})
	if eq == nil {
		t.Fatal("穿戴后没收到装备区 bag_delta")
	}
	// ① 完好入手的帧不该带损耗（0=完好 是这套语义的地基，也是旧档免迁移的前提）
	if d := eq.(*gen.BagDelta).Dur; d != 0 {
		t.Fatalf("新装备的 bag_delta.dur=%d，应为 0", d)
	}
	eqSlot := eq.(*gen.BagDelta).Slot // 武器槽由服务端按 items.slot 裁定，测试不硬编 1
	collect(c, 400*time.Millisecond)  // 清掉穿戴那一拍的 char_info，下面比的才是"磨损后"的帧

	// ② GM dur 999 → 全身打归零：装备格带损耗 + 出声 + 面板掉
	gmOf(c, "dur 999")
	box := collect(c, 1200*time.Millisecond)
	if box.lastBag(1, eqSlot) <= 0 {
		t.Fatalf("归零后装备格没收到带损耗的 bag_delta：%+v", box.bags)
	}
	if n := box.noticeWith("耐久耗尽"); n == nil {
		t.Fatalf("耐久归零没出声（静默掉面板=玩家读成服务器吞数值）：%+v", box.notes)
	} else if n.Style != 1 {
		t.Errorf("归零提示 style=%d，期望 1（toast）", n.Style)
	}
	if box.lastAtk() < 0 {
		t.Fatal("归零后没重发 char_info")
	}
	atkBroken := box.lastAtk()

	// ③ 一键修理全身（ew_enhance @126,128 vs 出生点 128,128 = 2 格，够不到"距离过远"那条拦）
	npcEid := have[3102]
	if npcEid == 0 {
		t.Fatal("视野里没有强化台/铁匠 NPC（model 3102）")
	}
	gmOf(c, "gold 200000")
	c.send(gen.MsgRepairOp, &gen.RepairOp{NpcEid: npcEid, Scope: 4})
	fb := collect(c, 1500*time.Millisecond)
	if len(fb.rep) == 0 {
		t.Fatalf("修理没回 repair_result：%+v / errs=%+v", fb.bags, fb.errs)
	}
	r := fb.rep[0]
	if r.Count == 0 || r.Gold == 0 || r.Restored == 0 {
		t.Fatalf("repair_result 空转：%+v（三格字段都该有数）", r)
	}
	if fb.lastBag(1, eqSlot) != 0 {
		t.Fatalf("修完装备格 dur=%d，期望 0（=完好）", fb.lastBag(1, eqSlot))
	}
	if fb.lastAtk() <= atkBroken {
		t.Fatalf("修完面板没回来：%d（坏时 %d）", fb.lastAtk(), atkBroken)
	}

	// ④ 已经完好再点：err36 要说人话，且不得再扣钱
	goldAfterRepair := fb.lastGold()
	c.send(gen.MsgRepairOp, &gen.RepairOp{NpcEid: npcEid, Scope: 4})
	again := collect(c, 1200*time.Millisecond)
	e := again.hasErr(gen.ErrNothingToRepair)
	if e == nil {
		t.Fatalf("完好件重复修理没回 err36：%+v", again.errs)
	}
	if !strings.Contains(e.Message, "没有需要修理") {
		t.Errorf("err36 文案不对：%q", e.Message)
	}
	if len(again.rep) != 0 {
		t.Errorf("被拒的修理仍发了回执：%+v", again.rep)
	}
	// 被拒那拍本来就没有钱帧（正常），所以借 heal 的 self_update 取"此刻真实金币"再比，
	// 否则"没收到钱帧"会被读成"没扣钱"——这两件事只有拿一帧现值才分得开。
	gmOf(c, "heal")
	probe := collect(c, 800*time.Millisecond)
	if g := probe.lastGold(); goldAfterRepair >= 0 && g >= 0 && g != goldAfterRepair {
		t.Fatalf("无可修件却动了钱：修理后 %d → 再点后 %d", goldAfterRepair, g)
	}

	// ⑤ 商店 NPC 不接修理活（花钱操作服务端复核职能，不信前端面板）
	shopEid := have[3101]
	if shopEid == 0 {
		t.Skip("elfwood 视野内没有商店 NPC（3101），本项跳过")
	}
	gmOf(c, "dur 999") // 重新打坏，确保不是"没损耗"先返回
	collect(c, 600*time.Millisecond)
	c.send(gen.MsgRepairOp, &gen.RepairOp{NpcEid: shopEid, Scope: 4})
	wrong := collect(c, 1200*time.Millisecond)
	if len(wrong.rep) != 0 {
		t.Fatalf("商店 NPC 接了修理：%+v", wrong.rep)
	}
	if e := wrong.hasErr(gen.ErrNothingToRepair); e != nil {
		t.Errorf("商店 NPC 修理被误判成\"无损耗\"：%+v", wrong.errs)
	}
	var refused bool
	for _, x := range wrong.errs {
		if strings.Contains(x.Message, "锻造师") || strings.Contains(x.Message, "无此 NPC") {
			refused = true
		}
	}
	if !refused {
		t.Errorf("商店 NPC 修理无职能拒绝：%+v", wrong.errs)
	}
}
