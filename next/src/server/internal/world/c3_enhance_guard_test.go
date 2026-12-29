package world

import "testing"

// TestC3EnhanceRequiresSmith C3：强化台是 NPC 交易，必须走 npcGuard 复核实体/距离/职能。
// 钉死"伪造 enhance_op(npc_eid=0/错职能/太远) 在任何扣费之前就被整单拒——金币分文不动、装备
// 强化等级不涨"：远程白强化的洞从此堵上，"锻造师才受理"不再只存在于修理链。只有站到锻造师
// 边上、把它真实体 eid 递上来才放行（放行后的扣费/概率/落盘由 b3_test、b6_mix_test 覆盖）。
func TestC3EnhanceRequiresSmith(t *testing.T) {
	field := pvpMap(t, "royalia")
	snap := field.spec.Get()
	// +1 档钉死：无材料、小额费用、必成——这样"拒"只可能来自 npcGuard，而不是材料/钱不够。
	row := snap.EnhanceRowFor(1)
	if row == nil {
		t.Fatal("[[enhance]] +1 档缺失")
	}
	row.Materials, row.Resolved = nil, nil
	row.Cost = 500
	row.Rate = 100

	swordID := itemIDByKey(t, snap, "war_sword_t1")
	e, es := pvpEnt(t, field, "EnhGuy", 20, 20, 20) // 玩家 (20,20)
	e.char.Gold = 1000
	give(e, 1, swordID, 0, 1) // 剑在背包格 1

	// ① npc_eid=0（伪造远程强化）→ "无此 NPC"，整单拒、分文不动
	es.reset()
	field.onEnhance(cmd{kind: cmdEnhance, eid: e.EID, target: 0, bagSlot: 1})
	if len(es.errsTexts(ErrItemUnknown)) == 0 {
		t.Fatal("npc_eid=0 的强化没被 npcGuard 拒（远程白强化洞）")
	}
	if e.char.Gold != 1000 || e.char.Bag[1].Plus != 0 {
		t.Fatalf("被拒的强化动了账：gold=%d plus=%d", e.char.Gold, e.char.Bag[1].Plus)
	}

	// ② 递错职能 NPC（ry_shop func=shop）→ "这位不接强化活"，同样整单拒
	shop := addNpc(t, field, "ry_shop", 20.6, 20)
	es.reset()
	field.onEnhance(cmd{kind: cmdEnhance, eid: e.EID, target: shop.EID, bagSlot: 1})
	if len(es.errsTexts(ErrItemUnknown)) == 0 {
		t.Fatal("错职能 NPC 的强化没被拒")
	}
	if e.char.Gold != 1000 || e.char.Bag[1].Plus != 0 {
		t.Fatalf("错职能被拒仍动了账：gold=%d plus=%d", e.char.Gold, e.char.Bag[1].Plus)
	}

	// ③ 锻造师太远（>3.5 格）→ "距离过远"，整单拒
	far := addNpc(t, field, "ry_enhance", 60, 60)
	es.reset()
	field.onEnhance(cmd{kind: cmdEnhance, eid: e.EID, target: far.EID, bagSlot: 1})
	if len(es.errsTexts(ErrItemUnknown)) == 0 {
		t.Fatal("太远的锻造师强化没被拒")
	}
	if e.char.Gold != 1000 || e.char.Bag[1].Plus != 0 {
		t.Fatalf("太远被拒仍动了账：gold=%d plus=%d", e.char.Gold, e.char.Bag[1].Plus)
	}

	// ④ 贴身锻造师（ry_enhance func=enhance，0.6 格）→ 放行：+1 必成、扣 500
	smith := addNpc(t, field, "ry_enhance", 20.6, 20)
	es.reset()
	field.onEnhance(cmd{kind: cmdEnhance, eid: e.EID, target: smith.EID, bagSlot: 1})
	if e.char.Bag[1].Plus != 1 {
		t.Fatalf("贴身锻造师没强化：plus=%d errs=%v", e.char.Bag[1].Plus, es.errsTexts(ErrItemUnknown))
	}
	if e.char.Gold != 500 {
		t.Fatalf("强化扣费不对：gold=%d（期望 1000-500）", e.char.Gold)
	}
}
