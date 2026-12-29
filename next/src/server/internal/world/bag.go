// bag.go — P0 物品地基：背包/装备操作（服务端详细设计 §2 经济段 0x2xxx）。
// 纪律：一切裁决在服务端（需求/槽位/堆叠）；bag_delta 单格增量，进场全量；
// 装备即时改面板 = recalc + char_info 重发（他端外观变化属 P4 纸娃娃，暂不同步 model）。
package world

import (
	"strconv"
	"strings"

	"reliquia/server/internal/gen"
)

// bag 错误码（0x2xxx 物品段，续用 5/6 之后的空位）
const (
	ErrItemUnknown  uint16 = 11
	ErrItemReq      uint16 = 12 // 职业/等级/属性需求不满足
	ErrBagFull      uint16 = 13
	ErrBagSlotEmpty uint16 = 14
	ErrJobGate      uint16 = 22 // P2：转职条件不足（等级/试炼进度/技能阶段）
	ErrJumpDenied   uint16 = 23 // P2：不可传送（口缺失/距离/等级/目标图未开）
	ErrBusy         uint16 = 31 // P6 B2：人数/队列超限（与 gen.ErrBusy 同值，errors_test 对账）
	// P6 B6-3：修理时那一格/那一批其实完好（面板过期或连点）。编号权威在 gen/errors.go。
	ErrNothingToRepair uint16 = 36
)

func bagDelta(zone, slot, plus, qty uint8, id16 uint16, dur uint8) *gen.BagDelta {
	return &gen.BagDelta{Zone: zone, Slot: slot, ItemId: id16, Plus: plus, Qty: qty, Dur: dur}
}

func (m *Map) bagSend(e *Entity, zone uint8, slot int, bs BagSlot) {
	if slot < 1 || slot > 255 {
		return
	}
	// P6 B6-3：dur = 已损耗点数（钳到 u8；表侧载入期已保证上限 ≤255，这里只兜坏档）。
	lost := bs.Dur
	if lost > 255 {
		lost = 255
	}
	e.sink.Send(gen.MsgBagDelta, enc(bagDelta(zone, uint8(slot), uint8(bs.Plus), uint8(bs.Qty), uint16(bs.Item), uint8(lost))))
}

// SendBagAll 背包全量重推（actor 内自发自收，下一 tick 送达）。
// P6 B2：走 post——actor 自身也在读这条队列，裸发送在队列满时等于让图自己锁死。
func (m *Map) SendBagAll(e *Entity) {
	m.post(cmd{kind: cmdBagOp, eid: e.EID, bagOp: 9})
}

func (m *Map) sendBagDump(e *Entity) {
	ch := e.char
	for slot := 1; slot <= EquipSlots; slot++ {
		if bs, ok := ch.Equip[slot]; ok && bs.Qty > 0 {
			m.bagSend(e, 1, slot, bs)
		}
	}
	for i := 1; i <= BagCap; i++ {
		if bs, ok := ch.Bag[i]; ok && bs.Qty > 0 {
			m.bagSend(e, 0, i, bs)
		}
	}
}

// firstFreeBag 最低空格（MU 习惯从 1 号位起）。
func firstFreeBag(ch *CharData) int {
	for i := 1; i <= BagCap; i++ {
		if ch.Bag[i].Qty == 0 {
			return i
		}
	}
	return 0
}

// bagErr 统一错误回包。
func bagErr(e *Entity, code uint16, msg string) {
	e.sink.Send(gen.MsgError, enc(&gen.Error{Code: code, Message: msg}))
}

// onBagOp 背包命令裁决（actor goroutine 内执行，无锁）。
func (m *Map) onBagOp(c cmd) {
	m.mu.RLock()
	e := m.entities[c.eid]
	m.mu.RUnlock()
	if e == nil || e.char == nil || e.sink == nil {
		return
	}
	switch c.bagOp {
	case 9: // 全量下发（进场）
		m.sendBagDump(e)
	case 1:
		m.equipItem(e, c.bagSlot)
	case 2:
		m.unequipSlot(e, c.equipSl)
	case 3:
		m.dropBagItem(e, c.bagSlot)
	case 4:
		m.useItem(e, c.bagSlot)
	}
}

// equipItem 背包格 → 装备槽（原装备换回同一格，MU 式一键替换）。
func (m *Map) equipItem(e *Entity, pos uint8) {
	ch := e.char
	if pos < 1 || int(pos) > BagCap {
		bagErr(e, ErrBagSlotEmpty, "bad bag slot")
		return
	}
	bs, ok := ch.Bag[int(pos)]
	if !ok || bs.Qty <= 0 {
		bagErr(e, ErrBagSlotEmpty, "empty slot")
		return
	}
	it := m.spec.Get().ItemByID(bs.Item)
	if it == nil {
		bagErr(e, ErrItemUnknown, "unknown item")
		return
	}
	// 需求校验（对当前有效属性，含其他装备 bonus）
	if it.Cls != 0 && it.Cls != ch.ClassID {
		bagErr(e, ErrItemReq, "职业不符")
		return
	}
	if ch.Level < it.Level {
		bagErr(e, ErrItemReq, "等级不足")
		return
	}
	if ch.effStr < it.ReqStr || ch.effAgi < it.ReqAgi || ch.effVit < it.ReqVit || ch.effSpi < it.ReqSpi {
		bagErr(e, ErrItemReq, "属性需求不足")
		return
	}
	if ch.Equip == nil {
		ch.Equip = map[int]BagSlot{}
	}
	old := ch.Equip[it.Slot]
	ch.Equip[it.Slot] = bs
	if old.Qty > 0 {
		ch.Bag[int(pos)] = old
	} else {
		delete(ch.Bag, int(pos))
	}
	m.bagSend(e, 0, int(pos), ch.Bag[int(pos)])
	m.bagSend(e, 1, it.Slot, bs)
	ch.Dirty = true
	e.recalc(m)
	if e.HP > e.MaxHP {
		e.HP = e.MaxHP // 脱装备掉上限时钳制
	}
	if e.MP > e.MaxMP {
		e.MP = e.MaxMP
	}
	e.sink.Send(gen.MsgCharInfo, enc(e.charInfoMsg()))
	m.broadcastEquip(e) // P4：他端纸娃娃
}

// equipStr P4 外观串：槽 1..6 的 items.id 逗号分隔（空槽=空串，尾空省略）。
func equipStr(ch *CharData) string {
	if ch == nil {
		return ""
	}
	ids := make([]string, EquipSlots)
	for s := 1; s <= EquipSlots; s++ {
		if bs := ch.Equip[s]; bs.Qty > 0 {
			ids[s-1] = strconv.Itoa(int(bs.Item))
		}
	}
	for len(ids) > 0 && ids[len(ids)-1] == "" {
		ids = ids[:len(ids)-1]
	}
	return strings.Join(ids, ",")
}

// broadcastEquip P4：装备变化向视野内他端广播 equip_sync（自身跳过，char_info/bag 已覆盖）。
func (m *Map) broadcastEquip(e *Entity) {
	if e.Kind != KindPlayer || e.char == nil {
		return
	}
	msg := &gen.EquipSync{Eid: e.EID, Equip: equipStr(e.char)}
	m.forEachVisible(e, func(o *Entity) {
		if o.sink == nil || o.EID == e.EID {
			return
		}
		o.sink.Send(gen.MsgEquipSync, enc(msg))
	})
}

// unequipSlot 装备槽 → 最低空格（无空位拒绝，MU 同款）。
func (m *Map) unequipSlot(e *Entity, slot uint8) {
	ch := e.char
	if slot < 1 || int(slot) > EquipSlots {
		bagErr(e, ErrItemUnknown, "bad equip slot")
		return
	}
	bs, ok := ch.Equip[int(slot)]
	if !ok || bs.Qty <= 0 {
		return // 空槽静默（客户端防误点）
	}
	pos := firstFreeBag(ch)
	if pos == 0 {
		bagErr(e, ErrBagFull, "背包已满")
		return
	}
	if ch.Bag == nil {
		ch.Bag = map[int]BagSlot{}
	}
	ch.Bag[pos] = bs
	delete(ch.Equip, int(slot))
	m.bagSend(e, 1, int(slot), BagSlot{})
	m.bagSend(e, 0, pos, bs)
	ch.Dirty = true
	e.recalc(m)
	if e.HP > e.MaxHP {
		e.HP = e.MaxHP
	}
	if e.MP > e.MaxMP {
		e.MP = e.MaxMP
	}
	e.sink.Send(gen.MsgCharInfo, enc(e.charInfoMsg()))
	m.broadcastEquip(e) // P4：他端纸娃娃
}

// dropBagItem 丢弃：落地为公共掉落实体（P1 起，他人可拾，无首拾保护）。
func (m *Map) dropBagItem(e *Entity, pos uint8) {
	ch := e.char
	if pos < 1 || int(pos) > BagCap || ch.Bag[int(pos)].Qty <= 0 {
		return
	}
	bs := ch.Bag[int(pos)]
	delete(ch.Bag, int(pos))
	m.bagSend(e, 0, int(pos), BagSlot{})
	ch.Dirty = true
	m.spawnDrop(e.X, e.Y, bs.Item, bs.Plus, bs.Dur, bs.Qty, nil)
}

// useItem bag_op op=4：消耗品使用。分支顺序 = 回城卷轴（P2）→ 治疗/增益（B6-4）→ 技能书（P1）。
// 前两条都自己消化并给出反馈，只有落到技能书才走学习校验；新加消耗品类型请挂在 useConsumable 里，
// 别在这里堆 if（这条链路的"点了没反应"是最难查的）。
func (m *Map) useItem(e *Entity, pos uint8) {
	ch := e.char
	if pos < 1 || int(pos) > BagCap {
		bagErr(e, ErrBagSlotEmpty, "bad bag slot")
		return
	}
	bs, ok := ch.Bag[int(pos)]
	if !ok || bs.Qty <= 0 {
		bagErr(e, ErrBagSlotEmpty, "empty slot")
		return
	}
	it := m.spec.Get().ItemByID(bs.Item)
	if it == nil {
		bagErr(e, ErrItemUnknown, "该物品暂不可使用")
		return
	}
	if it.Recall > 0 { // P2 回城卷轴：消耗 1 张 → 跳城镇出生点
		if m.isSafeTown() {
			bagErr(e, ErrJumpDenied, "已在安全区")
			return
		}
		bs.Qty--
		if bs.Qty <= 0 {
			delete(ch.Bag, int(pos))
			m.bagSend(e, 0, int(pos), BagSlot{})
		} else {
			ch.Bag[int(pos)] = bs
			m.bagSend(e, 0, int(pos), bs)
		}
		ch.Dirty = true
		m.townJump(e)
		return
	}
	if m.useConsumable(e, it, int(pos)) { // P6 B6-4：药水/增益剂（含被拒）到此处理完
		return
	}
	if it.Skill <= 0 {
		bagErr(e, ErrItemUnknown, "该物品暂不可使用")
		return
	}
	if it.Cls != 0 && it.Cls != ch.ClassID {
		bagErr(e, ErrItemReq, "职业不符")
		return
	}
	if ch.Skills&(1<<(it.Skill-1)) != 0 {
		bagErr(e, ErrAlreadyLearned, "技能已学会")
		return
	}
	if e.spec != nil && it.Skill > len(e.spec.Skills) {
		bagErr(e, ErrItemReq, "该技能槽尚未开放")
		return
	}
	if e.spec != nil && it.Skill >= 1 && e.spec.Skills[it.Skill-1].Tier >= 2 && ch.Stage < 2 {
		bagErr(e, ErrJobGate, "二段技能需一转后修习") // P2：阶段闸门（数值/01 §5）
		return
	}
	// C2-3：四阶（tier=4）是二转技能——一转号读四阶书必须被拒，否则"二转才有新招"变成空话。
	if e.spec != nil && it.Skill >= 1 && it.Skill <= len(e.spec.Skills) &&
		e.spec.Skills[it.Skill-1].Tier >= 4 && ch.Stage < 3 {
		bagErr(e, ErrJobGate, "四阶技能需二转后修习")
		return
	}
	ch.Skills |= 1 << (it.Skill - 1)
	bs.Qty--
	if bs.Qty <= 0 {
		delete(ch.Bag, int(pos))
		m.bagSend(e, 0, int(pos), BagSlot{})
	} else {
		ch.Bag[int(pos)] = bs
		m.bagSend(e, 0, int(pos), bs)
	}
	ch.Dirty = true
	e.sink.Send(gen.MsgCharInfo, enc(e.charInfoMsg()))
}

// addToBag 入包（堆叠优先合格，整批全有或全无）；成功逐格下发 bag_delta。
// P6 B6-3：装备不堆叠，损耗随格走 → 需要保留 Dur 的调用（拾取掉落）走 addToBagDur。
func (m *Map) addToBag(e *Entity, itemID, plus, qty int) bool {
	return m.addToBagDur(e, itemID, plus, 0, qty)
}

// addToBagDur 同 addToBag，但整批非堆叠品按给定损耗入包（0=完好）。
// 堆叠品忽略 dur：items 校验保证 slot=0 无耐久，耐久只属于单件装备。
func (m *Map) addToBagDur(e *Entity, itemID, plus, dur, qty int) bool {
	if qty <= 0 {
		return false
	}
	ch := e.char
	it := m.spec.Get().ItemByID(itemID)
	if it == nil {
		return false
	}
	if ch.Bag == nil {
		ch.Bag = map[int]BagSlot{}
	}
	stackMax := 0
	if it.Stack > 0 && plus == 0 {
		stackMax = it.Stack
	}
	// 预检容量
	left := qty
	if stackMax > 0 {
		for i := 1; i <= BagCap && left > 0; i++ {
			g := ch.Bag[i]
			if g.Qty > 0 && g.Item == itemID && g.Plus == 0 && g.Qty < stackMax {
				left -= stackMax - g.Qty
			}
		}
		if left > 0 {
			free := 0
			for i := 1; i <= BagCap; i++ {
				if ch.Bag[i].Qty == 0 {
					free++
				}
			}
			if free*stackMax < left {
				return false
			}
		}
	} else {
		if qty == 1 && firstFreeBag(ch) == 0 {
			return false
		}
		if qty > 1 {
			return false // 非堆叠批量（发料侧保证 qty=1）
		}
	}
	// 实际写入
	if stackMax > 0 {
		for i := 1; i <= BagCap && qty > 0; i++ {
			g := ch.Bag[i]
			if g.Qty > 0 && g.Item == itemID && g.Plus == 0 && g.Qty < stackMax {
				add := stackMax - g.Qty
				if add > qty {
					add = qty
				}
				g.Qty += add
				qty -= add
				ch.Bag[i] = g
				m.bagSend(e, 0, i, g)
			}
		}
	}
	for qty > 0 {
		pos := firstFreeBag(ch)
		if pos == 0 {
			break
		}
		n := qty
		if stackMax > 0 && n > stackMax {
			n = stackMax
		}
		ch.Bag[pos] = BagSlot{Item: itemID, Plus: plus, Qty: n, Dur: dur}
		qty -= n
		m.bagSend(e, 0, pos, ch.Bag[pos])
	}
	ch.Dirty = true
	return true
}

// giveItem GM/测试发物：装备落空格；材料/书走堆叠。返回首落格号（0=失败）。
func (m *Map) giveItem(e *Entity, itemID, plus, qty int) int {
	ch := e.char
	it := m.spec.Get().ItemByID(itemID)
	if it == nil {
		bagErr(e, ErrItemUnknown, "unknown item")
		return 0
	}
	if qty <= 0 {
		qty = 1
	}
	if it.Stack > 0 || qty > 1 {
		if !m.addToBag(e, itemID, 0, qty) {
			bagErr(e, ErrBagFull, "背包已满")
			return 0
		}
		for i := 1; i <= BagCap; i++ {
			if g := ch.Bag[i]; g.Qty > 0 && g.Item == itemID {
				return i
			}
		}
		return 0
	}
	pos := firstFreeBag(ch)
	if pos == 0 {
		bagErr(e, ErrBagFull, "背包已满")
		return 0
	}
	if ch.Bag == nil {
		ch.Bag = map[int]BagSlot{}
	}
	ch.Bag[pos] = BagSlot{Item: itemID, Plus: plus, Qty: 1}
	ch.Dirty = true
	m.bagSend(e, 0, pos, ch.Bag[pos])
	return pos
}
