// c32_boss20_test.go — C3 世界 Boss 压测批：分账不变量在 **20 人尺寸** 下收口。
//
// b66 那条把"份额=⌊pool×伤害/总伤⌋、余数归尾刀、总账==pool"钉在了 4 人尺寸；
// 上线口径是 20 人围 Boss（TODO §C3 压测档）。人数一上去，取整余数会从个位数
// 涨到 pool 的百分点级——"凭空蒸发"只在多人时咬人。这里补三件事：
//
//	① 20 人全档：含并列伤害（定序必须按 eid，不能看 map 随机序）、1 个 0 贡献、
//	   尾刀垫底——总账严格 == pool，一分不差；
//	② 可复现：同输入跑两遍（重建图与实体），每人份额逐一相等；
//	③ 尾刀不在账本（纯环境伤害致死）：pool 独吞给尾刀，账照样闭合。
package world

import (
	"testing"
)

func c32Settle20(t *testing.T, seedShift int64) (map[string]int64, int64) {
	t.Helper()
	snap := loadRepoSpec(t).Get()
	cap := snap.Config.LevelCap
	m := pvpMap(t, "frostvalley")
	wb := m.putMob(snap.MonsterByKey("hoarcolossus"), 150, 150, 7200)
	mult := snap.Config.ExpMult.WorldBossParty

	// 20 人伤害表：4 组并列（测定序）、1 人 0 贡献（不进账）、尾刀垫底 7。
	dmg := []int64{9000, 9000, 9000, 7000, 7000, 5555, 5555, 5555, 5555, 3333,
		3333, 2222, 2222, 1111, 1111, 1111, 101, 101, 7, 0}
	players := make([]*Entity, 0, len(dmg))
	for i, d := range dmg {
		p, _ := pvpEnt(t, m, string(rune('A'+i)), cap, 150, 150)
		p.HP = p.MaxHP
		if d > 0 {
			wb.mob.recordDamage(p.EID, int(d))
		} else {
			wb.mob.recordDamage(p.EID, 0) // 只挂号不出手：必须被 d>0 过滤掉
		}
		players = append(players, p)
	}
	killer := players[18] // 尾刀=最后出手的 7 点那位（19 号 0 贡献只挂账）
	before := map[string]int64{}
	for _, p := range players {
		before[p.Name] = p.char.Exp
	}
	pool := int64(float64(MobKillExp(wb.mob.spec, killer.Level, snap.Config,
		snap.Config.ExpMult.Elite, false)) * mult)

	_, parts := m.settleWorldBoss(wb, killer)
	if parts != 19 {
		t.Fatalf("参战人数 %d ≠ 19（0 贡献者不该进账；seedShift=%d）", parts, seedShift)
	}
	got := map[string]int64{}
	var sum int64
	for _, p := range players {
		d := p.char.Exp - before[p.Name]
		if d != 0 {
			got[p.Name] = d
			sum += d
		}
	}
	if sum != pool {
		t.Errorf("20 人总账不闭合：发出 %d ≠ pool %d（差 %d，取整余数蒸发/凭空多）", sum, pool, sum-pool)
	}
	if got[killer.Name] <= 0 {
		t.Errorf("尾刀（7 点伤害）没吃到份额+余数：%v", got[killer.Name])
	}
	// 并列伤害份额必须一致（定序只影响发盒名次，不该影响经验）。
	// 伤害表里 idx9/10 是 3333 双人组 → 名字 J/K（A 起数）。
	v := map[string]bool{}
	for _, nm := range []string{"J", "K"} {
		if g, ok := got[nm]; ok {
			v[itoaC32(g)] = true
		}
	}
	if len(v) > 1 {
		t.Errorf("同伤害 3333 的两人份额不同（定序漏了 eid 兜底）：%v", v)
	}
	return got, pool
}

// itoaC32 小整数转串（避免为一个判等再拉 strconv 进语义）。
func itoaC32(n int64) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

// TestC32WorldBossSplit20 20 人分账：总账闭合 + 同伤害同份额 + 尾刀吃余数。
func TestC32WorldBossSplit20(t *testing.T) {
	c32Settle20(t, 0)
}

// TestC32WorldBossSplit20Deterministic 同输入两遍重放：每人份额逐一相等。
// （map 遍历序随机，若排序没钉 eid，两遍的"谁进 LootRankTop 发盒"与余数路径会漂。）
func TestC32WorldBossSplit20Deterministic(t *testing.T) {
	first, pool := c32Settle20(t, 0)
	second, pool2 := c32Settle20(t, 1)
	if pool != pool2 {
		t.Fatalf("两遍 pool 不同：%d vs %d（基准经验没钉死，压级/红利在测试里抖）", pool, pool2)
	}
	if len(first) != len(second) {
		t.Fatalf("两遍领账人数不同：%d vs %d", len(first), len(second))
	}
	for nm, g := range first {
		if second[nm] != g {
			t.Errorf("%s 份额两遍不同：%d vs %d（结算不可复现）", nm, g, second[nm])
		}
	}
}

// TestC32WorldBossSplit20TailNoLedger 尾刀不在伤害账（纯环境伤害/顶号瞬间致死）：
// pool 全额给尾刀，其他人人均 0，账照样闭合。
func TestC32WorldBossSplit20TailNoLedger(t *testing.T) {
	snap := loadRepoSpec(t).Get()
	cap := snap.Config.LevelCap
	m := pvpMap(t, "frostvalley")
	wb := m.putMob(snap.MonsterByKey("hoarcolossus"), 150, 150, 7200)
	mult := snap.Config.ExpMult.WorldBossParty
	killer, _ := pvpEnt(t, m, "Tail0", cap, 150, 150)
	killer.HP = killer.MaxHP
	before := killer.char.Exp
	pool := int64(float64(MobKillExp(wb.mob.spec, killer.Level, snap.Config,
		snap.Config.ExpMult.Elite, false)) * mult)
	_, parts := m.settleWorldBoss(wb, killer)
	if parts != 0 {
		t.Fatalf("空账本 parts=%d ≠ 0", parts)
	}
	if got := killer.char.Exp - before; got != pool {
		t.Errorf("空账本尾刀应独吞 pool：%d vs %d", got, pool)
	}
}
