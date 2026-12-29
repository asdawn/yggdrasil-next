// npc.go — P1 NPC/商店/强化台（npcs.toml + shops.toml + enhance.toml）。
// 交互半径 ≤3 格；商店裁决全在服务端（货架成员/金币/背包容量/赛季闸门）。
package world

import (
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/gen"
)

// seedNPCs 建图时静态布点（与 seedMobs 同理：先于 run()，入场客户端立即可见）。
func (m *Map) seedNPCs() {
	snap := m.spec.Get()
	npcs := snap.NpcsFor(m.Key)
	for _, n := range npcs {
		m.mu.Lock()
		eid := m.allocEID(KindNPC)
		m.mu.Unlock()
		e := &Entity{
			EID: eid, Kind: KindNPC, Name: n.Name, Model: uint16(n.Model),
			X: clampTile(float64(n.X), m.W), Y: clampTile(float64(n.Y), m.H),
			Dir: 8, npcKey: n.Key, HP: 1, MaxHP: 1,
		}
		m.mu.Lock()
		m.entities[eid] = e
		m.order = append(m.order, eid)
		m.mu.Unlock()
	}
	if len(npcs) > 0 && m.log != nil {
		m.log.Printf("map %s seeded %d npcs", m.Key, len(npcs))
	}
}

func (m *Map) findPlayer(c cmd) *Entity {
	m.mu.RLock()
	e := m.entities[c.eid]
	m.mu.RUnlock()
	if e == nil || e.char == nil || e.sink == nil || e.Dead {
		return nil
	}
	return e
}

// npcGuard NPC 交互复核（P6 B6-5 从"花钱/吞件"链路抽出）：实体在不在、是不是 NPC、
// 活着没、距离 ≤3.5、职能对不对。fn="" 表示只判前四项（npc_talk 自己按 func 分模式）。
// 前端面板可能停在强化前/换图前的旧数据，服务端不能只信它——B8 记债里
// "onEnhance 缺 NPC 距离校验"的正面解法就是把每条 NPC 交易都走这里。
func (m *Map) npcGuard(e *Entity, npcEid uint32, fn, deny string) (*Entity, *dataspec.Npc, bool) {
	m.mu.RLock()
	npc := m.entities[npcEid]
	m.mu.RUnlock()
	if npc == nil || npc.Kind != KindNPC || npc.Dead {
		bagErr(e, ErrItemUnknown, "无此 NPC")
		return nil, nil, false
	}
	if dist(e, npc) > 3.5 {
		bagErr(e, ErrItemUnknown, "距离过远")
		return nil, nil, false
	}
	n := m.spec.Get().NpcByKey(npc.npcKey)
	if n == nil {
		bagErr(e, ErrItemUnknown, "npc 配置缺失")
		return nil, nil, false
	}
	if fn != "" && n.Func != fn {
		bagErr(e, ErrItemUnknown, deny)
		return nil, nil, false
	}
	return npc, n, true
}

// onNpcTalk npc_talk：定位 NPC → npc_menu + 逐条 shop_entry。
func (m *Map) onNpcTalk(c cmd) {
	e := m.findPlayer(c)
	if e == nil {
		return
	}
	npc, n, ok := m.npcGuard(e, c.target, "", "")
	if !ok {
		return
	}
	m.questTalk(e, n.Key) // C2-2：offer 型任务在此验背包交付（不够数只 toast，不拦菜单）
	snap := m.spec.Get()
	mode := uint8(0)
	switch n.Func {
	case "shop":
		mode = 1
	case "enhance":
		mode = 2
	case "book":
		mode = 3
	case "job": // P2：转职导师（npc_menu 后紧跟一条 job_dialog）
		mode = 4
	case "mix": // P6 B6-5：翅膀合成师（行数=配方条数，行由客户端表渲；开放位在 wing_mask）
		mode = 5
	}
	var entries []dataspec.ShopEntry
	if mode == 1 || mode == 3 {
		for _, en := range snap.ShopEntriesFor(n.Key) {
			if mode == 3 { // 书商按玩家职业过滤（服务端裁决，防越职购书）
				if it := snap.ItemByID(int(en.ItemID)); it == nil || (it.Cls != 0 && it.Cls != e.char.ClassID) {
					continue
				}
			}
			entries = append(entries, en)
		}
	}
	mask := uint8(0)
	count := uint8(len(entries))
	if mode == 5 {
		count = 0
		for _, r := range snap.WingRows() {
			if r.Gen >= 1 && r.Gen <= 8 {
				count++
				if snap.WingOpen(r) {
					mask |= 1 << (r.Gen - 1)
				}
			}
		}
	}
	e.sink.Send(gen.MsgNpcMenu, enc(&gen.NpcMenu{NpcEid: npc.EID, Mode: mode, Count: count, WingMask: mask}))
	for _, en := range entries {
		e.sink.Send(gen.MsgShopEntry, enc(&gen.ShopEntry{ItemId: en.ItemID, Price: en.Price}))
	}
	if mode == 4 {
		m.sendJobDialog(e)
	}
}

// onShopBuy shop_buy：货架成员 + 金币 + 容量三重裁决。
func (m *Map) onShopBuy(c cmd) {
	e := m.findPlayer(c)
	if e == nil {
		return
	}
	ch := e.char
	snap := m.spec.Get()
	it := snap.ItemByID(int(c.shopItem))
	if it == nil {
		bagErr(e, ErrItemUnknown, "unknown item")
		return
	}
	price, ok := snap.ShopPriceOf(it.ID)
	if !ok {
		bagErr(e, ErrShopUnknown, "非货架商品")
		return
	}
	qty := int(c.shopQty)
	if qty <= 0 {
		qty = 1
	}
	if it.Stack > 0 {
		if qty > it.Stack {
			qty = it.Stack
		}
	} else {
		qty = 1
	}
	total := int64(price) * int64(qty)
	if ch.Gold < total {
		bagErr(e, ErrNotEnoughGold, "金币不足")
		return
	}
	if !m.addToBag(e, it.ID, 0, qty) {
		bagErr(e, ErrBagFull, "背包已满")
		return
	}
	m.addGold(e, -total, "shop_buy", it.Key+"×"+itoa(qty))
	e.sink.Send(gen.MsgSelfUpdate, enc(e.selfUpdate(0)))
}

// onShopSell shop_sell：整格卖出（含堆叠），售价 price/2。
func (m *Map) onShopSell(c cmd) {
	e := m.findPlayer(c)
	if e == nil {
		return
	}
	ch := e.char
	pos := int(c.bagSlot)
	if pos < 1 || pos > BagCap || ch.Bag[pos].Qty <= 0 {
		bagErr(e, ErrBagSlotEmpty, "空格")
		return
	}
	bs := ch.Bag[pos]
	it := m.spec.Get().ItemByID(bs.Item)
	if it == nil || it.Price <= 0 {
		bagErr(e, ErrItemUnknown, "不可出售")
		return
	}
	gain := it.Price / 2 * int64(bs.Qty)
	delete(ch.Bag, pos)
	m.bagSend(e, 0, pos, BagSlot{})
	m.addGold(e, gain, "shop_sell", it.Key+"×"+itoa(bs.Qty))
	e.sink.Send(gen.MsgSelfUpdate, enc(e.selfUpdate(0)))
}

// onEnhance enhance_op：强化台裁决（enhance.toml 行 = 材料/费用/概率/失败惩罚）。
func (m *Map) onEnhance(c cmd) {
	e := m.findPlayer(c)
	if e == nil {
		return
	}
	// C3：强化是 NPC 交易，与修理同走 npcGuard 复核实体/距离/职能（锻造师 func=enhance）。
	// 前端面板可能停在强化前/换图前的旧数据，服务端不能只信它给的背包格；
	// "锻造师才受理"不能只存在于修理链——否则伪造 enhance_op(npc_eid=0) 就能在野外远程强化。
	if _, _, ok := m.npcGuard(e, c.target, "enhance", "这位不接强化活（要找锻造师）"); !ok {
		return
	}
	ch := e.char
	pos := int(c.bagSlot)
	bs, ok := ch.Bag[pos]
	if !ok || bs.Qty <= 0 {
		bagErr(e, ErrBagSlotEmpty, "空格")
		return
	}
	snap := m.spec.Get()
	it := snap.ItemByID(bs.Item)
	// P6 B6-5：槽 7（翅膀）也上强化台——"翼级"就是强化等级，[wing_meta] 的
	// attack_per_wing_lev / defense_per_wing_lev 与 absorb_per_wing_lev 全靠它才有真身。
	if it == nil || it.Slot < 1 || it.Slot > dataspec.SlotWing {
		bagErr(e, ErrItemUnknown, "非装备，不可强化")
		return
	}
	next := bs.Plus + 1
	plusCap := 15
	if it.Slot == dataspec.SlotWing {
		plusCap = snap.Enhance.WingPlusCap() // 翅膀独立上限（表没写=沿用 +15）
	}
	if next > plusCap {
		bagErr(e, ErrSeasonLocked, "已达 +"+itoa(plusCap))
		return
	}
	row := snap.EnhanceRowFor(next)
	if row == nil || row.Season > snap.Config.Season {
		bagErr(e, ErrSeasonLocked, "该档位赛季未开放")
		return
	}
	if ch.Gold < row.Cost {
		bagErr(e, ErrNotEnoughGold, "金币不足")
		return
	}
	// 材料余量预检（不含目标格自身）
	for _, res := range row.Resolved {
		have := 0
		for i := 1; i <= BagCap; i++ {
			if i == pos {
				continue
			}
			if g := ch.Bag[i]; g.Qty > 0 && g.Item == res.ItemID {
				have += g.Qty
			}
		}
		if have < res.N {
			bagErr(e, ErrNeedMaterial, "材料不足")
			return
		}
	}
	// 扣材料（逐格递减并下发 bag_delta）
	for _, res := range row.Resolved {
		need := res.N
		for i := 1; i <= BagCap && need > 0; i++ {
			if i == pos {
				continue
			}
			g := ch.Bag[i]
			if g.Qty <= 0 || g.Item != res.ItemID {
				continue
			}
			take := g.Qty
			if take > need {
				take = need
			}
			g.Qty -= take
			need -= take
			if g.Qty <= 0 {
				delete(ch.Bag, i)
				m.bagSend(e, 0, i, BagSlot{})
			} else {
				ch.Bag[i] = g
				m.bagSend(e, 0, i, g)
			}
		}
	}
	m.addGold(e, -row.Cost, "enhance_fee", it.Key+" +"+itoa(next))

	prev := bs.Plus // 流水要记"裁决前"的强化等级（下面 bs.Plus 会被改）
	event := uint8(3)
	if m.rng.Intn(100) < row.Rate {
		bs.Plus = next
		event = 1
	} else {
		switch row.Fail {
		case "down1":
			if bs.Plus > 0 {
				bs.Plus--
			}
			event = 2
		case "down_to_6":
			if bs.Plus > 6 {
				bs.Plus = 6
			}
			event = 2
		case "down_to_7":
			if bs.Plus > 7 {
				bs.Plus = 7
			}
			event = 2
		case "down2":
			bs.Plus -= 2
			if bs.Plus < 0 {
				bs.Plus = 0
			}
			event = 2
		case "down3":
			bs.Plus -= 3
			if bs.Plus < 0 {
				bs.Plus = 0
			}
			event = 2
		}
	}
	ch.Bag[pos] = bs
	m.bagSend(e, 0, pos, bs)
	e.sink.Send(gen.MsgEnhanceResult, enc(&gen.EnhanceResult{BagSlot: uint8(pos), NewPlus: uint8(bs.Plus), Event: event}))
	e.sink.Send(gen.MsgSelfUpdate, enc(e.selfUpdate(0)))
	// P6 B3：强化=不可再生结果（+1 与掉级都赔不起），流水先落、存档即时写。
	m.au.Ev("enhance", ch.Name, map[string]any{
		"item": it.Key, "slot": pos, "from": prev, "to": bs.Plus,
		"event": event, "cost": row.Cost, "rate": row.Rate, "map": m.Key,
	})
	m.persistCritical(e, "enhance")
}
