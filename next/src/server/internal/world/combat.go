// combat.go — 结算管线（设定 15 §1 简化竖切版；命中=15 §1.1 结构，伤害=01 §2 定稿式）。
package world

import (
	"math"
	"strconv"
	"strings"
	"time"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/gen"
)

// damage flags（与 proto.toml damage_event 注释一致）
const (
	DFMiss      = 1
	DFCrit      = 2
	DFSkill     = 4
	DFVictimDie = 8
	DFSrcPlayer = 16
)

const (
	cdAutoTick = int64(6) // 平A 兜底档（P5 起正常走 char.atkDelay，仅无面板数据时用）
	// P6 B6-2：旧 `cdSkillTick = 10`（技能全局 500ms）已删——节奏改由
	// classes.toml 每技能 delay_ms/cd_ms 决定，缺省回落 [skill].default_cd_ms=500ms（等价旧档）。
	cdMobMelee  = int64(10)
	cdMobRanged = int64(16)
	cdMobBoss   = int64(12)
)

// autoSwingTicks P5：玩家平A 出手间隔（tick）= recalc 由面板 AS 换算的 atkDelay。
func (e *Entity) autoSwingTicks() int64 {
	if e.char != nil && e.char.atkDelay > 0 {
		return e.char.atkDelay
	}
	return cdAutoTick
}

// mobAtkDelay P5：monsters.toml atk_delay 优先（逐怪定档）；0=按 AI 档位回退旧三档常量。
func mobAtkDelay(spec *dataspec.Monster) int64 {
	if spec.AtkDelay > 0 {
		return int64(spec.AtkDelay)
	}
	switch spec.AI {
	case "ranged", "magic":
		return cdMobRanged
	}
	if spec.Boss {
		return cdMobBoss
	}
	return cdMobMelee
}

// combatTick 每 tick：弹道结算 + 玩家智能战斗 + 怪物对目标出手。
func (m *Map) combatTick(t int64) {
	m.processPending(t)
	ents := m.entitiesSnapshot()
	for _, e := range ents {
		if e.Dead {
			continue
		}
		switch e.Kind {
		case KindPlayer:
			if !e.fighting {
				continue
			}
			tgt := m.pickFightTarget(e, ents)
			if tgt == nil {
				continue
			}
			e.Dir = octantTo(tgt.X-e.X, tgt.Y-e.Y)
			if dist(e, tgt) <= reachOf(e) && t >= e.atkReady {
				e.atkReady = t + e.autoSwingTicks()
				m.applyHit(e, tgt, 1.0, 0, t)
			}
		case KindMonster:
			if e.mob.target == 0 || t < e.atkReady {
				continue
			}
			tgt := m.entities[e.mob.target]
			if tgt == nil || tgt.Dead {
				e.mob.target = 0
				continue
			}
			if dist(e, tgt) <= reachOf(e) {
				e.Dir = octantTo(tgt.X-e.X, tgt.Y-e.Y)
				e.atkReady = t + mobAtkDelay(e.mob.spec)
				switch e.mob.spec.AI {
				case "ranged", "magic", "fixed": // C2-4：远程/魔法走真弹道（0.4s 飞行，走位可躲；穿墙魔法本就不查阻挡）
					m.pending = append(m.pending, pendingHit{at: t + int64(hz(m))*2/5, src: e, dst: tgt, mult: 1.0})
				default:
					m.applyHit(e, tgt, 1.0, 0, t)
				}
			}
		}
	}
}

func (m *Map) pickFightTarget(e *Entity, ents []*Entity) *Entity {
	if e.fightTgt != 0 {
		if t := m.entities[e.fightTgt]; t != nil && !t.Dead && m.targetable(e, t) {
			if dist(e, t) <= reachOf(e)+2.5 {
				return t
			}
			// 目标过远：走位靠近（P5：同受阻挡裁决，墙挡则贴墙滑或停；C2-3：吃减速）
			e.Dir = octantTo(t.X-e.X, t.Y-e.Y)
			if e.Dir < 8 {
				spd := e.curSpeed(time.Now().UnixMilli())
				m.tryStep(e, dirDX[e.Dir]*spd/hz(m), dirDY[e.Dir]*spd/hz(m))
			}
			return nil
		}
		e.fightTgt = 0
	}
	var best *Entity
	bd := math.MaxFloat64
	for _, o := range ents {
		if !m.targetable(e, o) || o.Dead {
			continue
		}
		if d := dist(e, o); d <= reachOf(e) && d < bd {
			bd, best = d, o
		}
	}
	return best
}

// targetable 智能战斗（act=1 未指定/指定目标失效后的自动索敌）能锁谁。
// 口径：怪永远可锁；玩家只在 PK 裁决通过时可锁——**自动索敌不会误伤路人**这条
// 必须由服务端保证，否则安全区里挂机=红名制造机。
func (m *Map) targetable(e, o *Entity) bool {
	if o == e {
		return false
	}
	switch o.Kind {
	case KindMonster:
		return true
	case KindPlayer:
		return m.pvpRule(e, o) == ""
	}
	return false
}

// castSkill 技能释放（act=2；槽位 1..len(class.skill)）。
func (m *Map) castSkill(e *Entity, slot uint8, targetEID uint32) {
	if e.spec == nil || slot == 0 || int(slot) > len(e.spec.Skills) {
		e.sink.Send(gen.MsgError, enc(&gen.Error{Code: 5, Message: "bad skill slot"}))
		return
	}
	sk := e.spec.Skills[slot-1]
	// P1 技能书闸门：槽1职业自带；2~4 需读书（char_info.skills 位图）
	if e.char != nil && e.char.Skills&(1<<(slot-1)) == 0 {
		e.sink.Send(gen.MsgError, enc(&gen.Error{Code: ErrSkillNotLearned, Message: "技能未学习，需技能书"}))
		return
	}
	t := int64(m.tickNo.Load())
	now := time.Now().UnixMilli()
	cdMs, delayMs := m.skillTimingMs(e, sk)
	// 两道闸：公共硬直（e.cast，跨槽生效）与本槽 CD（e.cdSlotUntil）。
	// 被挡必须出声（err35 + 重推该槽剩余）：静默丢帧的表现就是"CD 转了没伤害"。
	if t < e.cast {
		m.syncSkillCd(e) // 公共硬直挡的是"所有槽"，重推一遍真冷却让遮罩对齐
		e.sink.Send(gen.MsgError, enc(&gen.Error{
			Code:    gen.ErrSkillCool,
			Message: skillBlockedText(slot, (e.cast-t)*m.msPerTick(), true)}))
		return
	}
	if until := e.cdUntil(slot); until > now {
		m.sendSkillCd(e, slot, cdMs, int(until-now))
		e.sink.Send(gen.MsgError, enc(&gen.Error{
			Code: gen.ErrSkillCool, Message: skillBlockedText(slot, until-now, false)}))
		return
	}
	if e.MP < sk.MP {
		e.sink.Send(gen.MsgError, enc(&gen.Error{Code: 6, Message: "not enough MP"}))
		return
	}
	// C2-3：自身技（战吼/血怒/风之步一类：hits=0 且 mult=0）不要求有敌方目标——
	// 老路径"附近没怪 pickFightTarget 空转直接 return"：城里按增益键=静默哑火。
	selfSkill := sk.Hits == 0 && sk.Mult == 0
	tgt := m.entities[targetEID]
	if tgt != nil && tgt.Kind == KindPlayer {
		// P6 B6：点名打人要先过裁决。拒绝要有回执——静默丢帧的表现是"技能 CD 转了但没伤害"，
		// 玩家只会认为服务器吞了技能。
		if reason := m.pvpRule(e, tgt); reason != "" {
			m.pvpDeny(e, reason)
			return
		}
	} else if tgt != nil && (tgt.Kind != KindMonster || tgt.Dead) {
		tgt = nil // NPC/掉落不可伤
	}
	if tgt == nil && !selfSkill {
		tgt = m.pickFightTarget(e, m.entitiesSnapshot())
		if tgt == nil {
			return
		}
	}
	// C2-3：突进放在射程闸**前**（跃斩/风之步本就是拉距/脱身手段，闸后放等于永远用不上）。
	if sk.MoveTilesExtra > 0 {
		if tgt != nil {
			m.dashToward(e, tgt, sk.MoveTilesExtra)
		} else {
			m.dashDir(e, sk.MoveTilesExtra)
		}
	}
	if tgt != nil && dist(e, tgt) > reachOf(e)+1 {
		e.Dir = octantTo(tgt.X-e.X, tgt.Y-e.Y)
		return
	}
	e.MP -= sk.MP
	// P6 B6-2：逐技能节奏替掉全局 cdSkillTick。e.cast 是公共硬直终点（跨槽+挡平A），
	// cdSlotUntil 只挡这一槽。atkReady **只往后推**——以前 `e.atkReady = e.cast` 会把
	// 已在冷却中的平A 拉回更早的时点（等于用技能重置普攻），现在 delay=0 的瞬发技完全不碰普攻节奏。
	delayTicks := m.spec.Get().Config.Ticks(delayMs)
	e.cast = t + delayTicks
	if e.cast > e.atkReady {
		e.atkReady = e.cast
	}
	e.setCdUntil(slot, now+int64(cdMs))
	m.sendSkillCd(e, slot, cdMs, cdMs)
	if tgt != nil {
		e.Dir = octantTo(tgt.X-e.X, tgt.Y-e.Y)
	}

	// C2-3：tier-4 行为落地（此前表里只有文案没有裁决）：无敌窗 + 自身攻增益。
	if sk.InvulnSExtra > 0 {
		e.invulnUntil = now + int64(sk.InvulnSExtra*1000)
	}
	if sk.BuffAttackPctExtra > 0 && e.char != nil {
		m.applySkillBuff(e, slot, sk, now)
	}
	if tgt == nil { // 纯自身技：到此收工（别拿 nil 进 shapeVictims）
		e.sink.Send(gen.MsgSelfUpdate, enc(e.selfUpdate(0)))
		return
	}

	victims := m.shapeVictims(e, sk, tgt)
	// P3 表现层：AoE 先铺 area 指示；远程职业点/线技能走弹道（伤害延后 flight 拍结算）。
	if sk.Shape == "circle" || sk.Shape == "sector8" {
		m.broadcastSkillArea(e, tgt, sk, slot)
	}
	rangedClass := e.spec.Key == "mage" || e.spec.Key == "archer"
	single := sk.Shape == "point" || sk.Shape == "line" || sk.Shape == ""
	for i := 0; i < sk.Hits && len(victims) > 0; i++ {
		v := victims[i%len(victims)]
		if v.Dead {
			continue
		}
		if rangedClass && single && i == 0 {
			d := dist(e, v)
			flightMS := int64(d * 83) // ≈83ms/格（飞行视觉时长）
			ticks := flightMS/50 + 1
			m.broadcastToVisible(e, gen.MsgProjectileEvent, enc(&gen.ProjectileEvent{
				Src: e.EID, Dst: v.EID,
				Model:  uint16(e.spec.ID*100 + int(slot)), // 客户端贴图选择：职业×100+槽
				Skill:  slot,
				Flight: uint16(min(int(flightMS), 60000)),
			}))
			m.pending = append(m.pending, pendingHit{at: t + ticks, src: e, dst: v, mult: sk.Mult, slot: slot, slowPct: sk.SlowPctExtra})
			continue
		}
		m.applyHit(e, v, sk.Mult, slot, t)
		applySlow(v, sk, now) // C2-3：冰陨减速（近战路径；弹道路径在 processPending 里补）
	}
	e.sink.Send(gen.MsgSelfUpdate, enc(e.selfUpdate(0)))
}

// slowDurMS C2-3：冰陨减速持续多久。表里只有 slow_pct_extra 没有时长列——首发全档 4s [新设]，
// 与该技能 12s CD 同档："三分之一的窗口被减速"才配得上控制技最长 CD。
const slowDurMS = 4000

// applySlow 命中目标挂减速（怪与玩家同一口径；curSpeed 读到即算，到期自然恢复）。
func applySlow(v *Entity, sk dataspec.Skill, nowMs int64) {
	if sk.SlowPctExtra <= 0 || v == nil || v.Dead {
		return
	}
	setSlow(v, sk.SlowPctExtra, slowDurMS, nowMs)
}

// dashToward C2-3：朝目标突进（半步递进，撞墙/贴脸即停——不穿阻挡、不越过目标）。
func (m *Map) dashToward(e, tgt *Entity, tiles int) {
	for i := 0; i < tiles*2; i++ {
		if dist(e, tgt) <= 1.0 {
			return
		}
		d := octantTo(tgt.X-e.X, tgt.Y-e.Y)
		if d >= 8 || !m.dashStep(e, d) {
			return
		}
	}
}

// dashDir C2-3：朝当前面向突进（风之步无目标时的脱身位移）。
func (m *Map) dashDir(e *Entity, tiles int) {
	if e.Dir >= 8 {
		return
	}
	for i := 0; i < tiles*2; i++ {
		if !m.dashStep(e, e.Dir) {
			return
		}
	}
}

func (m *Map) dashStep(e *Entity, d uint8) bool {
	nx, ny := e.X+dirDX[d]*0.5, e.Y+dirDY[d]*0.5
	if !m.walkable(nx, ny) {
		return false
	}
	e.X, e.Y = nx, ny
	return true
}

// applySkillBuff C2-3：技能自身增益（战吼/血怒）。pct 按施放时面板攻均值折算成**加算点数**——
// 增益通道刻意只有加算（见 char.go recalc 注释），乘区一上玩家就口算不清了。
// src 用 0xF000+槽 的保留段（buffSlot.src 口径：物品 id；高位段留给技能来源，客户端据此显示技能名）。
func (m *Map) applySkillBuff(e *Entity, slot uint8, sk dataspec.Skill, nowMs int64) {
	ch := e.char
	rule := m.spec.Get().Config.Buff
	durS := sk.BuffDurationSExtra
	if rule.MaxDurS > 0 && durS > rule.MaxDurS {
		durS = rule.MaxDurS
	}
	val := (ch.atkMin + ch.atkMax) / 2 * sk.BuffAttackPctExtra / 100
	if val < 1 {
		val = 1
	}
	src := uint16(0xF000) + uint16(slot)
	b := buffSlot{kind: dataspec.BuffAtk, src: src, val: val, untilMs: nowMs + int64(durS)*1000}
	if i := ch.buffAt(src); i >= 0 { // 同源刷新不叠层（与药水同一纪律）
		ch.buffs[i] = b
	} else {
		placed := false
		n := 0
		for i := range ch.buffs {
			cur := &ch.buffs[i]
			if cur.kind == 0 || cur.untilMs <= nowMs {
				*cur = b
				placed = true
				break
			}
			n++
		}
		if !placed {
			if n >= rule.MaxSlots {
				// MP/CD 已付，施放本身不回滚——但必须出声，静默丢 buff=玩家读成"技能是摆设"
				NoticeSink(e.sink, "增益位已满，"+sk.Key+"的加成没上", NoticeToast, 4)
			}
			return
		}
	}
	e.recalc(m)
	m.sendBuff(e, &b, int64(durS)*1000, int64(durS)*1000)
	e.sink.Send(gen.MsgCharInfo, enc(e.charInfoMsg()))
}

// pendingHit 弹道延迟结算条目（仅 actor 线程读写，无需加锁）。
type pendingHit struct {
	at   int64
	src  *Entity
	dst  *Entity
	mult float64
	slot uint8

	slowPct int // C2-3：冰陨弹道版——命中时挂减速（近战路径在 castSkill 里直接挂）
}

// processPending 每 tick 消化到期弹道。目标已死/超距（含怪被拉走）= 落空不结算。
func (m *Map) processPending(t int64) {
	if len(m.pending) == 0 {
		return
	}
	keep := m.pending[:0]
	for _, p := range m.pending {
		if t < p.at {
			keep = append(keep, p)
			continue
		}
		if p.src.Dead || p.dst.Dead {
			continue
		}
		if dist(p.src, p.dst) > reachOf(p.src)+4 {
			continue
		}
		m.applyHit(p.src, p.dst, p.mult, p.slot, t)
		if p.slowPct > 0 {
			setSlow(p.dst, p.slowPct, slowDurMS, time.Now().UnixMilli())
		}
	}
	m.pending = keep
}

// broadcastToVisible 发给 e 视野内全部玩家（含 e 自己）。
func (m *Map) broadcastToVisible(e *Entity, msgID uint16, body []byte) {
	seen := map[uint32]bool{}
	m.forEachVisible(e, func(o *Entity) {
		if o.sink == nil || seen[o.EID] {
			return
		}
		seen[o.EID] = true
		o.sink.Send(msgID, body)
	})
}

// broadcastSkillArea AoE 指示帧：circle kind=1，sector8 kind=2；半径缺省 2/3 格，1/4 格量化。
func (m *Map) broadcastSkillArea(e, center *Entity, sk dataspec.Skill, slot uint8) {
	kind := byte(1)
	r := float64(sk.Radius)
	if sk.Shape == "sector8" {
		kind = 2
		if r <= 0 {
			r = 3
		}
	} else if r <= 0 {
		r = 2
	}
	body := enc(&gen.SkillArea{
		Src: e.EID, Skill: slot, X: quant(center.X), Y: quant(center.Y),
		Radius: quant(r), Kind: kind,
	})
	m.broadcastToVisible(e, gen.MsgSkillArea, body)
}

// shapeVictims point/line=单体；circle=目标周围 radius（缺省 2）；sector8=目标周围 3 格随机 hits 个。
func (m *Map) shapeVictims(e *Entity, sk dataspec.Skill, center *Entity) []*Entity {
	ents := m.entitiesSnapshot()
	// P6 B6：AoE 会顺带打到人——这正是"站在人群里放旋风扫"该有代价，但只在裁决通过的图上成立。
	// 单体技能（point/line）不受这里影响：目标已在 castSkill 点名裁决过。
	hitPeople := m.spec.Get().Config.Pk.Enabled
	if sk.Shape == "circle" {
		r := float64(sk.Radius)
		if r <= 0 {
			r = 2
		}
		var out []*Entity
		for _, o := range ents {
			if o.Dead || math.Hypot(o.X-center.X, o.Y-center.Y) > r {
				continue
			}
			if o.Kind == KindMonster || (hitPeople && m.pvpRule(e, o) == "") {
				out = append(out, o)
			}
		}
		if len(out) == 0 {
			out = []*Entity{center}
		}
		return out
	}
	if sk.Shape == "sector8" {
		var pool []*Entity
		for _, o := range ents {
			if o.Dead || math.Hypot(o.X-center.X, o.Y-center.Y) > 3 {
				continue
			}
			if o.Kind == KindMonster || (hitPeople && m.pvpRule(e, o) == "") {
				pool = append(pool, o)
			}
		}
		if len(pool) == 0 {
			pool = []*Entity{center}
		}
		// 随机洗牌取前 hits 个
		for i := len(pool) - 1; i > 0; i-- {
			j := m.rng.Intn(i + 1)
			pool[i], pool[j] = pool[j], pool[i]
		}
		if len(pool) > sk.Hits {
			pool = pool[:sk.Hits]
		}
		return pool
	}
	return []*Entity{center}
}

// applyHit 一次攻防结算。
func (m *Map) applyHit(src, dst *Entity, mult float64, slot uint8, t int64) {
	flags := byte(0)
	if src.Kind == KindPlayer {
		flags |= DFSrcPlayer
	}
	if slot > 0 {
		flags |= DFSkill
	}
	// C2-3：无敌窗（风之步 invuln_s_extra）——一律 miss 旗飘字，不磨耐久不涨 PK：
	// "打到了但 0 伤害"和"根本没打中"在玩家眼里必须是同一件事的两种反馈，这里选后者。
	if dst.invulnUntil > time.Now().UnixMilli() {
		m.broadcastDamage(src, dst, 0, flags|DFMiss, slot)
		return
	}
	if !m.rollHit(src, dst) {
		m.broadcastDamage(src, dst, 0, flags|DFMiss, slot)
		return
	}
	dmg := m.rollDamage(src, dst, mult)
	// P6 B6-3 耐久：命中即磨损（miss 已在上面返回），且放在死亡早返回**之前**——
	// 补刀那一挥同样费武器，否则磨损会被系统性低估成"只砍活怪"。
	if src.Kind == KindPlayer {
		m.wearWeaponHit(src)
	}
	if dst.Kind == KindPlayer {
		m.wearArmorHit(dst)
	}
	if src.Kind == KindPlayer && m.rollCrit(src) {
		// 必杀 ×2（Lua 表优先；档位待 04 号 §3 平移）
		dmg *= 2
		flags |= DFCrit
	}
	// P6 B6-5：翅膀伤害吸收放在 crit 之后、扣血之前——攻击方的暴击/技能倍率先算完，
	// 防方那一层"减伤"才是独立乘法（顺序反过来会让暴击吃掉吸收的边际）。
	// 地板 1 点：0 伤害会被客户端读成"没打中"（无飘字），也会让仇恨链断掉。
	if dc := dst.char; dc != nil && dc.absorb > 0 && dmg > 1 {
		a := dc.absorb
		if a > 80 {
			a = 80
		}
		dmg = dmg * (100 - a) / 100
		if dmg < 1 {
			dmg = 1
		}
	}
	dst.HP -= dmg
	dst.lastHit = src.EID
	if dst.Kind == KindMonster {
		dst.hitCD = t
		// P6 B6-6：世界 Boss 记伤害账（伤害榜 = 发盒与分经验的唯一依据）。
		// 只对 world_boss 开账：一张图几十只怪每只一本账没人读，纯烧内存。
		if dst.mob.spec.WorldBoss && src.Kind == KindPlayer {
			dst.mob.recordDamage(src.EID, dmg)
		}
		m.checkMobPhase(dst) // C2-4：阶段切换与掉血同拍
	}
	// P6 B6：命中玩家即涨 PK 值（不是只有补刀才涨）。否则"人人补最后一刀"能把红名
	// 分摊成没人红名，而受害者体验是"被一群人打死且没人担责"。
	if src.Kind == KindPlayer && dst.Kind == KindPlayer {
		m.addPk(src, m.spec.Get().Config.Pk.PkValueHit)
	}
	if dst.HP <= 0 {
		dst.HP = 0
		flags |= DFVictimDie
		m.broadcastDamage(src, dst, uint16(min(dmg, 65535)), flags, slot)
		m.killEntity(dst, src)
		return
	}
	m.broadcastDamage(src, dst, uint16(min(dmg, 65535)), flags, slot)
}

// lua 取当前 combat 表（nil=用下方 Go 内置式；每 tick 现取，热载即时生效）。
func (m *Map) lua() *luaCombat { return luaOf(m) }

// rollHit 命中判定（设定 15 §1.1 结构）：SR vs block。Lua 表优先，失败/缺表回退 Go。
// 玩家→玩家另走 §1.2（见 rollHitPvP）：怪式在同等段只给 (sr−block)/sr ≈ 5% 命中，
// B6 取证实测 60 挥 5 中——"能打人"变成"打得着才怪"，所以 PvP 必须换式。
func (m *Map) rollHit(src, dst *Entity) bool {
	if src.Kind == KindPlayer && dst.Kind == KindPlayer {
		return m.rollHitPvP(src, dst)
	}
	var sr, block int
	if src.Kind == KindPlayer {
		sr = src.char.hitSR
		if dst.Kind == KindPlayer {
			block = dst.char.block // P6 B6：打人用对方面板格挡，不是"等级×4"那条怪用近似
		} else {
			block = dst.mob.spec.Level * 4 // [暂定] 怪格挡 = 4×等级
		}
	} else {
		sr = src.mob.spec.ML*20 + src.mob.spec.Level
		block = dst.char.block
	}
	if lc := m.lua(); lc != nil {
		if hit, ok := lc.rollHitLua(sr, block, m.rng.Float64()); ok {
			return hit
		}
	}
	if sr <= 0 {
		sr = 1
	}
	if sr < block {
		// 全 miss 分支保底（15 §1.1）。玩家→玩家另走 rollHitPvP，不到这里。
		// 怪→玩家的保底按"等级差"分级抬，不能一刀切：block=等级×5+敏×1.5 涨得比怪命中
		// sr=ML×20+等级 快得多（Lv150 号 block≈780，草原怪 sr 只有几十 → 5% 保底＝满屏 MISS、
		// 怪完全摸不到人，正是试玩反馈"怪物不攻击／一直 miss"的根因）。但直接抬到 30% 会把
		// "玩家比怪低／同级"的正常练级段一起砸高命中，把 Lv1 新手秒在草原（p2e2e 实测死亡）。
		// 故只在玩家明显越级压怪（gap>0：越级刷图、后期满格挡）时按级差逐步还手、封顶 30；
		// 玩家不高于怪时维持 5%，新手与正常练级节奏一点不动。
		floor := 5
		if src.Kind == KindMonster && dst.Kind == KindPlayer {
			if gap := dst.Level - src.mob.spec.Level; gap > 0 {
				floor = 5 + gap
				if floor > 30 {
					floor = 30
				}
			}
		}
		// 玩家→怪：怪格挡=等级×4，玩家命中通常远高于此，几乎不触底，维持 5%。
		return m.rng.Intn(100) < floor
	}
	return m.rng.Intn(sr) >= block
}

// pvpRate 设定/15 §1.2 的职业系数：atk=true 出 iAttackRate=(Lv+MLv)*3+DEX×f，
// atk=false 出 iDefenseRate=(Lv+MLv)*2+DEX÷d。本服无大师级（MLv 恒 0），只有剑/法/弓三档，
// 其余职业（含怪）按剑士档兜底——表里没有的行不该悄悄变成"必中"。
func pvpRate(e *Entity, atk bool) int {
	lv := e.Level
	if lv < 1 {
		lv = 1
	}
	agi := 0
	if e.char != nil {
		agi = e.char.effAgi // 含装备加成：PvP 面板才是玩家看得见的那个数
	}
	key := ""
	if e.spec != nil {
		key = e.spec.Key
	}
	if atk {
		switch key {
		case "mage":
			return lv*3 + agi*4
		case "elf":
			return lv*3 + agi*6/10
		default:
			return lv*3 + agi*45/10
		}
	}
	switch key {
	case "mage":
		return lv*2 + agi/4
	case "elf":
		return lv*2 + agi/10
	default:
		return lv*2 + agi/2
	}
}

// rollHitPvP 命中 = 100 × 攻防比 × 等级比 × [pk].pvp_hit_option%，再夹 5~95。
// 上下限都要：不夹下限会出现"永远打不到"的红名死循环，不夹上限则大号清场无成本。
// 等级差惩罚只保留 -5 那一档（源码 else-if 顺序使 -10/-15 不可达，照抄行为而非照抄注释）。
func (m *Map) rollHitPvP(att, vic *Entity) bool {
	a, d := pvpRate(att, true), pvpRate(vic, false)
	if a < 1 {
		a = 1
	}
	if d < 0 {
		d = 0
	}
	opt := m.spec.Get().Config.Pk.PvpHitOption
	if opt <= 0 {
		opt = 100
	}
	rate := 100.0 * float64(a) / float64(a+d) * float64(att.Level) / float64(att.Level+vic.Level) * float64(opt) / 100.0
	if vic.Level-att.Level >= 100 {
		rate -= 5
	}
	if rate < 5 {
		rate = 5
	}
	if rate > 95 {
		rate = 95
	}
	return m.rng.Intn(100) < int(rate)
}

// rollDamage 伤害式（01 §2 定稿：面板×技能倍率 − 目标防御×0.5，下限 1）。Lua 表优先。
func (m *Map) rollDamage(src, dst *Entity, mult float64) int {
	var lo, hi, def int
	if src.Kind == KindPlayer {
		lo, hi = src.char.atkMin, src.char.atkMax
		if dst.Kind == KindPlayer {
			def = dst.char.defP // P6 B6：打玩家吃对方装备防御（recalc 产出，含强化加成）
		} else {
			def = dst.mob.spec.Def
		}
	} else {
		lo, hi = src.mob.spec.DmgMin, src.mob.spec.DmgMax
		// C2-4 phases：阶段亢奋抬攻（零值当 1，倍率只乘怪自身面板，不吃玩家侧任何乘区）
		if dm := src.dmgMult; dm != 0 && dm != 1 {
			lo, hi = int(float64(lo)*dm), int(float64(hi)*dm)
			if lo < 1 {
				lo = 1
			}
		}
		def = dst.char.defP
	}
	if lc := m.lua(); lc != nil {
		if d, ok := lc.rollDamageLua(lo, hi, mult, def, m.rng.Float64()); ok {
			return d
		}
	}
	roll := lo
	if hi > lo {
		roll = lo + m.rng.Intn(hi-lo+1)
	}
	dmg := float64(roll)*mult - float64(def)*0.5
	if dmg < 1 {
		dmg = 1
	}
	return int(dmg)
}

// rollCrit 必杀判定（4% + 敏/200%）。Lua 表优先，失败回退 Go。
func (m *Map) rollCrit(src *Entity) bool {
	_, agi, _, _ := src.char.stat(src.spec)
	if lc := m.lua(); lc != nil {
		if c, ok := lc.critRollLua(agi, m.rng.Float64()); ok {
			return c
		}
	}
	return m.rng.Intn(10000) < 400+agi*50
}

// broadcastDamage 发给攻/守双方视野内所有玩家（观战可见），并同步怪血条。
// kdir：玩家命中活怪时的击退方向（攻→守八分位 0..7），其余=8（客户端不做击退帧）。
func (m *Map) broadcastDamage(src, dst *Entity, dmg uint16, flags byte, slot uint8) {
	kdir := byte(8)
	if src.Kind == KindPlayer && dst.Kind == KindMonster && !dst.Dead && flags&DFMiss == 0 {
		kdir = octantTo(dst.X-src.X, dst.Y-src.Y)
	}
	msg := &gen.DamageEvent{Src: src.EID, Dst: dst.EID, Dmg: dmg, Flags: flags, Skill: slot, Kdir: kdir}
	body := enc(msg)
	seen := map[uint32]bool{}
	send := func(o *Entity) {
		if o.sink == nil || seen[o.EID] {
			return
		}
		seen[o.EID] = true
		o.sink.Send(gen.MsgDamageEvent, body)
	}
	m.forEachVisible(src, send)
	m.forEachVisible(dst, send)
	if dst.Kind == KindMonster && dst.sink == nil {
		// 血条目标同步给围观者
		hp := &gen.MobHp{Eid: dst.EID, Hp: uint16(max(0, dst.HP)), Max: uint16(dst.MaxHP)}
		hb := enc(hp)
		for eid := range seen {
			if o := m.entities[eid]; o != nil && o.sink != nil {
				o.sink.Send(gen.MsgMobHp, hb)
			}
		}
	}
}

// killEntity 死亡处理：怪 → 经验/金币/重生排期；玩家 → 惩罚+复活等待。
func (m *Map) killEntity(dst, src *Entity) {
	t := int64(m.tickNo.Load())
	notice := enc(&gen.DeathNotice{Eid: dst.EID, Killer: src.EID})
	seen := map[uint32]bool{}
	send := func(o *Entity) {
		if o.sink == nil || seen[o.EID] {
			return
		}
		seen[o.EID] = true
		o.sink.Send(gen.MsgDeathNotice, notice)
	}
	m.forEachVisible(dst, send)
	dst.Dead = true
	if dst.Kind == KindPlayer { // C2-4：死亡即解毒（复活不该带着上一场的 DoT 起床）
		dst.poisonUntil = 0
		dst.poisonDps = 0
	}
	if dst.Kind == KindMonster {
		dst.mob.deadAt = t
		if src.Kind == KindPlayer {
			snap := m.spec.Get()
			cfg := snap.Config
			// P6 B6-6 世界 Boss 单独结算：经验按伤害份额、掉落按伤害榜发盒、全服公告（boss.go）。
			// 不复用下面的"补刀者独吞 + 同队 50% 分享"——10 人混战里补刀是随机事件，
			// 按补刀发等于按彩票发。金币与转职计数仍归尾刀者（[zen] 口径不变）。
			if dst.mob.spec.WorldBoss {
				m.settleWorldBoss(dst, src)
				src.char.Kills++
				m.jobKillTick(src)
				m.questKill(src) // C2-2：任务链 kill 计数（世界 Boss 也算猎杀）
				m.addGold(src, m.killGold(dst.mob.spec), "kill", dst.mob.spec.Name)
				return
			}
			newbie := src.Level <= cfg.ExpFormula.NewbieBuffLevel
			amount := MobKillExp(dst.mob.spec, src.Level, cfg, cfg.ExpMult.Elite, newbie)
			if em := src.char.expMult; em > 1.0 { // P2 转职红利（数值/01 §3：+15%/+25% 累计）
				amount = int64(float64(amount) * em)
			}
			// P3 组队：全队经验加成 ×(1+per×(n−1))；同图同视野队友吃 50% 分享（数值 01 §3）
			pid := uint32(0)
			if m.mgr != nil {
				if p := m.mgr.PartyOf(src.Name); p != nil {
					pid = p.ID
					if n := len(m.mgr.party.memberList(p)); n > 1 {
						bonus := 1.0 + cfg.PartyExpBonusPerMember*float64(n-1)
						amount = int64(float64(amount) * bonus)
					}
				}
			}
			src.char.Kills++
			m.jobKillTick(src) // P2：转职试炼计数（达成即切可交付）
			m.questKill(src)   // C2-2：任务链 kill 计数（目标图内才计）
			// P1 金币 = L × zen_per_level 区间（drops.toml [zen]）
			m.addGold(src, m.killGold(dst.mob.spec), "kill", dst.mob.spec.Name)
			m.addExp(src, amount)
			if pid != 0 {
				vr := m.aoiRadius()
				for _, o := range m.entitiesSnapshot() {
					if o != src && o.Kind == KindPlayer && !o.Dead &&
						m.mgr.PartyIDOf(o.Name) == pid && dist(o, dst) <= vr {
						m.addExp(o, amount/2)
					}
				}
			}
			m.rollDrops(dst, src)
		}
		return
	}
	// 玩家死亡：P6 B6 起惩罚读 [death_penalty]（白名/红名分档 + 红名概率爆装），
	// 见 pvp.go:playerDeath。以前这里硬编码 2%，改了表不生效，B3 审计只看到"经验凭空少了"。
	if src == dst {
		src = dst // killer 字段无意义时保自杀可读
	}
	m.playerDeath(dst, src)
}

func (m *Map) respawnPlayer(e *Entity) {
	e.Dead = false
	e.HP = e.MaxHP / 2
	e.MP = e.MaxMP / 2
	e.X, e.Y = m.Birth[0], m.Birth[1]
	e.fighting = false
	e.atkReady = 0
	e.char.Dirty = true
	e.sink.Send(gen.MsgSelfUpdate, enc(e.selfUpdate(0)))
	e.sink.Send(gen.MsgEntitySelf, enc(&gen.EntitySelf{Eid: e.EID, X: quant(e.X), Y: quant(e.Y)}))
}

// P6 B1：GM 参数上限。GM 是运营工具，不是「一条手滑就把经济打穿」的后门；
// 越界回 err30（审计行照记），上限取值与正式数值口径一致（+15 强化/level_cap 走配置）。
const (
	gmGoldCap    int64 = 2000000000 // 单次设定金币上限（内测经济量级）
	gmQtyCap           = 5000       // give/drop 单次数量上限
	gmPlusCap          = 15         // 与强化上限一致（npc.go）
	gmJobKillCap       = 10000      // jobkill 单次计数上限
)

// gmBad 统一的越界回执（不带 fmt，避免热路径字符串格式化）。
func gmBad(e *Entity, what string, capv int64) {
	e.sink.Send(gen.MsgError, enc(&gen.Error{
		Code: gen.ErrGMParam, Message: "GM 参数越界：" + what + "（上限 " + strconv.FormatInt(capv, 10) + "）",
	}))
}

// onGmCmd 开发指令（-allow-gm）：level/gold/heal/killnearest/reset。
func (m *Map) onGmCmd(c cmd) {
	m.mu.RLock()
	e := m.entities[c.eid]
	m.mu.RUnlock()
	if e == nil || e.char == nil {
		return
	}
	parts := strings.Fields(c.gm)
	if len(parts) == 0 {
		return
	}
	switch parts[0] {
	case "level":
		if len(parts) > 1 {
			if n, err := strconv.Atoi(parts[1]); err != nil {
				gmBad(e, "level", int64(m.spec.Get().Config.LevelCap))
			} else if n < 1 || n > m.spec.Get().Config.LevelCap {
				gmBad(e, "level", int64(m.spec.Get().Config.LevelCap))
			} else {
				used := e.char.AllocStr + e.char.AllocAgi + e.char.AllocVit + e.char.AllocSpi
				e.char.Level = n
				e.char.Free = 5*(n-1) - used
				if e.char.Free < 0 {
					e.char.Free = 0
				}
				e.char.Dirty = true
				e.recalc(m)
				// GM 拉满血不该留尸：Dead 未清时 onActionCmd case1 吞攻击/对话，
				// 表现为"满血行尸"（robot p2e2e 草原围死后 level 即踩此坑）。
				// 复活走 respawnPlayer（回出生点、清战斗态），再补满血蓝。
				if e.Dead {
					m.respawnPlayer(e)
				}
				e.HP, e.MP = e.MaxHP, e.MaxMP
				e.sink.Send(gen.MsgCharInfo, enc(e.charInfoMsg()))
				e.sink.Send(gen.MsgSelfUpdate, enc(e.selfUpdate(0)))
			}
		}
	case "gold":
		if len(parts) > 1 {
			if n, err := strconv.ParseInt(parts[1], 10, 64); err != nil {
				gmBad(e, "gold", gmGoldCap)
			} else if n < 0 || n > gmGoldCap {
				gmBad(e, "gold", gmGoldCap)
			} else {
				m.setGold(e, n, "gm", "gold "+parts[1])
				e.sink.Send(gen.MsgSelfUpdate, enc(e.selfUpdate(0)))
			}
		}
	case "heal":
		if e.Dead {
			break // P5：尸体不回血（否则客户端出现"满血+你死了"的错位 HUD）；复活走 act=9
		}
		e.HP, e.MP = e.MaxHP, e.MaxMP
		e.sink.Send(gen.MsgSelfUpdate, enc(e.selfUpdate(0)))
	case "hurt": // P6 B6-4 取证：hurt [pct] 把血蓝压到 pct%（heal 的反向操作）。
		// 治疗锚需要"有缺口"才成立，而窗口版右键受前台锁、靠怪打又不稳定——造伤口必须是确定性指令。
		if !e.Dead {
			pct := 20
			if len(parts) > 1 {
				n, err := strconv.Atoi(parts[1])
				if err != nil || n < 0 || n > 100 {
					gmBad(e, "hurt", 100)
					return
				}
				pct = n
			}
			e.HP, e.MP = e.MaxHP*pct/100, e.MaxMP*pct/100
			e.sink.Send(gen.MsgSelfUpdate, enc(e.selfUpdate(0)))
		}
	case "pk": // P6 B6 调试/客服：pk [n] 查询或**绝对设定** PK 值（红名验收不能靠砍 30 刀造跨线）
		red := e.char.isRed(m.spec.Get())
		if len(parts) > 1 {
			n, err := strconv.Atoi(parts[1])
			if err != nil || n < 0 || n > pkValueCap {
				gmBad(e, "pk", pkValueCap)
				return
			}
			red = m.setPk(e, n)
		} else {
			e.sink.Send(gen.MsgSelfUpdate, enc(e.selfUpdate(0)))
		}
		label := "白名"
		if red {
			label = "红名"
		}
		e.sink.Send(gen.MsgChatPack, enc(&gen.ChatPack{Channel: 1, SrcEid: e.EID, SrcName: "SYS",
			Text: "PK 值 " + strconv.Itoa(e.char.Pk) + "（" + label + "）"}))
	case "killnearest":
		var best *Entity
		bd := math.MaxFloat64
		for _, o := range m.entitiesSnapshot() {
			if o.Kind == KindMonster && !o.Dead {
				if d := dist(e, o); d < bd {
					bd, best = d, o
				}
			}
		}
		if best != nil {
			best.HP = 0
			m.killEntity(best, e)
		}
	case "spawnmob": // 调试：把等级最低的怪拉到脚边（战斗竖切验证/客户端联调）
		var best *Entity
		for _, o := range m.entitiesSnapshot() {
			if o.Kind == KindMonster && !o.Dead &&
				(best == nil || o.Level < best.Level) {
				best = o
			}
		}
		if best != nil {
			best.X, best.Y = m.freeSpotNear(e.X+1.0, e.Y, 2) // P5：别把怪塞进墙里
			best.mob.homeX, best.mob.homeY = best.X, best.Y  // 连 leash 锚点一起挪，避免立刻脱战回家
			best.mob.target = 0
		}
	case "boss": // 调试（B6-6）：把本图世界 Boss 拉到脚边（已死则就地复活），用于伤害榜结算与截图
		var wb *Entity
		for _, o := range m.entitiesSnapshot() {
			if o.Kind == KindMonster && o.mob != nil && o.mob.spec.WorldBoss {
				wb = o
				break
			}
		}
		if wb == nil {
			e.sink.Send(gen.MsgError, enc(&gen.Error{Code: 11, Message: "no world boss on map"}))
			return
		}
		if wb.Dead {
			m.reviveMob(wb) // 满血 + 清伤害账 + 可走落点（与 2h 自然刷新同一条路）
		}
		wb.X, wb.Y = m.freeSpotNear(e.X+2.0, e.Y, 3)
		wb.mob.homeX, wb.mob.homeY = wb.X, wb.Y // 连 leash 锚点一起挪，否则它立刻走回外圈
		wb.mob.target = 0
	case "give": // P0 发物：give <items.key|id> [plus] [qty]（P1 起材料用 qty）
		if len(parts) > 1 {
			var it *dataspec.Item
			if n, err := strconv.Atoi(parts[1]); err == nil {
				it = m.spec.Get().ItemByID(n)
			}
			if it == nil {
				it = m.spec.Get().ItemByKey(parts[1])
			}
			if it == nil {
				e.sink.Send(gen.MsgError, enc(&gen.Error{Code: 11, Message: "unknown item " + parts[1]}))
				return
			}
			plus, qty := 0, 1
			if len(parts) > 2 {
				plus, _ = strconv.Atoi(parts[2])
			}
			if len(parts) > 3 {
				if n, err := strconv.Atoi(parts[3]); err == nil && n > 0 {
					qty = n
				}
			}
			if plus < 0 || plus > gmPlusCap { // P6 B1：give 也吃上限，别拿 GM 造 +99 神器
				gmBad(e, "give plus", gmPlusCap)
				return
			}
			if qty < 1 || qty > gmQtyCap {
				gmBad(e, "give qty", gmQtyCap)
				return
			}
			m.giveItem(e, it.ID, plus, qty)
		}
	case "wear": // P4 调试：背包内找 <key|id> 直接穿（走 equipItem 全裁决+equip_sync 广播）
		if len(parts) > 1 && e.char != nil {
			var it *dataspec.Item
			if n, err := strconv.Atoi(parts[1]); err == nil {
				it = m.spec.Get().ItemByID(n)
			}
			if it == nil {
				it = m.spec.Get().ItemByKey(parts[1])
			}
			if it == nil {
				e.sink.Send(gen.MsgError, enc(&gen.Error{Code: 11, Message: "unknown item " + parts[1]}))
				return
			}
			for i := 1; i <= BagCap; i++ {
				if g := e.char.Bag[i]; g.Qty > 0 && g.Item == it.ID {
					m.equipItem(e, uint8(i))
					return
				}
			}
			e.sink.Send(gen.MsgError, enc(&gen.Error{Code: 14, Message: "背包无此物品"}))
		}
	case "drop": // P1 调试：掉落实体落地（owner=请求者，走首拾保护）
		if len(parts) > 1 {
			var it *dataspec.Item
			if n, err := strconv.Atoi(parts[1]); err == nil {
				it = m.spec.Get().ItemByID(n)
			}
			if it == nil {
				it = m.spec.Get().ItemByKey(parts[1])
			}
			if it == nil {
				e.sink.Send(gen.MsgError, enc(&gen.Error{Code: 11, Message: "unknown item " + parts[1]}))
				return
			}
			plus := 0
			if len(parts) > 2 {
				plus, _ = strconv.Atoi(parts[2])
			}
			qty := 1
			if it.Stack > 0 && len(parts) > 3 {
				if n, err := strconv.Atoi(parts[3]); err == nil && n > 0 {
					qty = n
				}
			}
			if plus < 0 || plus > gmPlusCap { // P6 B1：上限校验同 give
				gmBad(e, "drop plus", gmPlusCap)
				return
			}
			if qty < 1 || qty > gmQtyCap {
				gmBad(e, "drop qty", gmQtyCap)
				return
			}
			m.spawnDrop(e.X, e.Y+0.5, it.ID, plus, 0, qty, e)
		}
	case "dur": // P6 B6-3 调试/客服：dur [n] 已穿装备各 +n 点损耗（n=0/省略 = 免费修满）
		n := 0
		if len(parts) > 1 {
			v, err := strconv.Atoi(parts[1])
			if err != nil || v < 0 || v > gmDurCap {
				gmBad(e, "dur", gmDurCap)
				return
			}
			n = v
		}
		m.gmDur(e, n)
	case "use": // P6 B6-4 取证：use <bag_slot> 走 bag_op op=4 的同一入口（含冷却与拒用判定）。
		// 必须是"同一条链路"而不是另开一条：GM 路径能喝、玩家路径被挡，这种锚等于没锚。
		// 窗口版客户端右键受前台锁（B6-3 取证教训），竖切/冒烟都从这条命令起。
		if len(parts) > 1 {
			n, err := strconv.Atoi(parts[1])
			if err != nil || n < 1 || n > BagCap {
				gmBad(e, "use", BagCap)
				return
			}
			m.useItem(e, uint8(n))
		}
	case "buff": // P6 B6-4 取证：buff expire 让身上增益即刻到期（交给下一拍 buffTick 收尾，
		// 不直接清数组——"到期"的全部后果（面板回落 + remain=0 + 提示）本来就该由那一条路径产生）
		if len(parts) > 1 && parts[1] == "expire" && e.char != nil {
			now := time.Now().UnixMilli()
			n := 0
			for i := range e.char.buffs {
				if e.char.buffs[i].kind != 0 {
					e.char.buffs[i].untilMs = now - 1
					n++
				}
			}
			NoticeSink(e.sink, "已置 "+strconv.Itoa(n)+" 条增益待到期", NoticeToast, 3)
		}
	case "autopick": // P1 挂机白名单自动拾（on/off）
		if len(parts) > 1 {
			e.autopick = parts[1] == "on"
		}
	case "killme": // 调试：玩家阵亡流程（惩罚+复活）
		if !e.Dead {
			e.HP = 0
			m.killEntity(e, e)
		}
	case "goto": // P2 调试：跨图迁移（绕过等级门槛；目标图须在 manager 开放列表）
		// P6 B6 取证扩展：goto <map> [x] [y]。两人同落 birth 会叠成一个像素，红名描边与伤害飘字
		// 都拍不清——带落点才能把"对手站在我 3 格外"做成可复现的一张图（出界由 clampTile 夹回图内，
		// 与出生点同一口径；不带坐标仍是原行为）。
		if len(parts) > 1 && m.mgr != nil {
			if dest := m.mgr.Map(parts[1]); dest != nil {
				tx, ty := dest.Birth[0], dest.Birth[1]
				if len(parts) > 3 {
					nx, ex := strconv.ParseFloat(parts[2], 64)
					ny, ey := strconv.ParseFloat(parts[3], 64)
					if ex != nil || ey != nil {
						gmBad(e, "goto", int64(dest.W)) // 打错坐标要看得见，不能静默回落到出生点
					} else {
						tx, ty = nx, ny
					}
				}
				m.performJump(e, dest.Key, tx, ty, parts[1])
			} else {
				code, msg := m.jumpDeniedErr(parts[1], true) // C2-5：赛季锁定图给"赛季 X 才开"，其余未开图给 GM 旧口径
				bagErr(e, code, msg)
			}
		}
	case "jobkill": // P2 调试：试炼计数直加（跳过刷怪等待，验证交付链路）
		if len(parts) > 1 {
			if n, err := strconv.Atoi(parts[1]); err != nil {
				gmBad(e, "jobkill", gmJobKillCap)
			} else if n > gmJobKillCap {
				gmBad(e, "jobkill", gmJobKillCap)
			} else if n > 0 {
				ch := e.char
				if ch.JobState == 1 {
					ch.JobKills += n
					m.jobKillTick(e) // 触发达成切换（重复无害）
					if row := m.spec.Get().JobForStage(ch.JobStage); row != nil && ch.JobKills >= row.KillGoal {
						ch.JobState = 2
					}
					ch.Dirty = true
					m.sendJobDialog(e)
				}
			}
		}
	case "reloadlua": // P3 调试：热载 combat.lua（成功回SYS提示帧，失败发 Error 保旧表）
		if m.mgr == nil {
			return
		}
		if err := m.mgr.ReloadLua(); err != nil {
			e.sink.Send(gen.MsgError, enc(&gen.Error{Code: 26, Message: "reloadlua: " + err.Error()}))
		} else {
			e.sink.Send(gen.MsgChatPack, enc(&gen.ChatPack{
				Channel: 1, SrcEid: e.EID, SrcName: "SYS", Text: "combat.lua reloaded",
			}))
		}
	case "notice", "maint", "reloadspec", "snap", "ban", "unban": // P6 B4/C4：运维指令（公告/维护/热重载/快照/封禁）
		if m.mgr == nil {
			return
		}
		var reply string
		switch parts[0] {
		case "notice":
			reply = m.mgr.gmNotice(parts[1:])
		case "maint":
			reply = m.mgr.gmMaint(parts[1:])
		default:
			reply = m.mgr.gmOps(parts[0], parts[1:])
		}
		if reply == "" {
			return
		}
		if m.au != nil {
			m.au.Ev("gm", e.char.Name, map[string]any{"cmd": strings.Join(parts, " "), "reply": reply})
		}
		e.sink.Send(gen.MsgChatPack, enc(&gen.ChatPack{Channel: 1, SrcEid: e.EID, SrcName: "SYS", Text: reply}))
	case "reset":
		_ = m.cstore.Delete(e.char.Name)
	}
}
