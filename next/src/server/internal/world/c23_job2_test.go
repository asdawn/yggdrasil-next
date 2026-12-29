// c23_job2_test.go — C2-3 二转端到端的单测侧：
//   - 掉落 max_level 真闸（C2-2 加的字段，此前只落了表没落裁决——兽牙会掉给 140 级）；
//   - tier-4 技能行为（buff/位移）与"二转后才能读四阶书"的学习闸门。
package world

import (
	"testing"
	"time"

	"reliquia/server/internal/dataspec"
)

// TestC23DropMaxLevelGate 低段怪掉任务料、超过 max_level 的怪一枚不掉。
func TestC23DropMaxLevelGate(t *testing.T) {
	snap := loadRepoSpec(t).Get()
	fang := snap.ItemByKey("quest_fang")
	if fang == nil {
		t.Fatal("items.toml 缺 quest_fang")
	}
	var roll *dataspec.DropRoll
	for i := range snap.Drops.Roll {
		if snap.Drops.Roll[i].Key == "quest_fang" {
			roll = &snap.Drops.Roll[i]
		}
	}
	if roll == nil || roll.MaxLevel <= 0 {
		t.Fatalf("drops.toml 缺 quest_fang 的 max_level 行：%v", roll)
	}
	count := func(mobKey string, lvOver bool) int {
		m := pvpMap(t, "grassland")
		killer, _ := pvpEnt(t, m, "Looter", 60, 50, 50)
		mob := snap.MonsterByKey(mobKey)
		if mob == nil {
			t.Fatalf("monsters.toml 缺 %s", mobKey)
		}
		if lvOver != (mob.Level > roll.MaxLevel) {
			t.Fatalf("%s level=%d 与 max_level=%d 的选样意图不符", mobKey, mob.Level, roll.MaxLevel)
		}
		for i := 0; i < 80; i++ {
			v := m.putMob(mob, 60+float64(i%9), 60+float64(i/9), 300)
			m.rollDrops(v, killer)
		}
		n := 0
		for _, o := range m.entitiesSnapshot() {
			if o.Kind == KindDrop && int(o.Model) == fang.ID {
				n++
			}
		}
		return n
	}
	if n := count("rockhorn", false); n == 0 {
		t.Error("80 只低段怪（Lv8 ≤ max_level）一枚任务料都没掉——roll 行坏了")
	}
	if n := count("stonebeetle", true); n != 0 {
		t.Errorf("Lv30 > max_level=%d 的怪掉了 %d 枚任务料（max_level 不是真闸）", roll.MaxLevel, n)
	}
}

// TestC23Tier4BookNeedsStage3 四阶书：二转前读被拒，二转后真学会。
func TestC23Tier4BookNeedsStage3(t *testing.T) {
	m := pvpMap(t, "royalia")
	e, _ := pvpEnt(t, m, "Tier4", 140, 50, 50)
	e.char.Stage = 2 // 一转未二转
	e.recalc(m)
	book := m.spec.Get().ItemByKey("book_war_5")
	if book == nil {
		t.Fatal("items.toml 缺 book_war_5（槽5 四阶书）")
	}
	e.char.Bag = map[int]BagSlot{1: {Item: book.ID, Qty: 1}}
	m.useItem(e, 1)
	if e.char.Skills&(1<<(book.Skill-1)) != 0 {
		t.Fatal("stage=2 就把四阶书读会了（tier≥4 需 stage≥3）")
	}
	e.char.Stage = 3
	e.char.Bag[1] = BagSlot{Item: book.ID, Qty: 1}
	m.useItem(e, 1)
	if e.char.Skills&(1<<(book.Skill-1)) == 0 {
		t.Fatal("stage=3 读四阶书仍被拒")
	}
}

// TestC23BuffSkillLiftsAttack 战吼（buff_attack_pct_extra）：施放后面板攻击上抬、
// buff_sync 有一帧、到期回落。非伤害技能不吃"没目标就哑火"的老路径。
func TestC23BuffSkillLiftsAttack(t *testing.T) {
	m := pvpMap(t, "grassland")
	e, sk := pvpEnt(t, m, "Yeller", 140, 50, 50)
	e.char.Stage = 3
	e.char.Skills = 0b111111
	e.recalc(m)
	atk0 := e.char.atkMax
	m.castSkill(e, 4, 0) // 战吼：无目标也必须生效（自身光环）
	if e.char.atkMax <= atk0 {
		t.Fatalf("战吼没抬攻：%d → %d", atk0, e.char.atkMax)
	}
	if len(sk.buffs()) != 1 || sk.buffs()[0].Kind != dataspec.BuffAtk {
		t.Fatalf("buff_sync 帧不对：%v", sk.buffs())
	}
	// 到期回落（把 until 拨到现在之前，走 buffTick 收尾）
	e.char.buffs[0].untilMs = time.Now().UnixMilli() - 1
	m.buffTick(int64(m.tickNo.Load()))
	e.recalc(m)
	if e.char.atkMax != atk0 {
		t.Fatalf("战吼到期攻没回落：%d ≠ %d", e.char.atkMax, atk0)
	}
}

// TestC23DashSkillMovesCaster 跃斩（move_tiles_extra=2）：施放后真的贴近目标。
func TestC23DashSkillMovesCaster(t *testing.T) {
	m := pvpMap(t, "grassland")
	e, _ := pvpEnt(t, m, "Dasher", 140, 50, 50)
	e.char.Stage = 3
	e.char.Skills = 0b111111
	e.recalc(m)
	mob := m.putMob(m.spec.Get().MonsterByKey("rockhorn"), 56, 50, 50000)
	d0 := dist(e, mob)
	m.castSkill(e, 3, mob.EID) // 跃斩：point + 位移 2 格
	if dist(e, mob) >= d0 {
		t.Fatalf("跃斩没贴近目标：%0.1f → %0.1f（move_tiles_extra 仍是文案）", d0, dist(e, mob))
	}
	if d := dist(e, mob); d > 4.5 {
		t.Fatalf("跃斩后距目标 %0.1f，突进 2 格应落进近战距离", d)
	}
}

// TestC23SlowAndInvuln 冰陨式减速（curSpeed 削减、到期自然恢复）+ 风之步式无敌
// （applyHit 只发 miss 帧：不掉血、不磨耐久、不涨 PK）。
func TestC23SlowAndInvuln(t *testing.T) {
	m := pvpMap(t, "grassland")
	e, sk := pvpEnt(t, m, "Duelist", 140, 50, 50)
	mob := m.putMob(m.spec.Get().MonsterByKey("rockhorn"), 51, 50, 50000)
	now := time.Now().UnixMilli()

	slowSk := dataspec.Skill{Key: "冰陨", SlowPctExtra: 30}
	base := mob.curSpeed(now)
	applySlow(mob, slowSk, now)
	if got := mob.curSpeed(now); got >= base || got < base*0.6 {
		t.Fatalf("减速 30%% 后速度不对：%0.2f → %0.2f", base, got)
	}
	mob.slowUntil = now - 1
	if got := mob.curSpeed(now); got != base {
		t.Fatalf("减速到期没恢复：%0.2f ≠ %0.2f", got, base)
	}

	e.invulnUntil = now + 2000
	hp0 := e.HP
	sk.reset()
	m.applyHit(mob, e, 1.0, 0, int64(m.tickNo.Load()))
	if e.HP != hp0 {
		t.Fatalf("无敌窗内掉血了：%d → %d", hp0, e.HP)
	}

	// 到期=正常结算：拿"格挡清零的低级受害者"举证这一击真命中（rollHit 不再挡路，
	// 掉血与否只由 invulnUntil 说了算——两侧各打一击，结果必须相反）。
	v, _ := pvpEnt(t, m, "Victim", 1, 52, 50)
	v.char.block = 0
	v.invulnUntil = time.Now().UnixMilli() + 2000
	hp1 := v.HP
	m.applyHit(mob, v, 1.0, 0, int64(m.tickNo.Load()))
	if v.HP != hp1 {
		t.Fatal("无敌窗内被打掉血（applyHit 的闸门位置不对）")
	}
	v.invulnUntil = time.Now().UnixMilli() - 1
	m.applyHit(mob, v, 1.0, 0, int64(m.tickNo.Load()))
	if v.HP >= hp1 {
		t.Fatal("无敌过期后仍不掉血（到期判定把过期当未过期）")
	}
}
