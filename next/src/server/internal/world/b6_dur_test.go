// b6_dur_test.go — P6 B6-3 耐久与修理验收（判据：打一段时间掉耐久 → 修理恢复）。
//
// 钉四件事，每件都对应一类会被玩家骂的事故：
//
//	① 磨损只发生在**有效命中**上（miss 也掉耐久 = 挂机打空也在费装备，玩家看不出但账不平）；
//	② 归零必须"出声 + 掉面板 + 落盘"（静默掉属性会被读成服务器吞数值）；
//	③ 修理是花钱操作：NPC 职能/距离在服务端复核，价格按表算，且不能"没损耗也扣钱"；
//	④ 掉落要带损耗（丢地上再捡 = 免费修装，耐久线直接被绕过）。
//
// 表数值一律就地改小（loadRepoSpec 每次新建 Store，快照归本测试独占），
// 免得为了掉 60 点耐久而砍上千刀——那会让这条锚慢且脆。
package world

import (
	"strconv"
	"strings"
	"testing"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/gen"
)

// durItemID 取该槽一件**有耐久**的装备 id（不能复用 equipIDBySlot：它按 Def>0 筛，武器没有防）。
func durItemID(t *testing.T, snap *dataspec.Snapshot, slot int) int {
	t.Helper()
	for i := range snap.Items.Item {
		if it := &snap.Items.Item[i]; it.Slot == slot && it.Dur > 0 {
			return it.ID
		}
	}
	t.Fatalf("items.toml 无槽位 %d 的带耐久装备", slot)
	return 0
}

// shrinkDur 把某件装备的基线耐久改到 n（+ 归零判定同比例缩短），返回该件快照行。
func shrinkDur(t *testing.T, snap *dataspec.Snapshot, id, n int) *dataspec.Item {
	t.Helper()
	it := snap.ItemByID(id)
	if it == nil {
		t.Fatalf("item %d 不存在", id)
	}
	it.Dur = n
	return it
}

// TestB63WearOnlyOnEffectiveHit 打空不掉、打中才掉，且武器（出手方）与防具（挨打方）各自独立。
func TestB63WearOnlyOnEffectiveHit(t *testing.T) {
	field := pvpMap(t, "grassland")
	snap := field.spec.Get()
	snap.Config.Dur.WeaponWan = 10000 // 命中必磨损：把概率从这条锚里摘掉
	snap.Config.Dur.ArmorWan = 10000
	shrinkDur(t, snap, durItemID(t, snap, SlotWeapon), 6) // 3 点就够归零，但先别让它坏（6 点余量）

	atk, as := pvpEnt(t, field, "Ann", 60, 10, 10)
	vic, vs := pvpEnt(t, field, "Bob", 60, 10.4, 10)
	wid := durItemID(t, snap, SlotWeapon)
	aid := durItemID(t, snap, SlotArmorLo)
	atk.char.Equip[SlotWeapon] = BagSlot{Item: wid, Qty: 1}
	vic.char.Equip[SlotArmorLo] = BagSlot{Item: aid, Qty: 1}
	atk.recalc(field)
	vic.recalc(field)

	hits, misses := 0, 0
	for i := 0; i < 200; i++ {
		vic.HP = vic.MaxHP * 20 // 不许打死：本锚只看磨损
		before := atk.char.Equip[SlotWeapon].Dur
		field.applyHit(atk, vic, 1.0, 0, int64(i))
		if atk.char.Equip[SlotWeapon].Dur > before {
			hits++
		}
		if atk.char.Equip[SlotWeapon].Dur >= 6 {
			break
		}
	}
	for _, de := range as.dmgs() {
		if de.Flags&DFMiss != 0 {
			misses++
		}
	}
	if hits == 0 || misses == 0 {
		t.Fatalf("样本不成立：命中 %d / 落空 %d（同段位 Lv60 互殴应两者都有）", hits, misses)
	}
	if atk.char.Equip[SlotWeapon].Dur != hits {
		t.Fatalf("武器损耗 %d ≠ 有效命中 %d（miss 也在掉耐久，或命中漏掉）", atk.char.Equip[SlotWeapon].Dur, hits)
	}
	if vic.char.Equip[SlotArmorLo].Dur != hits {
		t.Fatalf("防具损耗 %d ≠ 挨打命中 %d（挨打方才该费甲）", vic.char.Equip[SlotArmorLo].Dur, hits)
	}
	// 磨损要看得见：bag_delta 带 dur（客户端据此画"剩余/上限"，不重推全量）
	var lastLost uint64
	for _, bd := range as.bags() {
		if bd.Zone == 1 && bd.Slot == SlotWeapon {
			lastLost = uint64(bd.Dur)
		}
	}
	if lastLost != uint64(hits) {
		t.Fatalf("bag_delta 里武器损耗 =%d，期望 %d（耐久没上线=面板永远显示满）", lastLost, hits)
	}
	if len(vs.bags()) == 0 {
		t.Fatal("挨打方没收到防具 bag_delta（磨损只同步了出手方）")
	}
}

// TestB63ZeroDurabilityBreaksLoudly 归零那一挥：提示 + 面板掉 + 落盘；
// 之后继续打不该再滚损耗（否则 dur 涨过 255 溢出，且"已坏的件"每帧都在写档）。
//
// 走 wearWeaponHit（生产入口）而不是裸 wearEquip：后者只是数据写入，
// "归零要出声"发生在外层那一句 noteDurBroken，测错地方就等于没测。
func TestB63ZeroDurabilityBreaksLoudly(t *testing.T) {
	field := pvpMap(t, "grassland")
	snap := field.spec.Get()
	snap.Config.Dur.WeaponWan = 10000
	wid := durItemID(t, snap, SlotWeapon)
	it := shrinkDur(t, snap, wid, 2)

	atk, as := pvpEnt(t, field, "Ann", 60, 10, 10)
	atk.char.Equip[SlotWeapon] = BagSlot{Item: wid, Qty: 1}
	atk.recalc(field)
	withWpn := atk.char.atkMin

	// 第一挥：+1 损耗，还没坏，安静
	field.wearWeaponHit(atk)
	if atk.char.Equip[SlotWeapon].Dur != 1 {
		t.Fatalf("dur=%d，期望 1", atk.char.Equip[SlotWeapon].Dur)
	}
	if n, _ := as.got(gen.MsgNotice); len(n) != 0 {
		t.Fatalf("没归零就播报：%v", n)
	}
	// 第二挥：归零 → 出声 + 面板重算 + char_info 重发
	field.wearWeaponHit(atk)
	if atk.char.Equip[SlotWeapon].Dur != 2 {
		t.Fatalf("归零后 dur=%d，期望上限 2", atk.char.Equip[SlotWeapon].Dur)
	}
	notes, styles := as.got(gen.MsgNotice)
	if len(notes) != 1 || !strings.Contains(notes[0], "耐久耗尽") || !strings.Contains(notes[0], it.Name) {
		t.Fatalf("归零提示缺失/不含件名：%v", notes)
	}
	if len(styles) < 1 || styles[0] != uint64(NoticeToast) {
		t.Fatalf("归零 style=%v（toast 即可，别抢横幅）", styles)
	}
	if atk.char.atkMin >= withWpn {
		t.Fatalf("坏件仍在吃面板：atk_min %d（完好时 %d）", atk.char.atkMin, withWpn)
	}
	infos := as.charInfos()
	if len(infos) == 0 {
		t.Fatal("归零后没重发 char_info（客户端面板会停在旧数值）")
	}
	if int(infos[len(infos)-1].AtkMin) >= withWpn {
		t.Fatalf("char_info 里的攻击还是 %d（完好时 %d）：帧发了但值没掉", infos[len(infos)-1].AtkMin, withWpn)
	}
	// 归零后不再滚损耗、不再重复播报
	for i := 0; i < 5; i++ {
		field.wearWeaponHit(atk)
	}
	if atk.char.Equip[SlotWeapon].Dur != 2 {
		t.Fatalf("已归零仍在涨损耗：%d", atk.char.Equip[SlotWeapon].Dur)
	}
	if n, _ := as.got(gen.MsgNotice); len(n) != 1 {
		t.Fatalf("归零提示重复播报 %d 次：%v", len(n), n)
	}
}

// TestB63NoDurabilityMeansNoWear 材料/书（dur=0）不参与耐久：不 roll、不发帧、不进修理。
func TestB63NoDurabilityMeansNoWear(t *testing.T) {
	snap := loadRepoSpec(t).Get()
	for _, id := range []int{durItemID(t, snap, SlotWeapon)} {
		if mx := snap.DurMax(snap.ItemByID(id), 0); mx <= 0 {
			t.Fatalf("样例件 %d 竟然没耐久", id)
		}
	}
	field := pvpMap(t, "grassland")
	s := field.spec.Get()
	s.Config.Dur.WeaponWan = 10000
	e, es := pvpEnt(t, field, "Ann", 60, 10, 10)
	e.char.Equip[SlotWeapon] = BagSlot{Item: durItemID(t, s, SlotWeapon), Qty: 1}
	e.recalc(field)
	// 换一件"没配 dur 的旧件"（此处用槽位 7 翅膀预留位，恒不参与耐久）
	wing := 0
	for i := range s.Items.Item {
		if s.Items.Item[i].Slot == 7 {
			wing = s.Items.Item[i].ID
			break
		}
	}
	if wing == 0 {
		t.Skip("items.toml 暂无翅膀行（预留槽）")
	}
	e.char.Equip[SlotWeapon] = BagSlot{Item: wing, Qty: 1}
	if field.wearEquip(e, SlotWeapon, 1) {
		t.Fatal("无耐久件被磨损了")
	}
	if len(es.bags()) != 0 {
		t.Fatalf("无耐久件仍发 bag_delta：%+v", es.bags())
	}
}

// addNpc 在图里放一个已存在的功能 NPC（修理走 npcKey 查表，不能只给个 Kind）。
func addNpc(t *testing.T, m *Map, key string, x, y float64) *Entity {
	t.Helper()
	n := &Entity{EID: m.allocEID(KindNPC), Kind: KindNPC, Model: 1, X: x, Y: y, npcKey: key}
	if s := m.spec.Get().NpcByKey(key); s != nil {
		n.Name = s.Name
	}
	m.mu.Lock()
	m.entities[n.EID] = n
	m.order = append(m.order, n.EID)
	m.mu.Unlock()
	return n
}

// TestB63RepairFlow 铁匠修理：单格 / 全身、扣款按表、修后面板回来、无损耗要 err36。
func TestB63RepairFlow(t *testing.T) {
	field := pvpMap(t, "royalia")
	snap := field.spec.Get()
	wid := durItemID(t, snap, SlotWeapon)
	hid := durItemID(t, snap, SlotArmorLo)
	itW := shrinkDur(t, snap, wid, 10)
	itH := shrinkDur(t, snap, hid, 10)

	e, es := pvpEnt(t, field, "Ann", 60, 10, 10)
	e.char.Equip[SlotWeapon] = BagSlot{Item: wid, Qty: 1}
	e.char.Equip[SlotArmorLo] = BagSlot{Item: hid, Qty: 1}
	e.char.Gold = 500000
	e.recalc(field)
	withFull := e.char.atkMin

	// 打坏两件（同样走 wear*Hit：归零的"出声/掉面板"是外层那一步，裸 wearEquip 测不到）
	snap.Config.Dur.WeaponWan = 10000
	snap.Config.Dur.ArmorWan = 10000
	for i := 0; i < 10; i++ {
		field.wearWeaponHit(e)
		field.wearArmorHit(e)
	}
	if e.char.atkMin >= withFull {
		t.Fatalf("归零后面板没掉：%d vs %d", e.char.atkMin, withFull)
	}
	es.reset()

	npc := addNpc(t, field, "ry_enhance", 10.6, 10)
	wantCost := snap.RepairCost(itW, 0, 10) + snap.RepairCost(itH, 0, 10)
	if wantCost <= 0 {
		t.Fatal("表算出的修理价为 0（price/repair_full_pct 缺失？）")
	}
	gold0 := e.char.Gold
	field.onRepairOp(cmd{kind: cmdRepair, eid: e.EID, target: npc.EID, repScope: 4})

	if e.char.Gold != gold0-wantCost {
		t.Fatalf("扣款 %d，期望 %d（gold0=%d 余=%d）", gold0-e.char.Gold, wantCost, gold0, e.char.Gold)
	}
	if e.char.Equip[SlotWeapon].Dur != 0 || e.char.Equip[SlotArmorLo].Dur != 0 {
		t.Fatalf("修完仍有损耗：%+v", e.char.Equip)
	}
	if e.char.atkMin != withFull {
		t.Fatalf("修完面板没回来：%d，期望 %d", e.char.atkMin, withFull)
	}
	reps := es.reps()
	if len(reps) != 1 || reps[0].Count != 2 || int(reps[0].Gold) != int(wantCost) || reps[0].Restored != 20 {
		t.Fatalf("repair_result=%+v，期望 {2, %d, 20}", reps[0], wantCost)
	}
	if len(es.bags()) < 2 {
		t.Fatalf("修理后未逐格下发 bag_delta：%+v", es.bags())
	}
	// 花钱修完，面板帧必须真的带新数值回来（只 recalc 不重发 = 玩家以为没修好）
	if infos := es.charInfos(); len(infos) == 0 || int(infos[len(infos)-1].AtkMin) != withFull {
		t.Fatalf("修理后 char_info 未恢复攻击：%+v（期望 %d）", infos, withFull)
	}
	// 再点一次：两件都完好 → err36（面板过期的连点场景），且不扣钱
	before := e.char.Gold
	field.onRepairOp(cmd{kind: cmdRepair, eid: e.EID, target: npc.EID, repScope: 4})
	if e.char.Gold != before {
		t.Fatalf("无可修件仍扣钱：%d→%d", before, e.char.Gold)
	}
	if codes := es.errCodes(); len(codes) == 0 || codes[len(codes)-1] != ErrNothingToRepair {
		t.Fatalf("期望 err36，实际 %v", codes)
	}
	txt := es.errsTexts(ErrNothingToRepair)
	if len(txt) == 0 || !strings.Contains(txt[len(txt)-1], "没有需要修理") {
		t.Fatalf("err36 文案缺失：%v", txt)
	}
}

// TestB63RepairScopeAndGates 范围/闸门：金币不足、距离过远、非锻造师、背包件（zone 0）。
func TestB63RepairScopeAndGates(t *testing.T) {
	field := pvpMap(t, "royalia")
	snap := field.spec.Get()
	wid := durItemID(t, snap, SlotWeapon)
	itW := shrinkDur(t, snap, wid, 10)
	e, es := pvpEnt(t, field, "Ann", 60, 10, 10)
	e.char.Bag = map[int]BagSlot{}
	e.char.Equip[SlotWeapon] = BagSlot{Item: wid, Qty: 1}
	e.char.Bag[3] = BagSlot{Item: wid, Qty: 1, Dur: 4} // 背包里也有一件磨损的
	e.recalc(field)
	field.wearEquip(e, SlotWeapon, 10)
	near := addNpc(t, field, "ry_enhance", 10.5, 10)
	costW := snap.RepairCost(itW, 0, 10)
	costB := snap.RepairCost(itW, 0, 4)

	// ① 金币不足：一条错误把总价说出来，且不产生任何写入
	e.char.Gold = costW + costB - 1
	field.onRepairOp(cmd{kind: cmdRepair, eid: e.EID, target: near.EID, repScope: 4})
	if codes := es.errCodes(); len(codes) == 0 || codes[len(codes)-1] != ErrNotEnoughGold {
		t.Fatalf("金币不足应回 err15，实际 %v", codes)
	}
	if e.char.Equip[SlotWeapon].Dur != 10 || e.char.Bag[3].Dur != 4 {
		t.Fatal("钱不够却把耐久修了（先扣钱后写入的顺序不能反，但也不能只写不扣）")
	}
	if r := es.errsTexts(ErrNotEnoughGold); len(r) == 0 || !strings.Contains(r[len(r)-1], strconv.FormatInt(costW+costB, 10)) {
		t.Fatalf("err15 未报总价：%v", r)
	}

	// ② 距离：修理花钱，服务端不信前端面板（同 npc_talk 的 3.5 格）
	e.char.Gold = 500000
	far := addNpc(t, field, "ry_enhance", 30, 30)
	field.onRepairOp(cmd{kind: cmdRepair, eid: e.EID, target: far.EID, repScope: 4})
	if r := es.errsTexts(ErrItemUnknown); len(r) == 0 || !strings.Contains(strings.Join(r, "｜"), "距离过远") {
		t.Fatalf("远处 NPC 修理未被拦：%v", r)
	}
	// ③ 职能：商店 NPC 不接修理活
	shop := addNpc(t, field, "ry_shop", 10.4, 10)
	field.onRepairOp(cmd{kind: cmdRepair, eid: e.EID, target: shop.EID, repScope: 4})
	if r := es.errsTexts(ErrItemUnknown); len(r) == 0 || !strings.Contains(strings.Join(r, "｜"), "锻造师") {
		t.Fatalf("商店 NPC 接了修理：%v", r)
	}
	if e.char.Equip[SlotWeapon].Dur != 10 {
		t.Fatal("被拒的修理仍改了耐久")
	}

	// ④ scope=1 指定格（背包）：只修背包那件，已穿件不动
	n := len(es.reps())
	field.onRepairOp(cmd{kind: cmdRepair, eid: e.EID, target: near.EID, repScope: 1, repZone: 0, repSlot: 3})
	if e.char.Bag[3].Dur != 0 {
		t.Fatalf("背包件没修：%+v", e.char.Bag[3])
	}
	if e.char.Equip[SlotWeapon].Dur != 10 {
		t.Fatal("指定格修理把已穿件也修了（scope=1 只该动那一格）")
	}
	if reps := es.reps(); len(reps) != n+1 || reps[len(reps)-1].Count != 1 || int(reps[len(reps)-1].Gold) != int(costB) {
		t.Fatalf("背包单件回执不对：%+v（期望 1 件 %d 金）", es.reps(), costB)
	}

	// ⑤ scope=1 但空格 / 无耐久件：分别回 err14 / err11，而不是 err36
	field.onRepairOp(cmd{kind: cmdRepair, eid: e.EID, target: near.EID, repScope: 1, repZone: 0, repSlot: 7})
	if codes := es.errCodes(); codes[len(codes)-1] != ErrBagSlotEmpty {
		t.Fatalf("空格应回 err14，实际 %d", codes[len(codes)-1])
	}
	// 修到完好再点：err36
	field.onRepairOp(cmd{kind: cmdRepair, eid: e.EID, target: near.EID, repScope: 1, repZone: 0, repSlot: 3})
	if codes := es.errCodes(); codes[len(codes)-1] != ErrNothingToRepair {
		t.Fatalf("完好件修理应回 err36，实际 %d", codes[len(codes)-1])
	}
}

// TestB63DropKeepsWear 掉落带损耗：丢地上再捡回来必须还是那副损耗，否则"丢→捡=免费修装"。
func TestB63DropKeepsWear(t *testing.T) {
	field := pvpMap(t, "grassland")
	snap := field.spec.Get()
	wid := durItemID(t, snap, SlotWeapon)
	shrinkDur(t, snap, wid, 20)
	e, _ := pvpEnt(t, field, "Ann", 60, 10, 10)
	e.char.Bag = map[int]BagSlot{}
	e.char.Bag[1] = BagSlot{Item: wid, Qty: 1, Dur: 7}
	field.dropBagItem(e, 1)
	if _, ok := e.char.Bag[1]; ok {
		t.Fatal("丢弃后格子还在")
	}
	var drop *Entity
	field.mu.RLock()
	for _, o := range field.entities {
		if o.Kind == KindDrop && o.drop != nil {
			drop = o
		}
	}
	field.mu.RUnlock()
	if drop == nil {
		t.Fatal("没有生成掉落实体")
	}
	if drop.drop.dur != 7 {
		t.Fatalf("掉落携带损耗 =%d，期望 7（丢地上再捡等于免费修装）", drop.drop.dur)
	}
	e.char.Bag = map[int]BagSlot{}
	field.tryPickup(e, drop.EID)
	got, ok := e.char.Bag[1]
	if !ok {
		// 掉落在 0 格附近，拾取半径不够时用第二件兜底：直接改坐标再试
		e.X, e.Y = drop.X, drop.Y
		field.tryPickup(e, drop.EID)
		got, ok = e.char.Bag[1]
		if !ok {
			t.Fatal("拾取失败")
		}
	}
	if got.Dur != 7 {
		t.Fatalf("捡回后 dur=%d，期望 7", got.Dur)
	}
}

// TestB63GMdurBreakAndRestore GM「dur n」造现场 /「dur」免费复原（测试与客服都要用）。
func TestB63GMdurBreakAndRestore(t *testing.T) {
	field := pvpMap(t, "grassland")
	snap := field.spec.Get()
	wid := durItemID(t, snap, SlotWeapon)
	hid := durItemID(t, snap, SlotArmorLo)
	shrinkDur(t, snap, wid, 10)
	shrinkDur(t, snap, hid, 10)
	e, es := pvpEnt(t, field, "Ann", 60, 10, 10)
	e.char.Equip[SlotWeapon] = BagSlot{Item: wid, Qty: 1}
	e.char.Equip[SlotArmorLo] = BagSlot{Item: hid, Qty: 1}
	e.recalc(field)

	field.onGmCmd(cmd{kind: cmdGm, eid: e.EID, gm: "dur 999"})
	if e.char.Equip[SlotWeapon].Dur != 10 || e.char.Equip[SlotArmorLo].Dur != 10 {
		t.Fatalf("GM dur 999 未打归零：%+v", e.char.Equip)
	}
	notes, _ := es.got(gen.MsgNotice)
	if len(notes) != 2 {
		t.Fatalf("期望两件各一条归零提示，实际 %v", notes)
	}
	field.onGmCmd(cmd{kind: cmdGm, eid: e.EID, gm: "dur"})
	if e.char.Equip[SlotWeapon].Dur != 0 || e.char.Equip[SlotArmorLo].Dur != 0 {
		t.Fatalf("GM dur（省略=复原）没清零损耗：%+v", e.char.Equip)
	}
	sys, _ := es.got(gen.MsgChatPack)
	if len(sys) == 0 || !strings.Contains(sys[len(sys)-1], "耐久已复原") {
		t.Fatalf("复原无回执：%v", sys)
	}
	// 越界参数不改状态（gmBad 口径）
	field.onGmCmd(cmd{kind: cmdGm, eid: e.EID, gm: "dur 99999"})
	if e.char.Equip[SlotWeapon].Dur != 0 {
		t.Fatal("越界 dur 参数改了状态")
	}
}
