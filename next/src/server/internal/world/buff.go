// buff.go — P6 B6-4 消耗品与临时增益（数值/01 §2 战吼档 + config.toml [buff]）。
//
// 一句话架构：物品表只声明"这颗药给什么"，本文件决定"能不能给、给多久、到期怎么退"。
// 增益走 CharData（跳图换 Entity 不换 *CharData，与 B6-2 的 cdSlotUntil 同构），
// recalc 读它 → 面板/攻速自动跟着涨落，**不另开第二条数值通道**（那是"属性对不上"的源头）。
//
// 三条闸门（都可表调，别在调用点写死）：
//   - 公共冷却 `[buff].potion_cd_ms`：只挡治疗/增益类，回城卷与读书不吃（它们不是续航手段，
//     加冷却只会让既有链路白白变红）。
//   - 位上限 `[buff].max_slots`：满则新增益回 err39，**不挤掉旧的**（挤掉=玩家没同意就换 buff）。
//   - 时长上限 `[buff].max_dur_s`：夹在 dataspec 侧，防表写出"永久 buff"。
package world

import (
	"strconv"
	"time"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/gen"
)

// buffSlot 一条在生效中的增益。整个类型不导出且字段全小写 → 随 CharData 一起**免落盘**：
// 下线丢的是几十秒的药水效果，换来不必给每条 buff 接一遍 B3 落盘/迁移链路。
// （真要落盘，先把 until 改成绝对时间戳并加 schema_ver 迁移——现在这样存会"重连即永久"。）
type buffSlot struct {
	kind    uint8  // dataspec.BuffAtk/BuffDef/BuffSpd
	src     uint16 // 来源 items.id（0 预留给技能光环等非物品来源）
	val     int    // 加算点数
	untilMs int64  // unix 毫秒终点（服务端权威）
}

// isHeal 治疗/增益类消耗品（吃公共冷却的那一类）。谓词本身在 dataspec（纯表形状判断），
// "吃不吃冷却"这条规则才是 world 侧的口径。
func isHeal(it *dataspec.Item) bool {
	return it != nil && (it.HealHP > 0 || it.HealMP > 0 || it.BuffKind > 0)
}

// buffAt 索引某来源的格子（-1=没有）。
func (ch *CharData) buffAt(src uint16) int {
	for i := range ch.buffs {
		if ch.buffs[i].kind != 0 && ch.buffs[i].src == src {
			return i
		}
	}
	return -1
}

// buffGain 某类增益的当前合计（recalc 用；过期条目顺手视为 0，不在此处清理——
// 清理由 buffTick 统一做，避免"读一次就把状态改了"的隐式副作用）。
func (ch *CharData) buffGain(kind uint8, nowMs int64) int {
	sum := 0
	for i := range ch.buffs {
		b := &ch.buffs[i]
		if b.kind == kind && b.val > 0 && b.untilMs > nowMs {
			sum += b.val
		}
	}
	return sum
}

// sendBuff 推一条增益给自己（remain=0 也发，用来收尾 UI）。
// 无出口（GM 脚本实体/竖切无 sink）直接返回——本消息只对自己有意义，不广播。
func (m *Map) sendBuff(e *Entity, b *buffSlot, durMs, remainMs int64) {
	if e.sink == nil || e.char == nil || b == nil {
		return
	}
	if remainMs < 0 {
		remainMs = 0
	}
	e.sink.Send(gen.MsgBuffSync, enc(&gen.BuffSync{
		Src: b.src, Kind: b.kind, Val: uint16(clampU16(b.val)),
		DurMs: uint32(clampU32(durMs)), RemainMs: uint32(clampU32(remainMs)),
	}))
}

func clampU16(v int) int {
	if v < 0 {
		return 0
	}
	if v > 65535 {
		return 65535
	}
	return v
}

func clampU32(v int64) int64 {
	if v < 0 {
		return 0
	}
	if v > 4294967295 {
		return 4294967295
	}
	return v
}

// syncBuffs 进场/跳图/接管后补发仍在生效的增益（同 syncSkillCd 的纪律：
// 不做这件事的表现是"buff 还在加属性但 UI 一个都不显示"，玩家读成吃了假药）。
func (m *Map) syncBuffs(e *Entity) {
	if e.char == nil {
		return
	}
	now := time.Now().UnixMilli()
	for i := range e.char.buffs {
		b := &e.char.buffs[i]
		if b.kind == 0 || b.untilMs <= now {
			continue
		}
		m.sendBuff(e, b, b.untilMs-now, b.untilMs-now) // 补发时"总长"只能给剩余（真实总长只在施加那拍准）
	}
}

// applyBuff 施加/刷新一条增益。返回 (格子, 本次时长 ms, 拒绝原因码 0=成功)。
//
// 同源刷新**不叠层**：叠层会让"再喝一瓶"变成数值投资，而药水的定位是"续上"，
// 而且叠上去之后面板要回退几次才干净——内测阶段无法向玩家解释。
func (m *Map) applyBuff(e *Entity, it *dataspec.Item, nowMs int64) (int, int64, uint16) {
	ch := e.char
	rule := m.spec.Get().Config.Buff
	kind := it.BuffKind
	if kind == 0 || kind > dataspec.MaxBuffKind || it.BuffVal <= 0 {
		return -1, 0, gen.ErrItemUnknown
	}
	durMs := it.DurMs(rule)
	if durMs <= 0 {
		return -1, 0, gen.ErrItemUnknown
	}
	src := uint16(it.ID)
	if i := ch.buffAt(src); i >= 0 { // 同源：刷新时长 + 数值（表改过就跟着改），不占新格
		ch.buffs[i].val = it.BuffVal
		ch.buffs[i].kind = kind
		ch.buffs[i].untilMs = nowMs + durMs
		return i, durMs, 0
	}
	n := 0
	free := -1
	for i := range ch.buffs {
		b := &ch.buffs[i]
		if b.kind == 0 {
			if free < 0 {
				free = i
			}
			continue
		}
		if b.untilMs > nowMs {
			n++
		} else if free < 0 { // 已过期的条目先回收（不占位）
			free = i
		}
	}
	if free < 0 || n >= rule.MaxSlots {
		return -1, 0, gen.ErrBuffFull
	}
	b := &ch.buffs[free]
	*b = buffSlot{kind: kind, src: src, val: it.BuffVal, untilMs: nowMs + durMs}
	return free, durMs, 0
}

// useConsumable bag_op op=4 的治疗/增益分支。返回 true 表示本件已被本函数处理完
// （含被拒：拒绝也要出声，静默的"点了没反应"和"服务器吞操作"在玩家眼里是同一件事）。
//
// 结算顺序是有意排的：先判冷却（最便宜、最能挡脚本），再判"有没有可回的量"，
// 最后才扣物品——任何一条拦下都不能吃掉玩家一瓶药。
func (m *Map) useConsumable(e *Entity, it *dataspec.Item, pos int) bool {
	ch := e.char
	if !isHeal(it) || ch == nil {
		return false
	}
	rule := m.spec.Get().Config.Buff
	now := time.Now().UnixMilli()

	if cd := it.UseCdMs(rule); cd > 0 && now < ch.potionUntilMs {
		bagErr(e, gen.ErrUseCool, "刚喝过，缓 "+strconv.FormatFloat(float64(ch.potionUntilMs-now)/1000.0, 'f', 1, 64)+" 秒")
		return true
	}
	// 满血满蓝不让你"灌药占冷却"：治疗类件若完全没有可回的量就拒（0.97k 同口径，
	// 也挡住挂机脚本把药水当心跳包刷）。纯增益件不受此条约束。
	needHP := it.HealHP > 0 && e.HP < e.MaxHP
	needMP := it.HealMP > 0 && e.MP < e.MaxMP
	if it.HealHP > 0 || it.HealMP > 0 {
		if !needHP && !needMP && it.BuffKind == 0 {
			bagErr(e, gen.ErrUseDenied, "状态完好，不用喝")
			return true
		}
	}
	bs, ok := ch.Bag[pos]
	if !ok || bs.Qty <= 0 {
		bagErr(e, gen.ErrBagSlotEmpty, "格子空了")
		return true
	}

	// ① 扣一件（先扣再结算：结算失败也不该退钱退货，但上面的闸门已保证到这一步必然生效）
	bs.Qty--
	if bs.Qty <= 0 {
		delete(ch.Bag, pos)
		m.bagSend(e, 0, pos, BagSlot{})
	} else {
		ch.Bag[pos] = bs
		m.bagSend(e, 0, pos, bs)
	}
	ch.Dirty = true
	if cd := it.UseCdMs(rule); cd > 0 {
		ch.potionUntilMs = now + int64(cd)
	}

	// ② 瞬回
	if it.HealHP > 0 {
		e.HP += it.HealHP
		if e.HP > e.MaxHP {
			e.HP = e.MaxHP
		}
	}
	if it.HealMP > 0 {
		e.MP += it.HealMP
		if e.MP > e.MaxMP {
			e.MP = e.MaxMP
		}
	}

	// ③ 增益（可能因为位满被拒：此时治疗**已经生效**，所以提示要说清"药喝了、buff 没上"）
	var panel bool
	if it.BuffKind > 0 {
		idx, durMs, rej := m.applyBuff(e, it, now)
		if rej != 0 {
			bagErr(e, rej, "增益位已满（"+strconv.Itoa(rule.MaxSlots)+" 条），这条 "+dataspec.BuffKindName(it.BuffKind)+" 没上")
		} else {
			b := &ch.buffs[idx]
			m.sendBuff(e, b, durMs, durMs)
			panel = true
		}
	}

	// ④ 面板：增益动的是攻/防/攻速，必须重算并重发（漏发=玩家看到血回了但攻没变，读成"假药"）
	if panel {
		e.recalc(m)
		e.sink.Send(gen.MsgCharInfo, enc(e.charInfoMsg()))
	}
	if e.sink != nil {
		e.sink.Send(gen.MsgSelfUpdate, enc(e.selfUpdate(0)))
	}
	if m.au != nil {
		m.au.Ev("use", ch.Name, map[string]any{
			"item": it.Key, "map": m.Key, "hp": it.HealHP, "mp": it.HealMP,
			"buff": int(it.BuffKind), "val": it.BuffVal, "dur_s": it.BuffDurS,
		})
	}
	m.persistCritical(e, "use")
	NoticeSink(e.sink, "使用 "+it.Name+"（"+it.UsableText()+"）", NoticeToast, 4)
	return true
}

// buffTick 到期清理：过期条目清空并推 remain=0，面板跟着回落。
// 放在 pkDecayTick 旁边（同一拍、只遍历玩家），不做成"每条 buff 一个定时器"——
// 定时器会让跳图/接管时的生命周期管理再长一层，而这里本来就是"到点重算一次"的活。
func (m *Map) buffTick(t int64) {
	now := time.Now().UnixMilli()
	for _, e := range m.entitiesSnapshot() {
		if e.Kind != KindPlayer || e.char == nil {
			continue
		}
		ch := e.char
		due := false
		for i := range ch.buffs {
			b := &ch.buffs[i]
			if b.kind == 0 || b.untilMs > now {
				continue
			}
			src, kind := int(b.src), b.kind // 清空后读不到，必须先取值（否则审计/文案全写 0）
			m.sendBuff(e, b, 0, 0)          // DurMs 给 0：收尾帧不需要总长
			*b = buffSlot{}
			due = true
			if m.au != nil {
				m.au.Ev("buff_end", ch.Name, map[string]any{"src": src, "kind": int(kind), "map": m.Key})
			}
			NoticeSink(e.sink, dataspec.BuffKindName(kind)+" 加成结束", NoticeToast, 4)
		}
		if !due {
			continue
		}
		e.recalc(m)
		if e.HP > e.MaxHP {
			e.HP = e.MaxHP // 增益掉上限的通用兜底（当前 buff 不动 HP 上限，留着防以后加 HP 型增益）
		}
		if e.sink != nil {
			e.sink.Send(gen.MsgCharInfo, enc(e.charInfoMsg()))
			e.sink.Send(gen.MsgSelfUpdate, enc(e.selfUpdate(0)))
		}
	}
	_ = t
}
