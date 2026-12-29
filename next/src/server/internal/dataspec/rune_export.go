package dataspec

import (
	"fmt"
	"sort"
	"strings"
)

// ExportRuneSettings 把刻纹表写成客户端设置。权威仍是 runes.toml。
func ExportRuneSettings(r NextRuneRules) string {
	var b strings.Builder
	b.WriteString("# 由 dataspec.ExportRuneSettings 从 settings/dataspec_next/runes/runes.toml 转写。勿手改。\n")
	b.WriteString("class_name NextRuneSettings\n")
	b.WriteString("extends RefCounted\n\n")
	fmt.Fprintf(&b, "const SOCKETS := %d\n", r.Rule.Sockets)
	fmt.Fprintf(&b, "const QUALITY := %d\n", r.Rule.Quality)
	fmt.Fprintf(&b, "const BIND := %d\n", r.Rule.Bind)
	fmt.Fprintf(&b, "const POWDER := %d\n\n", r.Rule.Powder)
	b.WriteString("const RUNES := {\n")
	rows := append([]nextRuneRow(nil), r.Rune...)
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
	for _, row := range rows {
		fmt.Fprintf(&b, "  %d: {key=%q, name=%q, group=%q, stat=%q, value=%d},\n",
			row.ID, row.Key, row.Name, row.Group, row.Stat, row.Value)
	}
	b.WriteString("}\n\nconst GROUPS := {\n")
	groups := append([]nextRuneGroup(nil), r.Group...)
	sort.Slice(groups, func(i, j int) bool { return groups[i].Key < groups[j].Key })
	for _, g := range groups {
		fmt.Fprintf(&b, "  %q: %s,\n", g.Key, intsGD(g.Bases))
	}
	b.WriteString("}\n\nconst COMBOS := [\n")
	for _, c := range r.Combo {
		fmt.Fprintf(&b, "  {key=%q, group=%q, order=%s, bases=%s, skill=%d, radius=%d, coeff_bp=%d, extra_skill=%d, extra_ticks=%d, extend_ticks=%d, recheck=%d, shield_bp=%d, shield_ticks=%d, icd_ticks=%d, window_ticks=%d, same_rate_bp=%d, swap_bp=%d},\n",
			c.Key, c.Group, intsGD(c.Order), intsGD(c.Bases), c.Skill, c.Radius, c.CoeffBP, c.ExtraSkill, c.ExtraTicks,
			c.ExtendTicks, c.Recheck, c.ShieldBP, c.ShieldTicks, c.IcdTicks, c.WindowTicks, c.SameRateBP, c.SwapBP)
	}
	b.WriteString("]\n\nconst PRICES := {\n")
	sockets := append([]nextRuneSocket(nil), r.Socket...)
	sort.Slice(sockets, func(i, j int) bool { return sockets[i].Option < sockets[j].Option })
	for _, s := range sockets {
		ret := 0
		if s.ReturnRune {
			ret = 1
		}
		fmt.Fprintf(&b, "  %d: {hole=%d, powder=%d, coin_base=%d, coin_per_lv=%d, coin=%d, return_rune=%d},\n",
			s.Option, s.Hole, s.Powder, s.CoinBase, s.CoinPerLv, s.Coin, ret)
	}
	b.WriteString("}\n\nconst RECIPES := [\n")
	for _, rec := range r.Recipe {
		fmt.Fprintf(&b, "  {id=%d, coupon=%d, powder=%d, coin=%d, out=%s},\n",
			rec.ID, rec.Coupon, rec.Powder, rec.Coin, intsGD(rec.Out))
	}
	b.WriteString("]\n\n")
	b.WriteString("static func socket_coin(option: int, req_lv: int) -> int:\n")
	b.WriteString("\tvar row: Dictionary = PRICES.get(option, {})\n")
	b.WriteString("\tif row.is_empty():\n")
	b.WriteString("\t\treturn -1\n")
	b.WriteString("\tif int(row.hole) == 0:\n")
	b.WriteString("\t\treturn int(row.coin)\n")
	b.WriteString("\treturn int(row.coin_base) + int(row.coin_per_lv) * req_lv\n")
	return b.String()
}

func intsGD(v []int) string {
	parts := make([]string, len(v))
	for i, n := range v {
		parts[i] = fmt.Sprintf("%d", n)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}
