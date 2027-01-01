package night

import "reliquia/server/internal/next/attire"

// BasicProfile returns the interval in 50 ms ticks and reach in milli-cells.
// A zero reach inherits the job's default. Spells keep their own profiles.
func BasicProfile(tpl int) (int, int) {
	if tpl == 1074040 {
		return 22, 6800
	}
	switch attire.Family(tpl) {
	case 1001:
		return 20, 1750
	case 1002:
		return 20, 6000
	case 1003:
		return 20, 5000
	case 1021:
		return 24, 2050
	case 1022:
		return 17, 5000
	case 1023:
		return 22, 6800
	case 1005:
		return 17, 1500
	case 1004:
		return 21, 5200
	}
	return 20, 0
}

func WeaponReach(job, tpl, dx, dy int) bool {
	_, reach := BasicProfile(tpl)
	if reach == 0 {
		return BasicReach(job, dx, dy)
	}
	return milliHit(dx, dy, reach)
}

func BasicDamage(raw, ticks int) int {
	if raw <= 0 {
		return 0
	}
	return max(1, (raw*ticks+10)/20)
}
