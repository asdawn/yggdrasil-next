// exp.go — 经验系统（数值/04 §1 击杀经验 + 数值/01 §3 累计需求差分式）。
package world

import (
	"sync"

	"reliquia/server/internal/dataspec"
)

var cacheMutex sync.Mutex

// ExpReq 升到下一级所需经验：T(n) = (n+9)·n²·10 − T(n−1)，T(1)=100。
// [直采 S6 差分式，设定 14 §3.1；01 号 §3 定稿口径]
func ExpReq(level int) int64 {
	if level < 1 {
		level = 1
	}
	cacheMutex.Lock()
	defer cacheMutex.Unlock()
	if level < len(expCache) {
		return expCache[level]
	}
	for len(expCache) <= level {
		n := len(expCache)
		expCache = append(expCache, int64(n+9)*int64(n)*int64(n)*10-expCache[n-1])
	}
	return expCache[level]
}

var expCache = []int64{0, 100} // expCache[n] = n→n+1 需求

// MobKillExp 击杀经验（04 §1 v1.0 定稿参数）：
//
//	base = (L+base_add)·L / base_div
//	压级：玩家 L_p > L+threshold 时 base *= (L+threshold)/L_p
//	高补：L ≥ high_comp_level 时 base += (L−49)·(L/4)
//	EXP  = (base + base/4) · global_mult · 新手buff(L_p≤40 时 ×2) · 精英/倍率
func MobKillExp(mob *dataspec.Monster, playerLevel int, cfg *dataspec.Config, eliteMult float64, newbieOn bool) int64 {
	f := cfg.ExpFormula
	if f.BaseDiv <= 0 {
		f = dataspec.ExpFormula{BaseDiv: 3, BaseAdd: 25, DamageThreshold: 15, HighCompLevel: 50, GlobalMult: 1.2, NewbieBuffMult: 2.0, NewbieBuffLevel: 40}
	}
	base := int64(mob.Level+f.BaseAdd) * int64(mob.Level) / int64(f.BaseDiv)
	if playerLevel > mob.Level+f.DamageThreshold {
		base = base * int64(mob.Level+f.DamageThreshold) / int64(playerLevel)
	}
	if mob.Level >= f.HighCompLevel {
		base += int64(mob.Level-49) * int64(mob.Level/4)
	}
	d := float64(base+base/4) * f.GlobalMult
	if newbieOn && f.NewbieBuffMult > 0 && playerLevel <= f.NewbieBuffLevel {
		d *= f.NewbieBuffMult
	}
	if mob.Boss && mob.ExpMult > 0 {
		d *= mob.ExpMult
	} else if mob.Elite && eliteMult > 0 {
		d *= eliteMult
	}
	if d < 1 {
		d = 1
	}
	return int64(d)
}
