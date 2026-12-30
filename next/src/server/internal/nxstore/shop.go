package nxstore

const (
	TownScroll  = 2100030
	ScrollPrice = 80
)

// SmithPrice is the allowlist for purchases, independent of client filters.
// The shop has white basics only. Weapons cost more than their resale price.
func SmithPrice(tpl int) (int, bool) {
	lv := tpl % 1000
	if lv != 1 && lv != 10 && lv != 25 {
		return 0, false
	}
	switch f := tpl / 1000; {
	case f >= 1001 && f <= 1005, f >= 1021 && f <= 1023:
		return 160 + 80*lv, true
	case f >= 1011 && f <= 1015:
		return 110 + 60*lv, true
	case f >= 1031 && f <= 1035, f >= 1041 && f <= 1045, f >= 1051 && f <= 1055:
		return 90 + 50*lv, true
	}
	return 0, false
}
