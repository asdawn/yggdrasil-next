package gate

import (
	"os"
	"testing"
)

// Compare deliberate combo use with the original direct-click policies.
// Every plan uses the same gear, targets and source of potion purchases.
func TestAssassinStrategyLab(t *testing.T) {
	if os.Getenv("BALANCE_OUT") == "" || os.Getenv("BALANCE_COMBO") != "1" {
		t.Skip("set BALANCE_COMBO and BALANCE_OUT")
	}
	p := atlasPack(t)
	write := labCSV(t, "assassin", "zone", "level", "plan", "policy", "batch", "seed", "ticks", "kills", "deaths", "timeouts", "xp", "net", "basic", "s1", "s2", "s3", "s4", "s5", "s6")
	for _, g := range circuitGraphs(t, p) {
		if g.level < 80 {
			continue
		}
		for batch, base := range []int{1702741, 251091} {
			for i := 0; i < 6; i++ {
				seed := base + 29*i
				for _, plan := range []string{"direct", "two", "smoke"} {
					e := labSetup(p.Runes, 5, g.level, g.level, 60, 0, int64(seed))
					e.a.zoneKey, e.policy = g.zone, i%3
					switch plan {
					case "two":
						e.scoreSkill = func(no, points, score int) int {
							if no >= 5 && points < 2 {
								return 0
							}
							return score
						}
					case "smoke":
						e.scoreSkill = func(no, points, score int) int {
							if points == 0 && no >= 5 {
								return 0
							}
							if points == 0 && no == 2 || points > 0 && no >= 5 {
								return score * 100
							}
							return score
						}
					}
					runCircuit(t, g, &e, 1, map[int]bool{})
					write(g.zone, g.level, plan, e.policy, string("AB"[batch]), seed, e.now, e.kills, e.downs, e.aborts, e.xpEarned, e.coins+e.sale-e.buy-e.wear, e.use[0], e.use[1], e.use[2], e.use[3], e.use[4], e.use[5], e.use[6])
				}
			}
		}
	}
}
