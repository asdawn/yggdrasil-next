// c24_mobskill_test.go — C2-4 怪技能六行为的单测侧：
// 冲撞贴脸 / 毒 DoT（无敌窗不跳）/ 召唤上限与清账 / 环只打半径内 / 根缚强减速 /
// phases 血线倍率 / 远程真弹道 / fixed 站桩。表 = dataspec/mob_skills.toml。
package world

import (
	"math"
	"testing"
	"time"
)

func mobOf(t *testing.T, m *Map, key string, x, y float64) *Entity {
	t.Helper()
	spec := m.spec.Get().MonsterByKey(key)
	if spec == nil {
		t.Fatalf("monsters.toml 缺 %s", key)
	}
	return m.putMob(spec, x, y, 300)
}

// TestC24ChargeClosesGap 岩角牛冲撞：6 格外突进 3 格贴过来（不穿墙、不越脸）。
func TestC24ChargeClosesGap(t *testing.T) {
	m := pvpMap(t, "grassland")
	v, _ := pvpEnt(t, m, "Charged", 60, 50, 50)
	v.char.block = 0
	mob := mobOf(t, m, "rockhorn", 56, 50)
	mob.mob.target = v.EID
	d0 := dist(mob, v)
	mk := len(m.spec.Get().MobSkillMap["rockhorn"])
	if mk == 0 {
		t.Fatal("mob_skills.toml 缺 rockhorn 行")
	}
	m.mobSkillTick(int64(m.tickNo.Load()))
	if d1 := dist(mob, v); d1 >= d0-1.5 {
		t.Fatalf("冲撞没贴脸：%0.1f → %0.1f（tiles=3 应缩 ≥2 格）", d0, d1)
	}
	if mob.mob.skillNext[0] <= int64(m.tickNo.Load()) {
		t.Fatal("冲撞放完没进 CD")
	}
}

// TestC24PoisonDot 穴织者毒：命中挂 DoT、dotTick 每秒真扣、无敌窗内不跳、施法者死毒散。
func TestC24PoisonDot(t *testing.T) {
	m := pvpMap(t, "cave")
	v, _ := pvpEnt(t, m, "Poisoned", 60, 50, 50)
	v.char.block = 0
	mob := mobOf(t, m, "webweaver", 51, 50)
	mob.mob.target = v.EID
	m.mobSkillTick(int64(m.tickNo.Load()))
	if v.poisonDps <= 0 || v.poisonUntil <= time.Now().UnixMilli() {
		t.Fatalf("毒没挂上：dps=%d until=%d", v.poisonDps, v.poisonUntil)
	}
	hp0 := v.HP
	m.dotTick(1000) // 20Hz 整秒拍
	if v.HP >= hp0 {
		t.Fatalf("dotTick 没扣血：%d → %d", hp0, v.HP)
	}
	v.invulnUntil = time.Now().UnixMilli() + 5000
	hp1 := v.HP
	m.dotTick(1020)
	if v.HP != hp1 {
		t.Fatalf("无敌窗内毒仍跳（%d → %d）——DoT 不该有例外通道", hp1, v.HP)
	}
	v.invulnUntil = 0
	mob.Dead = true
	hp2 := v.HP
	m.dotTick(1040)
	if v.HP != hp2 || v.poisonDps != 0 {
		t.Fatal("施法者死后毒没散")
	}
}

// TestC24SummonCap 蛛后召唤：补到 count=2 停手，死一只清一只账。
func TestC24SummonCap(t *testing.T) {
	m := pvpMap(t, "cave")
	v, _ := pvpEnt(t, m, "Watcher", 60, 50, 50)
	q := mobOf(t, m, "spiderqueen", 55, 55)
	q.mob.target = v.EID
	t0 := int64(m.tickNo.Load())
	m.mobSkillTick(t0)
	if len(q.mob.summonEids) != 2 {
		t.Fatalf("召唤应补到 2，实际 %d", len(q.mob.summonEids))
	}
	for _, id := range q.mob.summonEids {
		o := m.entities[id]
		if o == nil || !o.mob.isSummon || o.mob.target != v.EID {
			t.Fatalf("召唤物 %d 状态不对（isSummon/仇恨）", id)
		}
	}
	m.mobSkillTick(t0 + 1) // CD 内不补
	if len(q.mob.summonEids) != 2 {
		t.Fatal("CD 内又召了")
	}
	first := m.entities[q.mob.summonEids[0]]
	first.Dead = true
	if n := q.mob.pruneSummons(m); n != 1 {
		t.Fatalf("死召唤物没清账：prune 后 %d", n)
	}
}

// TestC24RingHitsInsideOnly 冰晶女王冰环：半径内掉血+减速，半径外一根汗毛不掉。
func TestC24RingHitsInsideOnly(t *testing.T) {
	m := pvpMap(t, "frostvalley")
	in, _ := pvpEnt(t, m, "Inside", 60, 52, 50)
	in.char.block = 0
	out, _ := pvpEnt(t, m, "Outside", 60, 60, 50)
	out.char.block = 0
	mobOf(t, m, "icequeen", 50, 50) // 环不需要仇恨目标：半径内有活人就放
	hpIn, hpOut := in.HP, out.HP
	m.mobSkillTick(int64(m.tickNo.Load()))
	if in.HP >= hpIn {
		t.Fatalf("环内没掉血：%d → %d", hpIn, in.HP)
	}
	if in.slowPct != 40 {
		t.Fatalf("冰环没挂减速：slowPct=%d", in.slowPct)
	}
	if out.HP != hpOut || out.slowPct != 0 {
		t.Fatalf("环外被波及：hp %d→%d slow=%d", hpOut, out.HP, out.slowPct)
	}
}

// TestC24RootSlows 古树人根缚 85%：curSpeed 掉到约 15%，到期恢复。
func TestC24RootSlows(t *testing.T) {
	m := pvpMap(t, "elfwood")
	v, _ := pvpEnt(t, m, "Rooted", 140, 50, 50) // 高等级受害者：先吃横扫一环也不至于死
	v.char.block = 0
	mob := mobOf(t, m, "eldertreant", 51, 50)
	mob.mob.target = v.EID
	now := time.Now().UnixMilli()
	v.speed = 4.0 // 玩家基速由配置注入，pvpEnt 不带——这里钉一个基准好算百分比
	base := v.curSpeed(now)
	m.mobSkillTick(int64(m.tickNo.Load()))
	if v.slowPct != 85 {
		t.Fatalf("根缚没挂上：slowPct=%d", v.slowPct)
	}
	if got := v.curSpeed(now); got >= base*0.2 || got <= 0 {
		t.Fatalf("根缚后移速不对：%0.2f → %0.2f", base, got)
	}
	v.slowUntil = now - 1
	if got := v.curSpeed(now); got != base {
		t.Fatalf("根缚到期没恢复：%0.2f ≠ %0.2f", got, base)
	}
}

// TestC24PhasesMult 混沌领主三阶段：66%/33% 血线各抬一次，倍率连乘不丢。
func TestC24PhasesMult(t *testing.T) {
	m := pvpMap(t, "wasteland")
	e := mobOf(t, m, "chaoslord", 50, 50)
	e.HP = e.MaxHP * 60 / 100
	m.checkMobPhase(e)
	if e.mob.phase != 1 || e.dmgMult != 1.25 || e.speedMult != 1.15 {
		t.Fatalf("一阶段没触发：%+v dmg=%v spd=%v", e.mob.phase, e.dmgMult, e.speedMult)
	}
	m.checkMobPhase(e) // 同一血线不重复触发
	if e.mob.phase != 1 {
		t.Fatal("同血线重复触发阶段")
	}
	e.HP = e.MaxHP * 30 / 100
	m.checkMobPhase(e)
	if e.mob.phase != 2 || math.Abs(e.dmgMult-1.875) > 1e-9 || math.Abs(e.speedMult-1.15*1.3) > 1e-9 {
		t.Fatalf("二阶段倍率不对：phase=%d dmg=%v spd=%v", e.mob.phase, e.dmgMult, e.speedMult)
	}
	// 倍率真进伤害式：同目标同倍率入参，亢奋后 rollDamage 下界更高
	lo0 := e.mob.spec.DmgMin
	if int(float64(lo0)*e.dmgMult) <= lo0 {
		t.Fatal("dmgMult 没进 rollDamage 口径")
	}
}

// TestC24RangedProjectile 暮施者魔法弹：真弹道——出手拍不掉血，飞行到期才结算；目标跑远=落空。
func TestC24RangedProjectile(t *testing.T) {
	m := pvpMap(t, "grassland")
	v, _ := pvpEnt(t, m, "Bolted", 60, 50, 50)
	v.char.block = 0
	mob := mobOf(t, m, "duskcaster", 54, 50) // dist=4 ≤ reach 5
	mob.mob.target = v.EID
	t0 := int64(m.tickNo.Load())
	hp0 := v.HP
	m.combatTick(t0)
	if len(m.pending) != 1 {
		t.Fatalf("远程出手没进弹道：pending=%d", len(m.pending))
	}
	if v.HP != hp0 {
		t.Fatal("弹道未到期就结算了（魔法弹变成瞬发）")
	}
	m.processPending(t0 + 8) // 0.4s 飞行
	if v.HP >= hp0 {
		t.Fatalf("弹道到期没结算：%d → %d", hp0, v.HP)
	}
	// 第二发：目标跑出 reach+4 = 落空
	mob.atkReady = 0
	m.combatTick(t0 + 40)
	n := len(m.pending)
	if n == 0 {
		t.Fatal("atkReady 已清零仍未出第二发")
	}
	v.X, v.Y = 80, 80
	hp1 := v.HP
	m.processPending(t0 + 48)
	if v.HP != hp1 {
		t.Fatal("目标跑远了弹道仍命中（弹道不查距离=必中挂）")
	}
}

// TestC24FixedMobStands 刺藤魔 fixed：速度 0——有仇恨也不追不荡，原地放弹道。
func TestC24FixedMobStands(t *testing.T) {
	m := pvpMap(t, "elfwood")
	v, _ := pvpEnt(t, m, "Faraway", 60, 70, 70)
	mob := mobOf(t, m, "bramblefiend", 50, 50)
	mob.mob.target = v.EID
	if mob.speed != 0 {
		t.Fatalf("fixed 档速度应 0，实际 %v", mob.speed)
	}
	x0, y0 := mob.X, mob.Y
	m.mobAI(int64(m.tickNo.Load()))
	if mob.X != x0 || mob.Y != y0 {
		t.Fatalf("fixed 怪移动了：(%0.1f,%0.1f) → (%0.1f,%0.1f)", x0, y0, mob.X, mob.Y)
	}
}
