// wing.go — P6 B6-5 翅膀合成（enhance.toml [[wing]] → mix_op / mix_result 裁决）。
//
// 数值权威全在表里（[[wing]] 行 + [wing_meta]），本文件只做四件事：
// **能不能合（赛季）→ 用哪些格（关键件与材料）→ 成不成（roll）→ 吞什么留什么（on_fail）**。
//
// 三条纪律（都是从 B6-3/B6-4 的教训搬过来的）：
//   - **先拦后吞**：产出位不够就直接拒单，绝不"扣完材料才发现没地方放翅膀"。
//   - **按件处置，不是一把梭**：失败结果先 roll，再逐条材料按自己的 on_fail 结算——
//     1 代保武器、2 代翅膀掉回 +0、3 代翅膀掉两级，同一次失败三种命运并存。
//     先扣后倒是写不出这个的（扣完就不知道自己该留哪件了）。
//   - **账单出声**：mix_result.text 是人话（成功率/吞了啥/留了啥），服务端算完顺手写好，
//     客户端不再拼一套，免得两端各说各话。
//
// 材料一律取**背包格**（已穿的不算）：吃掉身上武器要先脱再吞，失败还可能把面板改残；
// 合成师面板因此提示"把要投的装备放进背包"。
package world

import (
	"strings"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/gen"
)

// mixCell 本次合成从某个背包格扣掉的数量（谓词件恒 1，堆叠材料可跨格凑）。
type mixCell struct {
	pos  int
	take int
}

// mixPlan 一条材料解析到的具体格子集合 + 该材料的关键件属性。
type mixPlan struct {
	mt    *dataspec.WingMat
	cells []mixCell
	key   bool
}

// onMixOp mix_op：翅膀合成（NPC 职能与距离服务端复核，同 repair_op 口径）。
func (m *Map) onMixOp(c cmd) {
	e := m.findPlayer(c)
	if e == nil {
		return
	}
	_, _, ok := m.npcGuard(e, c.target, "mix", "这位不做翅膀（要找羽翼匠）")
	if !ok {
		return
	}
	ch := e.char
	snap := m.spec.Get()
	row := snap.WingByGen(int(c.mixGen))
	if row == nil {
		bagErr(e, gen.ErrMixGenBad, "服务端表里没有第 "+itoa(int(c.mixGen))+" 代翅膀")
		return
	}
	if !snap.WingOpen(row) {
		bagErr(e, ErrSeasonLocked, row.Name+" 要到赛季 "+itoa(row.Season)+" 才开（当前 "+itoa(snap.Config.Season)+"）")
		return
	}
	out := snap.ItemByID(row.OutItemID)
	if out == nil {
		bagErr(e, gen.ErrMixGenBad, "配方产出件缺失："+row.Out)
		return
	}
	plans, keyPlus, code, msg := m.mixResolve(e, row, int(c.mixKey))
	if code != 0 {
		bagErr(e, code, msg)
		return
	}
	if firstFreeBag(ch) == 0 {
		bagErr(e, ErrBagFull, "背包没有空格放新翅膀（先清一两格再合）")
		return
	}

	rate := row.RateAt(keyPlus)
	success := m.rng.Intn(100) < rate
	gone, kept, keyPlusAfter := m.mixSettle(e, plans, success)

	newPlus := uint8(0)
	var outID uint16
	var text string
	if success {
		if !m.addToBagDur(e, out.ID, 0, 0, 1) {
			// 预检过容量，走到这里只可能是并发/坏档；宁可报"背包已满"也不能白吞材料。
			bagErr(e, ErrBagFull, "背包放不下 "+out.Name)
			return
		}
		outID = uint16(out.ID) // 契约（proto mix_result.item_id）：只有真到手那件才报 id，失败=0
		text = "合成成功：" + out.Name + "（成功率 " + itoa(rate) + "%）｜消耗 " + joinDesc(gone)
	} else {
		if keyPlusAfter > 0 {
			newPlus = uint8(keyPlusAfter)
		} // -1=整包材料都被吞（没有保全件可回显），报 +0 而不是 255
		text = "合成失败（成功率 " + itoa(rate) + "%）｜消耗 " + joinDesc(gone)
		if len(kept) > 0 {
			text += "；保全 " + joinDesc(kept)
		}
	}

	e.sink.Send(gen.MsgMixResult, enc(&gen.MixResult{
		Gen: uint8(row.Gen), Event: mixEvent(success), ItemId: outID,
		Plus: newPlus, Rate: uint8(rate), Text: SanitizeNotice(text),
	}))
	e.sink.Send(gen.MsgSelfUpdate, enc(e.selfUpdate(0)))
	ch.Dirty = true
	if m.au != nil {
		m.au.Ev("mix", ch.Name, map[string]any{
			"gen": row.Gen, "out": out.Key, "ok": success, "rate": rate,
			"key_plus": keyPlus, "map": m.Key, "npc": row.Name,
		})
	}
	m.persistCritical(e, "mix")
}

// mixEvent 1=成功 2=失败（与 proto mix_result.event 注释同源；客户端按它选颜色/音效）。
func mixEvent(success bool) uint8 {
	if success {
		return 1
	}
	return 2
}

// mixResolve 把配方行翻成"吃哪几格"。返回 (plans, 关键件强化等级, 错误码, 文案)；错误码 0=通过。
// 关键件优先按玩家点名的格子走（rate 跟它算），点名格不合格就拒——客户端面板再快也不权威。
func (m *Map) mixResolve(e *Entity, row *dataspec.WingRow, keySlot int) ([]mixPlan, int, uint16, string) {
	ch := e.char
	snap := m.spec.Get()
	used := map[int]bool{}
	keyIdx := row.KeyMat()
	plans := make([]mixPlan, 0, len(row.Materials))
	keyPlus := 0

	for i := range row.Materials {
		mt := &row.Materials[i]
		isKey := i == keyIdx
		var cells []mixCell
		if isKey && keySlot > 0 {
			bs, have := ch.Bag[keySlot]
			if !have || bs.Qty <= 0 {
				return nil, 0, ErrBagSlotEmpty, "关键件那一格是空的"
			}
			it := snap.ItemByID(bs.Item)
			if it == nil || !mt.MatchItem(bs.Item, it.Slot, it.Cls, bs.Plus, ch.ClassID) {
				return nil, 0, gen.ErrMixKeyBad,
					"第 " + itoa(keySlot) + " 格不是 " + row.Name + " 要的关键件（见材料行" + wingMatText(mt) + "）"
			}
			cells = []mixCell{{pos: keySlot, take: 1}}
		} else {
			cells = m.mixPick(ch, snap, mt, used)
			if len(cells) == 0 {
				return nil, 0, ErrNeedMaterial, "材料不足：" + wingMatText(mt)
			}
		}
		for _, cl := range cells {
			used[cl.pos] = true
		}
		if isKey {
			bs := ch.Bag[cells[0].pos]
			keyPlus = bs.Plus
		}
		plans = append(plans, mixPlan{mt: mt, cells: cells, key: isKey})
	}
	return plans, keyPlus, 0, ""
}

// mixPick 自动挑格：谓词件按强化等级排序取（关键件取最高 = 成功率最优；
// 非关键件取最低 = 玩家当然不想让系统吃掉他最好的那件），指名件按数量跨格凑。
func (m *Map) mixPick(ch *CharData, snap *dataspec.Snapshot, mt *dataspec.WingMat, used map[int]bool) []mixCell {
	type cand struct {
		pos  int
		plus int
		qty  int
	}
	var cands []cand
	for pos := 1; pos <= BagCap; pos++ {
		if used[pos] {
			continue
		}
		bs := ch.Bag[pos]
		if bs.Qty <= 0 {
			continue
		}
		it := snap.ItemByID(bs.Item)
		if it == nil {
			continue
		}
		if !mt.MatchItem(bs.Item, it.Slot, it.Cls, bs.Plus, ch.ClassID) {
			continue
		}
		cands = append(cands, cand{pos: pos, plus: bs.Plus, qty: bs.Qty})
	}
	if len(cands) == 0 {
		return nil
	}
	// 冒泡够了（背包 64 格、候选通常个位数），不为此 sort.Slice 再引一层反转逻辑。
	// 方向就是策略：关键件吃"强化最高"那格（rate 跟它算，替玩家多要几个百分点）；
	// 普通谓词件吃"最低"那格（同样的达标件，别把 +12 的武器喂进去）。
	for a := 0; a < len(cands); a++ {
		for b := a + 1; b < len(cands); b++ {
			soonest := cands[b].plus > cands[a].plus // 高优先（关键件）
			if !mt.RatePlus {
				soonest = cands[b].plus < cands[a].plus // 低优先（普通谓词件）
			}
			if soonest {
				cands[a], cands[b] = cands[b], cands[a]
			}
		}
	}
	need := mt.N
	if need < 1 {
		need = 1
	}
	var out []mixCell
	if mt.NeedSlot > 0 {
		for _, c := range cands {
			if need <= 0 {
				break
			}
			out = append(out, mixCell{pos: c.pos, take: 1})
			need--
		}
	} else {
		for _, c := range cands {
			if need <= 0 {
				break
			}
			take := c.qty
			if take > need {
				take = need
			}
			out = append(out, mixCell{pos: c.pos, take: take})
			need -= take
		}
	}
	if need > 0 {
		return nil // 凑不齐：整条材料判不足（不做"先扣一半"的部分成交）
	}
	return out
}

// mixSettle 结算。成功=全部吞掉；失败=逐件按自己的 on_fail 处置。
// 返回（吞掉的、保全的）文案，以及 mix_result.plus——失败后"最该被看见的那件"的强化等级
// （降级件 > 关键件 > 首个保全件），全被吞时保持 -1 由调用方报 +0。
func (m *Map) mixSettle(e *Entity, plans []mixPlan, success bool) (gone, kept []string, keyPlusAfter int) {
	ch := e.char
	snap := m.spec.Get()
	keyPlusAfter = -1
	keptAfter, keptSeen := -1, false // 第一条被保全的装备件（兜底回显）
	keyAfter, keySeen := -1, false   // rate_plus 关键件（成功率跟它算的那件）
	degAfter, degSeen := -1, false   // 被降级的那件（reset0/down2）——玩家最该看见的变化
	for _, p := range plans {
		fail := p.mt.OnFail
		if success {
			fail = dataspec.WingFailLose
		}
		var names []string
		for _, cl := range p.cells {
			bs, ok := ch.Bag[cl.pos]
			if !ok || bs.Qty <= 0 {
				continue
			}
			it := snap.ItemByID(bs.Item)
			nm := "材料"
			if it != nil {
				nm = itemCellName(it, bs)
			}
			after := -1 // 本格结算后的强化等级（-1=这格已空/被吞）
			switch fail {
			case dataspec.WingFailKeep:
				after = bs.Plus
				kept = append(kept, nm)
			case dataspec.WingFailReset0:
				after = 0
				if bs.Plus > 0 {
					names = append(names, nm+" → +0")
					bs.Plus = 0
				} else {
					names = append(names, nm)
				}
				ch.Bag[cl.pos] = bs
				m.bagSend(e, 0, cl.pos, bs)
				kept = append(kept, names[len(names)-1])
			case dataspec.WingFailDown2:
				was := bs.Plus
				bs.Plus -= 2
				if bs.Plus < 0 {
					bs.Plus = 0
				}
				after = bs.Plus
				if bs.Plus != was {
					kept = append(kept, nm+" → +"+itoa(bs.Plus))
				} else {
					kept = append(kept, nm)
				}
				ch.Bag[cl.pos] = bs
				m.bagSend(e, 0, cl.pos, bs)
			default: // lose
				bs.Qty -= cl.take
				if bs.Qty <= 0 {
					delete(ch.Bag, cl.pos)
					m.bagSend(e, 0, cl.pos, BagSlot{})
				} else {
					ch.Bag[cl.pos] = bs
					m.bagSend(e, 0, cl.pos, bs)
				}
				if cl.take > 1 {
					gone = append(gone, nm+"×"+itoa(cl.take))
				} else {
					gone = append(gone, nm)
				}
			}
			// plus 回显优先级：**被降级的那件 > rate_plus 关键件 > 第一条保全件**。
			// 3 代配方没有关键件（固定率），但 2 代翅膀照样掉两级——面板要能读出"掉到 +几"，
			// 而不是把同批保全的 +13 武器回显成"好像武器掉了"。
			if after >= 0 {
				if !keptSeen {
					keptAfter, keptSeen = after, true
				}
				if p.key && !keySeen {
					keyAfter, keySeen = after, true
				}
				if fail != dataspec.WingFailLose && fail != dataspec.WingFailKeep && !degSeen {
					degAfter, degSeen = after, true
				}
			}
		}
	}
	switch {
	case degSeen:
		keyPlusAfter = degAfter
	case keySeen:
		keyPlusAfter = keyAfter
	case keptSeen:
		keyPlusAfter = keptAfter
	}
	return gone, kept, keyPlusAfter
}

// itemCellName 格子内容的展示名（带 +N）。
func itemCellName(it *dataspec.Item, bs BagSlot) string {
	n := it.Name
	if n == "" {
		n = it.Key
	}
	if bs.Plus > 0 {
		n += "+" + itoa(bs.Plus)
	}
	return n
}

// wingMatText 一条材料的配方描述（客户端面板与服务端错误文案共用，别两端各写一套）。
func wingMatText(mt *dataspec.WingMat) string {
	if mt.NeedSlot > 0 {
		hi := mt.NeedSlotHi
		if hi == 0 {
			hi = mt.NeedSlot
		}
		s := "装备槽 " + itoa(mt.NeedSlot)
		if hi != mt.NeedSlot {
			s += "~" + itoa(hi)
		}
		if mt.NeedCls {
			s += "·本职业"
		}
		s += "·≥+" + itoa(mt.NeedPlus)
		if mt.N > 1 {
			s += "×" + itoa(mt.N)
		}
		return s
	}
	n := mt.N
	if n < 1 {
		n = 1
	}
	if n > 1 {
		return mt.NameHint() + "×" + itoa(n)
	}
	return mt.NameHint()
}

// joinDesc 顿号拼接（空表返回"无"，免得账单读成"消耗 "）。
func joinDesc(list []string) string {
	if len(list) == 0 {
		return "无"
	}
	return strings.Join(list, "、")
}
