// mobskill.go — C2-4 怪技能结算（dataspec/mob_skills.toml 六行为）。
// 纪律：不新造伤害通道——冲撞走 dashToward+applyHit、环走 applyHit 逐目标、毒走 dotTick、
// 根缚/环减速走 setSlow、阶段只是倍率字段（rollDamage/curSpeed 读到即算）。
// 04 号 §4 行动列从此"表里没有做不到的事"：六行为 + ai 速度档 + 远程弹道 = 全部行动语义。
package world

import (
	"fmt"
	"time"
)

// multOr 倍率缺省 1.0（表里不写 mult = 普攻同档）。
func multOr(v float64) float64 {
	if v <= 0 {
		return 1.0
	}
	return v
}

// setSlow C2-4：挂减速的统一入口（applySlow 与怪技能共用；读到即算、到期自然恢复）。
func setSlow(v *Entity, pct int, durMS, nowMs int64) {
	if v == nil || v.Dead || pct <= 0 {
		return
	}
	v.slowPct = pct
	v.slowUntil = nowMs + durMS
}

// mobSkillTick 每 tick：活怪按表序逐条试放（CD 未到/条件不成就静默跳过，不出声=不打断手感）。
func (m *Map) mobSkillTick(t int64) {
	nowMs := time.Now().UnixMilli()
	for _, e := range m.entitiesSnapshot() {
		if e.Kind != KindMonster || e.Dead || e.mob == nil {
			continue
		}
		sks := m.spec.Get().MobSkillMap[e.mob.spec.Key]
		if len(sks) == 0 {
			continue
		}
		if len(e.mob.skillNext) < len(sks) {
			e.mob.skillNext = make([]int64, len(sks))
		}
		var tgt *Entity
		if e.mob.target != 0 {
			if o := m.entities[e.mob.target]; o != nil && !o.Dead {
				tgt = o
			}
		}
		for i, sk := range sks {
			if t < e.mob.skillNext[i] {
				continue
			}
			cd := int64(sk.CdS * hz(m))
			switch sk.Kind {
			case "charge":
				if tgt == nil {
					continue
				}
				d := dist(e, tgt)
				if d > 12 || d <= reachOf(e)*0.6 {
					continue // 太远追不上=不空突；已贴脸=普攻节奏就够
				}
				m.dashToward(e, tgt, sk.Tiles)
				if dist(e, tgt) <= reachOf(e) {
					e.Dir = octantTo(tgt.X-e.X, tgt.Y-e.Y)
					m.applyHit(e, tgt, multOr(sk.Mult), 0, t)
				}
				e.mob.skillNext[i] = t + cd
			case "poison":
				if tgt == nil || dist(e, tgt) > reachOf(e) {
					continue
				}
				m.applyHit(e, tgt, 1.0, 0, t)
				// 无敌窗内一击判 miss，毒也不该上——"无敌就是无敌"不接受例外通道。
				if !tgt.Dead && tgt.invulnUntil <= nowMs {
					tgt.poisonDps = sk.Dps
					tgt.poisonUntil = nowMs + int64(sk.DurS*1000)
					tgt.poisonSrc = e.EID
					if tgt.sink != nil {
						NoticeSink(tgt.sink, fmt.Sprintf("%s的毒渗入伤口：每秒 %d 点，持续 %d 秒", e.Name, sk.Dps, int(sk.DurS)), NoticeToast, 4)
					}
				}
				e.mob.skillNext[i] = t + cd
			case "summon":
				if tgt == nil {
					continue
				}
				alive := e.mob.pruneSummons(m)
				if alive >= sk.Count {
					continue
				}
				mspec := m.spec.Get().MonsterByKey(sk.Minion)
				if mspec == nil {
					continue // 载入期已拒坏行；热载窗口内缺怪跳过而不是崩图
				}
				for ; alive < sk.Count; alive++ {
					x, y := m.freeSpotNear(e.X, e.Y, 2)
					mn := m.putMob(mspec, x, y, 0)
					mn.mob.isSummon = true
					mn.mob.target = tgt.EID // 落地即认主人的仇恨，否则召唤物站桩看戏
					e.mob.summonEids = append(e.mob.summonEids, mn.EID)
				}
				e.mob.skillNext[i] = t + cd
			case "ring":
				victims := m.playersWithin(e, sk.Radius)
				if len(victims) == 0 {
					continue // 空环不放：CD 是 Boss 的节奏表，不是对着空气演戏
				}
				for _, v := range victims {
					m.applyHit(e, v, multOr(sk.Mult), 0, t)
					if sk.Pct > 0 {
						setSlow(v, sk.Pct, slowDurMS, nowMs)
					}
				}
				e.mob.skillNext[i] = t + cd
			case "root":
				if tgt == nil || dist(e, tgt) > reachOf(e)+2 {
					continue
				}
				setSlow(tgt, sk.Pct, int64(sk.DurS*1000), nowMs)
				if tgt.sink != nil {
					NoticeSink(tgt.sink, fmt.Sprintf("被%s根缚：移速 -%d%%（%d 秒）", e.Name, sk.Pct, int(sk.DurS)), NoticeToast, 3)
				}
				e.mob.skillNext[i] = t + cd
			}
		}
	}
}

// pruneSummons 清掉已死/已移除的召唤物 eid，返回存活数。
func (md *MobData) pruneSummons(m *Map) int {
	keep := md.summonEids[:0]
	for _, id := range md.summonEids {
		if o := m.entities[id]; o != nil && !o.Dead {
			keep = append(keep, id)
		}
	}
	md.summonEids = keep
	return len(keep)
}

// playersWithin 半径内的活玩家（环 AoE 的受害者清单）。
func (m *Map) playersWithin(e *Entity, r float64) []*Entity {
	var out []*Entity
	for _, o := range m.entitiesSnapshot() {
		if o.Kind == KindPlayer && !o.Dead && dist(e, o) <= r {
			out = append(out, o)
		}
	}
	return out
}

// dotTick 毒 DoT：每秒一跳。无敌窗内不跳（与 applyHit 同口径）；施法者先死=毒散
// （读得懂的规则：杀放毒的怪能止损，否则毒变成"无主的地面效果"）。
func (m *Map) dotTick(t int64) {
	if t%int64(hz(m)) != 0 {
		return
	}
	nowMs := time.Now().UnixMilli()
	for _, e := range m.entitiesSnapshot() {
		if e.Kind != KindPlayer || e.Dead || e.poisonDps <= 0 || e.poisonUntil <= nowMs {
			continue
		}
		src := m.entities[e.poisonSrc]
		if src == nil || src.Dead {
			e.poisonUntil = 0
			e.poisonDps = 0
			continue
		}
		if e.invulnUntil > nowMs {
			continue
		}
		dmg := e.poisonDps
		e.HP -= dmg
		e.lastHit = src.EID
		if e.HP <= 0 {
			e.HP = 0
			m.broadcastDamage(src, e, uint16(min(dmg, 65535)), DFVictimDie, 0)
			m.killEntity(e, src)
			continue
		}
		m.broadcastDamage(src, e, uint16(min(dmg, 65535)), 0, 0)
	}
}

// checkMobPhase phases 被动：血线跌破 at_hp_pct 抬攻/抬速（一阶一触发，表序递降载入期已拒）。
// 在 applyHit 扣血后调用——阶段切换必须和"掉血"同一拍被看见，晚一拍就是"莫名变快"。
func (m *Map) checkMobPhase(e *Entity) {
	sks := m.spec.Get().MobSkillMap[e.mob.spec.Key]
	if len(sks) == 0 || e.MaxHP <= 0 {
		return
	}
	pct := int(e.HP * 100 / e.MaxHP)
	pi := 0
	for _, sk := range sks {
		if sk.Kind != "phases" {
			continue
		}
		if pi < e.mob.phase {
			pi++
			continue
		}
		if pct <= sk.AtHpPct {
			e.mob.phase++
			// 零值当 1 起乘（Entity 零值纪律：忘初始化不能把伤害/移速打成 0）
			if sk.DmgMult > 0 {
				if e.dmgMult == 0 {
					e.dmgMult = 1
				}
				e.dmgMult *= sk.DmgMult
			}
			if sk.SpeedMult > 0 {
				if e.speedMult == 0 {
					e.speedMult = 1
				}
				e.speedMult *= sk.SpeedMult
			}
			m.announceWorldBoss(e, fmt.Sprintf("进入第 %d 阶段，攻势变烈", e.mob.phase+1))
		}
		break
	}
}
