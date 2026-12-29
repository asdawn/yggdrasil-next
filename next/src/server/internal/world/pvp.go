// pvp.go — P6 B6 最小 PK（决策 D6=A）：三问三答，全部读 config.toml [pk] / [death_penalty]。
//
//	能不能打 → 图裁决（安全区否、是否 open_pvp）+ 等级窗 + 同队保护；
//	打了涨多少 → 命中 +pk_value_hit、击杀 +pk_value_kill，过 red_threshold 即红名；
//	代价是什么 → 死亡扣经验按白/红分档，红名另有概率爆 1 件**非强化**装备，红名靠时间洗白。
//
// 刻意不做的：黑名（深红爆强化装）、公会、竞技场、复仇标记——留字段与注释，公测再补。
package world

import (
	"strconv"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/gen"
)

// pkValueCap PK 值上限（uint16 下发 + 洗白耗时可预期；再高只是数字，不改变行为）。
const pkValueCap = 6000

// isRed PK 值是否已到红名档。表未开 PK 时永远白名——红名同时是"惩罚档位"的开关，
// 关玩法的那一侧不能留下一个"看不见的原因"在多扣经验。
func (ch *CharData) isRed(snap *dataspec.Snapshot) bool {
	if ch == nil || snap == nil {
		return false
	}
	p := snap.Config.Pk
	return p.Enabled && ch.Pk >= p.RedThreshold
}

// pvpRule 能否对 vic 出手。返回 "" = 允许；否则= err34 的人话原因（直接进 error 帧与聊天红字）。
// 顺序即优先级：先"玩法开没开"，再"这块地让不让打"，最后才是"你俩配不配打"——
// 玩家看到的第一个理由必须是他能行动的那个（换图 / 等升级），不是服务端配置。
func (m *Map) pvpRule(att, vic *Entity) string {
	if att == nil || vic == nil || att == vic {
		return "" // 自己不打自己：静默（客户端点自己本就不该发指令）
	}
	if vic.Kind != KindPlayer || vic.char == nil || vic.Dead {
		return "目标不可攻击"
	}
	if vic.suspEnd != 0 {
		return "目标已下线" // 挂起实体（sink 已是 noop）不该还能被击杀——真出现就是泄漏
	}
	snap := m.spec.Get()
	p := snap.Config.Pk
	if !p.Enabled {
		return "本服未开放玩家间战斗"
	}
	if m.isSafeTown() {
		return "安全区内禁止 PK（王都/分镇免战）"
	}
	mp := snap.MapByKey(m.Key)
	open := mp != nil && mp.OpenPv
	if !open && p.LevelWindow > 0 { // 开放 PK 图（wasteland）无等级窗：进图即认账
		d := att.Level - vic.Level
		if d > p.LevelWindow || -d > p.LevelWindow {
			return "等级差超过 " + strconv.Itoa(p.LevelWindow) + " 级，非开放 PK 图不能动手"
		}
	}
	if m.mgr != nil {
		if pid := m.mgr.PartyIDOf(att.Name); pid != 0 && pid == m.mgr.PartyIDOf(vic.Name) {
			return "不能攻击队友"
		}
	}
	return ""
}

// pvpDeny 拒绝回执：err34 + 聊天灰字。为什么两处都发——error 帧给"为什么没伤害"的
// 机器口径（测试锚/日志），聊天行给正在连点的人看的即时反馈（横幅会被下一帧盖掉）。
func (m *Map) pvpDeny(e *Entity, reason string) {
	e.sink.Send(gen.MsgError, enc(&gen.Error{Code: gen.ErrPvpDenied, Message: reason}))
	e.sink.Send(gen.MsgChatPack, enc(&gen.ChatPack{Channel: 1, SrcEid: e.EID, SrcName: "SYS", Text: reason}))
}

// addPk 涨 PK 值并在**跨过红名线**时广播。命中就调、击杀也调，所以阈值判定只能放这里，
// 不能放调用方——两处各写一份，迟早一处升红一处不升。
func (m *Map) addPk(e *Entity, n int) {
	if e.char == nil || n <= 0 {
		return
	}
	snap := m.spec.Get()
	p := snap.Config.Pk
	if !p.Enabled {
		return
	}
	was := e.char.isRed(snap)
	e.char.Pk += n
	if e.char.Pk > pkValueCap {
		e.char.Pk = pkValueCap
	}
	e.char.pkLastTick = int64(m.tickNo.Load())
	e.char.pkInit = true
	e.char.Dirty = true
	e.sink.Send(gen.MsgSelfUpdate, enc(e.selfUpdate(0)))
	if !was && e.char.isRed(snap) {
		m.announce(e, "你已红名：击杀玩家可能掉落装备，且死亡惩罚加重",
			"已红名：击杀玩家可能掉落装备，且死亡惩罚加重")
		m.sendPkState(e, snap)
	}
}

// setPk GM/客服口径：**绝对值**设定 PK 值（addPk 只能加，误红申诉与红名验收都得能定向造出来）。
// 仍复用 addPk 的收尾——跨线广播走同一段代码，否则"GM 拉红名"时周围人颜色不动，
// 恰好把最需要验的链路（pk_state 目击广播）留在了测试覆盖之外。返回设定后是否红名。
func (m *Map) setPk(e *Entity, n int) bool {
	if e.char == nil {
		return false
	}
	if n < 0 {
		n = 0
	}
	if n > pkValueCap {
		n = pkValueCap
	}
	snap := m.spec.Get()
	was := e.char.isRed(snap)
	e.char.Pk = n
	e.char.pkLastTick = int64(m.tickNo.Load())
	e.char.pkInit = true
	e.char.Dirty = true
	e.sink.Send(gen.MsgSelfUpdate, enc(e.selfUpdate(0)))
	if was != e.char.isRed(snap) {
		if e.char.isRed(snap) {
			m.announce(e, "你已红名：击杀玩家可能掉落装备，且死亡惩罚加重",
				"已红名：击杀玩家可能掉落装备，且死亡惩罚加重")
		} else {
			m.announce(e, "红名已消退：你恢复白名", "红名已消退（恢复白名）")
		}
		m.sendPkState(e, snap)
	}
	return e.char.isRed(snap)
}

// sendPkState 把红名状态发给 e 视野内所有玩家（含自己）。幂等：同值重发只是客户端重设一次颜色。
func (m *Map) sendPkState(e *Entity, snap *dataspec.Snapshot) {
	body := enc(&gen.PkState{Eid: e.EID, Red: u8b(e.char.isRed(snap)), Pk: uint16(e.char.Pk)})
	seen := map[uint32]bool{}
	m.forEachVisible(e, func(o *Entity) {
		if o.sink == nil || seen[o.EID] {
			return
		}
		seen[o.EID] = true
		o.sink.Send(gen.MsgPkState, body)
	})
}

// announce 同一件事发两套措辞：当事人收 selfText（"你…"），围观者收 e.Name + othersText。
// 为什么不能一条文案发全场——B6 第一张取证图里，击杀者 Hero6 的聊天栏出现了
// "你被 Hero6 击败，损失经验 837"：broadcastSystem 把当事人视角的原文推给了视野内每个人，
// 于是每个围观者都读到一句假的自我陈述。谁打了谁是公共信息，损失多少是私人账目。
func (m *Map) announce(e *Entity, selfText, othersText string) {
	self := enc(&gen.ChatPack{Channel: 1, SrcEid: e.EID, SrcName: "SYS", Text: selfText})
	others := enc(&gen.ChatPack{Channel: 1, SrcEid: e.EID, SrcName: "SYS", Text: e.Name + " " + othersText})
	seen := map[uint32]bool{}
	m.forEachVisible(e, func(o *Entity) {
		if o.sink == nil || seen[o.EID] {
			return
		}
		seen[o.EID] = true
		if o.EID == e.EID {
			o.sink.Send(gen.MsgChatPack, self)
		} else {
			o.sink.Send(gen.MsgChatPack, others)
		}
	})
}

// pkDecayTick 洗白计时：每 decay_s 无 PK 行为 -1。
// 放在 actor 帧内遍历（在线人数 ≤ 图上限，几十次比较而已），不另起 goroutine——
// 起线程就要给 char 加锁，为一个每分钟一次的减法不值。
func (m *Map) pkDecayTick(t int64) {
	snap := m.spec.Get()
	p := snap.Config.Pk
	if !p.Enabled || p.DecayS <= 0 {
		return
	}
	per := int64(p.DecayS) * int64(hz(m))
	for _, e := range m.entitiesSnapshot() {
		if e.Kind != KindPlayer || e.char == nil || e.char.Pk <= 0 {
			continue
		}
		if !e.char.pkInit { // 重连/接管的老档：从当前 tick 起算，别一进图就连扣
			e.char.pkLastTick = t
			e.char.pkInit = true
			continue
		}
		if t-e.char.pkLastTick < per {
			continue
		}
		was := e.char.isRed(snap)
		e.char.pkLastTick = t
		e.char.Pk--
		e.char.Dirty = true
		e.sink.Send(gen.MsgSelfUpdate, enc(e.selfUpdate(0)))
		if was && !e.char.isRed(snap) {
			m.announce(e, "红名已消退：你恢复白名", "红名已消退（恢复白名）")
			m.sendPkState(e, snap)
		}
	}
}

// playerDeath 玩家死亡结算（B6 起惩罚读表，不再硬编码 2%）。
// killer==victim 或 killer 为怪/nil 时按白名档处理——"被谁杀"只影响涨不涨 PK 值，不影响要不要罚。
func (m *Map) playerDeath(v, k *Entity) {
	snap := m.spec.Get()
	cfg := snap.Config
	ch := v.char
	ch.Deaths++
	red := ch.isRed(snap)
	rate := cfg.Death.White
	if red {
		rate = cfg.Death.Red
	}
	loss := int64(float64(ch.nextExp) * rate)
	if loss < 1 {
		loss = 1
	}
	if ch.Exp >= loss {
		ch.Exp -= loss
	} else {
		ch.Exp = 0
	}
	ch.Dirty = true
	v.fighting = false
	v.Dir = 8

	killerName := ""
	if k != nil && k != v && k.Kind == KindPlayer && k.char != nil {
		killerName = k.Name
		k.char.PkKills++
		m.addPk(k, cfg.Pk.PkValueKill)
		if cfg.Pk.RedOnKill && !k.char.isRed(snap) { // 一刀即红：直接顶到阈值（表口径，非代码加码）
			k.char.Pk = cfg.Pk.RedThreshold
			m.announce(k, "你已红名：击杀玩家可能掉落装备，且死亡惩罚加重",
				"已红名：击杀玩家可能掉落装备，且死亡惩罚加重")
			m.sendPkState(k, snap)
			k.sink.Send(gen.MsgSelfUpdate, enc(k.selfUpdate(0)))
		}
		m.announce(k, "你击败了 "+v.Name+"（对方损失经验 "+strconv.FormatInt(loss, 10)+"）",
			"击败了 "+v.Name)
	} else {
		killerName = "怪物"
	}
	m.announce(v, "你被 "+killerName+" 击败，损失经验 "+strconv.FormatInt(loss, 10),
		"被 "+killerName+" 击败")
	if red {
		if dropped := m.dropEquipForKill(v, k); dropped > 0 {
			m.announce(v, "红名惩罚：掉落 "+strconv.Itoa(dropped)+" 件装备",
				"红名惩罚掉落了 "+strconv.Itoa(dropped)+" 件装备")
		}
	}
	v.sink.Send(gen.MsgSelfUpdate, enc(v.selfUpdate(0)))
	if m.au != nil {
		m.au.Ev("pvp_death", v.Name, map[string]any{
			"killer": killerName, "pk": ch.Pk, "red": red, "exp_loss": loss,
		})
	}
}

// dropEquipForKill 红名被杀的概率爆装：只爆**非强化**（plus==0）装备，黑名才爆强化装（本批未做）。
// 取一件即止——MU 原版一次爆多件，但内测阶段"掉一件"已足够让红名有代价，
// 而多件掉落会把地上捡拾的经济噪声放大，B8 压测再评估。
func (m *Map) dropEquipForKill(v, k *Entity) int {
	cfg := m.spec.Get().Config
	if cfg.Pk.RedDropChance <= 0 || m.rng.Intn(100) >= cfg.Pk.RedDropChance {
		return 0
	}
	var keys []int
	for slot, bs := range v.char.Equip {
		if bs.Item > 0 && bs.Plus == 0 {
			keys = append(keys, slot)
		}
	}
	if len(keys) == 0 {
		return 0 // 全强化装：本批不爆强化（黑名档才解锁），宁可不掉也不越档
	}
	// map 遍历无序，按槽号定序后再掷骰——同种子同局面必须掉同一件，否则 B8 回归无法复现
	for i := len(keys) - 1; i > 0; i-- {
		j := m.rng.Intn(i + 1)
		keys[i], keys[j] = keys[j], keys[i]
	}
	pick := keys[0]
	bs := v.char.Equip[pick]
	delete(v.char.Equip, pick)
	v.char.Dirty = true
	v.recalc(m)
	m.spawnDrop(v.X, v.Y, bs.Item, bs.Plus, bs.Dur, 1, nil)
	// 装备少了一件：别人看纸娃娃（equip_sync），自己看面板（char_info）——
	// 只发一条的话要么队友身上还挂着那件甲，要么本人防御掉了却不知道。
	m.broadcastEquip(v)
	v.sink.Send(gen.MsgCharInfo, enc(v.charInfoMsg()))
	return 1
}
