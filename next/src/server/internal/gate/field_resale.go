package gate

import "reliquia/server/internal/next/attire"

import "reliquia/server/internal/nxstore"

// Extra offers in the potion shop are limited to common field drops.
// Keep starter, upgraded, inscribed, named and legacy set items out.
// The existing main hand and potion quotes have a different price table.
func fieldResale(h nxstore.Holding) (int, bool) {
	family, level := h.Tpl/1000, h.Tpl%1000
	if h.Container != nxstore.BoxBag || h.Bind != 0 || h.Qty != 1 || h.Plus != 0 || h.Rune1 != 0 || h.Rune2 != 0 ||
		level < 1 || level > 200 || h.MaxDur != 1000 || h.Dur < 0 || h.Dur > h.MaxDur {
		return 0, false
	}
	allowed := false
	switch {
	case family >= 1011 && family <= 1015:
		allowed = h.Grade == 1
	case family >= 1031 && family <= 1035, family >= 1041 && family <= 1045, family >= 1051 && family <= 1055,
		family == 1061, family == 1062:
		allowed = h.Grade == 1 || h.Grade == 2
	case family == 1064:
		allowed = h.Grade == 2
	}
	if !allowed {
		return 0, false
	}
	// Match an intact weapon at the same level. A broken piece retains
	// half that value. Round down once, after applying wear.
	return (50 + 20*level) * (h.MaxDur + h.Dur) / (2 * h.MaxDur), true
}

// Extra unbound stock offered by the gridded city shops. Named quest
// pieces, equipped items, gold tokens and personal rewards never enter it.
func merchantResale(h nxstore.Holding) (int, bool) {
	if price, ok := fieldResale(h); ok {
		return price, true
	}
	if h.Container != nxstore.BoxBag || h.Bind != 0 || h.Qty < 1 {
		return 0, false
	}
	if h.Tpl >= 2000001 && h.Tpl <= 2000012 || h.Tpl >= 2000021 && h.Tpl <= 2000023 || h.Tpl >= 2000031 && h.Tpl <= 2000036 {
		return 10, true
	}
	f, lv := h.Tpl/1000, h.Tpl%1000
	if h.Qty != 1 || h.Grade < 1 || h.Grade > 7 || lv < 1 || lv > 200 || h.MaxDur != 1000 || h.Dur < 0 || h.Dur > h.MaxDur {
		return 0, false
	}
	if attire.Has(h.Tpl) || f >= 1011 && f <= 1016 || f >= 1031 && f <= 1035 || f >= 1041 && f <= 1045 || f >= 1051 && f <= 1055 || f >= 1061 && f <= 1064 {
		return (50 + 20*lv) * (h.MaxDur + h.Dur) / (2 * h.MaxDur), true
	}
	return 0, false
}
