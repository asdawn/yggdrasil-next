package dataspec

// 刻纹设置的读取。初始六枚读取 runes.toml，艾露森进阶纹片读取生成表。
// 刻入扣费事务不在这里做。

// RuneLayout 是一串已填孔的基础结果。Combo 为空表示没有正序组合。
type RuneLayout struct {
	Group string
	Combo string
	Stats map[string]int
}

// SocketCoin 按选项和需求等级给出 AQUA。601/602 用 500+20L，603 用固定 500。
func (r NextRuneRules) SocketCoin(option, reqLv int) (int, bool) {
	for _, s := range r.Socket {
		if s.Option != option {
			continue
		}
		if s.Hole == 0 {
			return s.Coin, true
		}
		return s.CoinBase + s.CoinPerLv*reqLv, true
	}
	return 0, false
}

// ComboQuote 只读组合表上的技能和倍率。结算不在这里加伤。
func (r NextRuneRules) ComboQuote(name string) (skill, coeff int, ok bool) {
	for _, c := range r.Combo {
		if c.Key != name {
			continue
		}
		return c.Skill, c.CoeffBP, true
	}
	return 0, 0, false
}

// Fit 检查孔序。基底若属于某一组，两孔都只能是该组；不属于任何组时，第一孔选定一组。
// 第二孔必须是同组的另一片。基础值每孔加一次。只有正序且基底在组合表内才记 Combo。
func (r NextRuneRules) Fit(base int, holes []int) (RuneLayout, bool) {
	if len(holes) > r.Rule.Sockets || len(holes) > 2 {
		return RuneLayout{}, false
	}
	if len(holes) > 0 && holes[0] >= FirstElven {
		return elvenFit(r, base, holes)
	}
	// decodeRunes verifies exactly three pairs of runes. Checking at
	// most two holes against six rows avoids rebuilding two maps on
	// every equipment snapshot. Each pair must use distinct letters.
	if len(holes) == 2 && holes[0] == holes[1] {
		return RuneLayout{}, false
	}
	out := RuneLayout{Group: groupForBase(r, base), Stats: make(map[string]int)}
	for _, id := range holes {
		var row *nextRuneRow
		for i := range r.Rune {
			if r.Rune[i].ID == id {
				row = &r.Rune[i]
				break
			}
		}
		if row == nil {
			return RuneLayout{}, false
		}
		if out.Group == "" {
			out.Group = row.Group
		}
		if row.Group != out.Group {
			return RuneLayout{}, false
		}
		out.Stats[row.Stat] += row.Value
	}
	if len(holes) == 2 {
		out.Combo = comboFor(r, base, holes)
	}
	return out, true
}

func groupForBase(r NextRuneRules, base int) string {
	for _, g := range r.Group {
		for _, k := range g.Bases {
			if k == base {
				return g.Key
			}
		}
	}
	return ""
}

func comboFor(r NextRuneRules, base int, holes []int) string {
	for _, c := range r.Combo {
		if !sameInts(c.Order, holes) {
			continue
		}
		for _, b := range c.Bases {
			if b == base {
				return c.Key
			}
		}
	}
	return ""
}
