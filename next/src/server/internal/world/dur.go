// dur.go — P6 B6-3 耐久：磨损触发、归零失效、铁匠修理。
//
// 数值权威：config.toml [durability] + items.toml dur（实现 dataspec.Durability）。
// 本文件只做三件事：**什么时候掉一点**、**掉光了会怎样**、**花钱补回来**。
//
// 纪律：
//   - 磨损只在**有效命中**上发生（miss 不掉），且技能 AoE 每命中一名目标各 roll 一次——
//     范围技更费武器是 0.97k 的直觉，这里靠"逐次 roll"自然实现，不写特例。
//   - 归零必须出声（沿用 B6-2 "被挡必须出声"的教训）：静默掉面板 = 玩家读成"服务器吞属性"。
//   - 耐久写档走 Dirty 批处理（每 tick 都可能变，critical 落盘会把盘打穿）；
//     只有**归零瞬间**与**修理**这两类稀少且要赔的事件才 persistCritical。
package world

import (
	"math"
	"strconv"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/gen"
)

// gmDurCap GM `dur <n>` 单次损耗上限（够把任何一件直接打到归零，但拦住误输入）。
const gmDurCap = 999

// 装备槽枚举（与 items.toml 的 slot、proto bag_delta 注释同源，别在别处再写一遍裸数字）。
const (
	SlotWeapon  = 1 // 武器：唯一"打人自己也磨损"的槽
	SlotArmorLo = 2 // 头
	SlotArmorHi = 6 // 脚（7=翅膀预留，无 dur 自然不参与耐久）
)

// durState 一格的耐久状态。it=nil / 上限 0 = 该件不参与耐久（材料、书、旧数据）。
func durState(snap *dataspec.Snapshot, it *dataspec.Item, bs BagSlot) (mx, lost int, broken bool) {
	mx = snap.DurMax(it, bs.Plus)
	if mx <= 0 {
		return 0, 0, false
	}
	lost = bs.Dur
	if lost > mx {
		lost = mx // 表被调低后旧档可能"超损"：按归零处理，别让负剩余到处传染
	}
	return mx, lost, lost >= mx
}

// wearEquip 给某个**已穿**槽位加 n 点损耗（调用方已 roll 过概率）。
// 返回 true = 这一件刚刚从"还能用"变成"归零"（调用方据此出声）。
func (m *Map) wearEquip(e *Entity, slot int, n int) bool {
	ch := e.char
	if ch == nil {
		return false
	}
	bs, ok := ch.Equip[slot]
	if !ok || bs.Qty <= 0 {
		return false
	}
	snap := m.spec.Get()
	mx, lost, broken := durState(snap, snap.ItemByID(bs.Item), bs)
	if mx <= 0 || broken {
		return false // 不参与耐久 / 已归零不再耗（省下后面所有 roll 的字符串与写包）
	}
	bs.Dur = lost + n
	if bs.Dur > mx {
		bs.Dur = mx
	}
	ch.Equip[slot] = bs
	ch.Dirty = true
	m.bagSend(e, 1, slot, bs)
	return bs.Dur >= mx
}

// wearWeaponHit 玩家一次有效命中后的武器磨损。
func (m *Map) wearWeaponHit(e *Entity) {
	if e.char == nil || e.sink == nil {
		return
	}
	wan := m.spec.Get().Config.Dur.WeaponWan
	if wan <= 0 || m.rng.Intn(10000) >= wan {
		return
	}
	if m.wearEquip(e, SlotWeapon, 1) {
		m.noteDurBroken(e, SlotWeapon)
	}
}

// wearArmorHit 玩家被一次有效命中后的防具磨损：随机挑一件**还没耗尽**的已穿防具。
// 先收候选再取，而不是"随机槽位+判空"——五件里坏三件时后者大半 roll 空转（等于隐性降概率）。
func (m *Map) wearArmorHit(e *Entity) {
	if e.char == nil || e.sink == nil {
		return
	}
	snap := m.spec.Get()
	wan := snap.Config.Dur.ArmorWan
	if wan <= 0 || m.rng.Intn(10000) >= wan {
		return
	}
	ch := e.char
	var cands []int
	for s := SlotArmorLo; s <= SlotArmorHi; s++ { // 防具五件；武器不吃"挨打"，翅膀预留无 dur
		bs, ok := ch.Equip[s]
		if !ok || bs.Qty <= 0 {
			continue
		}
		if mx, _, broken := durState(snap, snap.ItemByID(bs.Item), bs); mx > 0 && !broken {
			cands = append(cands, s)
		}
	}
	if len(cands) == 0 {
		return
	}
	slot := cands[m.rng.Intn(len(cands))]
	if m.wearEquip(e, slot, 1) {
		m.noteDurBroken(e, slot)
	}
}

// noteDurBroken 归零瞬间：重算面板（该件退出加成）+ 出声 + 即时落盘 + 流水。
func (m *Map) noteDurBroken(e *Entity, slot int) {
	ch := e.char
	snap := m.spec.Get()
	it := snap.ItemByID(ch.Equip[slot].Item)
	name := "装备"
	key := ""
	if it != nil {
		if it.Name != "" {
			name = it.Name
		}
		key = it.Key
	}
	e.sink.Send(gen.MsgNotice, enc(&gen.Notice{
		Style: NoticeToast, Secs: 8,
		Text: SanitizeNotice(name + " 耐久耗尽，属性已失效——找铁匠修理"),
	}))
	e.recalc(m)
	if e.HP > e.MaxHP {
		e.HP = e.MaxHP // 脱甲式掉上限：钳血，别留"血条比上限长"
	}
	e.sink.Send(gen.MsgCharInfo, enc(e.charInfoMsg()))
	if m.au != nil {
		m.au.Ev("dur_zero", ch.Name, map[string]any{"item": key, "slot": slot, "map": m.Key, "plus": ch.Equip[slot].Plus})
	}
	m.persistCritical(e, "dur_zero")
}

// repairTarget 一件待修物品（cost 已按表算好，恢复量=它当前的损耗）。
type repairTarget struct {
	zone uint8
	pos  int
	cost int64
	lost int
}

// onRepairOp repair_op：铁匠修理（NPC 必须 func="enhance" 的锻造师，半径复核同 npc_talk）。
// 花钱操作不能只信前端面板（它可能停在强化前的旧格），所以 NPC 职能与距离在服务端再判一次。
func (m *Map) onRepairOp(c cmd) {
	e := m.findPlayer(c)
	if e == nil {
		return
	}
	// P6 B6-5：这段实体/距离/职能复核抽进了 npcGuard（合成师走同一条）。
	npc, _, ok := m.npcGuard(e, c.target, "enhance", "这位不接修理活（要找锻造师）")
	if !ok {
		return
	}
	snap := m.spec.Get()
	ch := e.char
	var tg []repairTarget
	switch c.repScope {
	case 1: // 指定格
		tg = m.repairScan(e, c.repZone, int(c.repSlot))
		if len(tg) == 0 {
			m.repairEmptyCell(e, c.repZone, int(c.repSlot))
			return
		}
	case 2:
		for s := 1; s <= EquipSlots; s++ {
			tg = append(tg, m.repairScan(e, 1, s)...)
		}
	case 3:
		for s := 1; s <= BagCap; s++ {
			tg = append(tg, m.repairScan(e, 0, s)...)
		}
	case 4:
		for s := 1; s <= EquipSlots; s++ {
			tg = append(tg, m.repairScan(e, 1, s)...)
		}
		for s := 1; s <= BagCap; s++ {
			tg = append(tg, m.repairScan(e, 0, s)...)
		}
	default:
		bagErr(e, ErrItemUnknown, "未知修理范围")
		return
	}
	var total int64
	restored := 0
	for _, t := range tg {
		total += t.cost
		restored += t.lost
	}
	if len(tg) == 0 {
		bagErr(e, ErrNothingToRepair, "没有需要修理的装备")
		return
	}
	if ch.Gold < total {
		bagErr(e, ErrNotEnoughGold, "金币不足，共需 "+strconv.FormatInt(total, 10))
		return
	}
	wasBroken := false
	for _, t := range tg {
		if t.zone == 1 {
			bs, ok := ch.Equip[t.pos]
			if !ok {
				continue
			}
			if bs.Dur >= snap.DurMax(snap.ItemByID(bs.Item), bs.Plus) {
				wasBroken = true
			}
			bs.Dur = 0
			ch.Equip[t.pos] = bs
			m.bagSend(e, 1, t.pos, bs)
		} else {
			bs, ok := ch.Bag[t.pos]
			if !ok {
				continue
			}
			bs.Dur = 0
			ch.Bag[t.pos] = bs
			m.bagSend(e, 0, t.pos, bs)
		}
	}
	ch.Dirty = true
	m.addGold(e, -total, "repair", itoa(len(tg))+"件/"+itoa(restored)+"点")
	if wasBroken { // 有归零件被救回 → 面板重新吃这套装备
		e.recalc(m)
		if e.HP > e.MaxHP {
			e.HP = e.MaxHP
		}
		if e.MP > e.MaxMP {
			e.MP = e.MaxMP
		}
		// 必须重发 char_info：self_update 只有血蓝/经验/金币，攻防面板留在"坏件那套数值"上，
		// 玩家付了钱却看到面板不动——归零时发了、修理时漏发是最容易被当成"没修好"的错觉。
		e.sink.Send(gen.MsgCharInfo, enc(e.charInfoMsg()))
	}
	e.sink.Send(gen.MsgRepairResult, enc(&gen.RepairResult{
		Count: uint8(len(tg)), Gold: uint32(min(total, int64(math.MaxUint32))), Restored: uint16(min(restored, 65535)),
	}))
	e.sink.Send(gen.MsgSelfUpdate, enc(e.selfUpdate(0)))
	if m.au != nil {
		m.au.Ev("repair", ch.Name, map[string]any{
			"scope": int(c.repScope), "count": len(tg), "gold": total,
			"restored": restored, "map": m.Key, "npc": npc.Name,
		})
	}
	m.persistCritical(e, "repair")
}

// repairEmptyCell scope=1 但那一格没什么可修：区分"空格 / 不是装备 / 本就完好"三种回执文案。
func (m *Map) repairEmptyCell(e *Entity, zone uint8, pos int) {
	ch := e.char
	var bs BagSlot
	var ok bool
	if zone == 1 {
		bs, ok = ch.Equip[pos]
	} else {
		bs, ok = ch.Bag[pos]
	}
	if !ok || bs.Qty <= 0 {
		bagErr(e, ErrBagSlotEmpty, "这一格是空的")
		return
	}
	snap := m.spec.Get()
	if mx := snap.DurMax(snap.ItemByID(bs.Item), bs.Plus); mx <= 0 {
		bagErr(e, ErrItemUnknown, "这东西没有耐久")
		return
	}
	bagErr(e, ErrNothingToRepair, "这件完好，不用修")
}

// repairScan 单格修理需求（无损耗 / 不参与耐久 → 空）。scope 的遍历由调用方做。
func (m *Map) repairScan(e *Entity, zone uint8, pos int) []repairTarget {
	ch := e.char
	var bs BagSlot
	var ok bool
	if zone == 1 {
		bs, ok = ch.Equip[pos]
	} else {
		bs, ok = ch.Bag[pos]
	}
	if !ok || bs.Qty <= 0 {
		return nil
	}
	snap := m.spec.Get()
	mx, lost, _ := durState(snap, snap.ItemByID(bs.Item), bs)
	if mx <= 0 || lost <= 0 {
		return nil
	}
	cost := snap.RepairCost(snap.ItemByID(bs.Item), bs.Plus, lost)
	if cost <= 0 {
		return nil
	}
	return []repairTarget{{zone: zone, pos: pos, cost: cost, lost: lost}}
}

// gmDur GM `dur [n]`：调试/客服用。n>0 = 全身已穿装备各加 n 点损耗（可直接打归零造现场）；
// n=0 或省略 = 免费修满（测试里当"重置"用，避免为了造损耗先砍一万刀）。
func (m *Map) gmDur(e *Entity, n int) {
	ch := e.char
	if n <= 0 {
		for s := 1; s <= EquipSlots; s++ {
			bs, ok := ch.Equip[s]
			if !ok || bs.Dur == 0 {
				continue
			}
			bs.Dur = 0
			ch.Equip[s] = bs
			m.bagSend(e, 1, s, bs)
		}
		for i := 1; i <= BagCap; i++ {
			bs, ok := ch.Bag[i]
			if !ok || bs.Qty <= 0 || bs.Dur == 0 {
				continue
			}
			bs.Dur = 0
			ch.Bag[i] = bs
			m.bagSend(e, 0, i, bs)
		}
		ch.Dirty = true
		e.recalc(m)
		e.sink.Send(gen.MsgCharInfo, enc(e.charInfoMsg()))
		e.sink.Send(gen.MsgChatPack, enc(&gen.ChatPack{Channel: 1, SrcEid: e.EID, SrcName: "SYS", Text: "全部装备耐久已复原（GM）"}))
		return
	}
	worn := 0
	for s := 1; s <= EquipSlots; s++ {
		if m.wearEquip(e, s, n) {
			m.noteDurBroken(e, s)
			worn++
		} else if bs, ok := ch.Equip[s]; ok && bs.Qty > 0 {
			worn++
		}
	}
	e.sink.Send(gen.MsgChatPack, enc(&gen.ChatPack{Channel: 1, SrcEid: e.EID, SrcName: "SYS",
		Text: "已穿 " + itoa(worn) + " 件各 +" + itoa(n) + " 点耐久损耗"}))
}
