package gate

import (
	"os"
	"strconv"
	"testing"
)

// Compare the two zones where single-target play first exceeded the
// 20% cash spread goal. Keep both seed sets and all three rotations.
func TestTargetEconomyLab(t *testing.T) {
	out := os.Getenv("BALANCE_OUT")
	if out == "" || os.Getenv("BALANCE_TARGETS") == "" {
		t.Skip("set BALANCE_TARGETS and BALANCE_OUT for the target economy audit")
	}
	seeds, err := strconv.Atoi(os.Getenv("BALANCE_TARGETS"))
	if err != nil || seeds < 6 || seeds > 120 || seeds%3 != 0 {
		t.Fatal("BALANCE_TARGETS must be a multiple of 3 in 6..120")
	}
	if err = os.MkdirAll(out, 0755); err != nil {
		t.Fatal(err)
	}
	p := atlasPack(t)
	write := labCSV(t, "targets", "zone", "focus", "mode", "batch", "card", "iteration", "seed", "policy",
		"ticks", "travel", "wait", "pickup", "packs", "kills", "deaths", "timeouts", "actions", "switches",
		"coins", "sales", "hpCost", "mpCost", "repairs", "deathCost", "net", "xp", "warnings", "steps")
	bindings := labCSV(t, "target-skills", "zone", "focus", "batch", "card", "iteration", "seed", "bound",
		"ticks", "kills", "deaths", "timeouts", "basic", "attempts", "commits", "hits", "mana", "hpCost", "mpCost", "net")
	for _, g := range circuitGraphs(t, p) {
		modes := []string{"small"}
		var boundCard int
		switch g.zone {
		case "frostvalley.grotto":
			boundCard = 3
			modes = append(modes, "matched", "evade", "bind1", "bind2", "bind3", "bind4")
		case "grassland.quarry":
			boundCard = 2
			modes = append(modes, "lifeHalf", "manaQuarter", "bothLater", "bind1", "bind2", "bind3")
		default:
			continue
		}
		for batch, base := range []int{1702741, 251091} {
			for _, mode := range modes {
				bound := 0
				if len(mode) == 5 && mode[:4] == "bind" {
					bound = int(mode[4] - '0')
				}
				for _, card := range fieldCards {
					job, _ := labIdentity(card)
					if job == 90 || bound > 0 && card != boundCard {
						continue // hero progression is not included in the spread
					}
					for i := 0; i < seeds; i++ {
						seed := base + i*29
						e := labSetup(p.Runes, card, g.level, g.level, 60, 0, int64(seed))
						e.a.zoneKey, e.policy = g.zone, i%3
						e.matchDeficit = mode == "matched"
						e.audit = &impactAudit{
							name: mode, bound: bound,
							laterHP: mode == "lifeHalf" || mode == "bothLater",
							laterMP: mode == "manaQuarter" || mode == "bothLater",
						}
						key := parentOf(g.zone)
						ev := bossEvasion{key: key, grid: p.Terrain[key]}
						if mode == "evade" {
							e.evasion = &ev
						}
						stats := runCircuit(t, g, &e, 1, map[int]bool{})
						if e.audit.spend[0]+e.audit.spend[1] != e.buy || labFocus && e.audit.switches > 0 {
							t.Fatal("inconsistent accounting or focus", g.zone, card, seed)
						}
						// Fixed-level lab equipment is one weapon and five
						// armour pieces. A down costs 2% of their durability.
						penalty := 0
						if g.level > 20 {
							penalty = e.downs * 6 * 20 * repairUnit(g.level)
						}
						if penalty > e.wear {
							t.Fatal("penalty exceeds all repairs")
						}
						if bound > 0 {
							if e.use[bound] == 0 || e.use[bound]+e.use[0] != e.audit.actions || e.audit.hits[bound] > e.audit.commits[bound] {
								t.Fatal("invalid fixed-skill run", card, bound, seed)
							}
							bindings(g.zone, labFocus, "AB"[batch:batch+1], card, i, seed, bound, e.now, e.kills, e.downs, e.aborts,
								e.use[0], e.use[bound], e.audit.commits[bound], e.audit.hits[bound], e.audit.mana[bound],
								e.audit.spend[0], e.audit.spend[1], e.coins+e.sale-e.buy-e.wear)
							continue
						}
						write(g.zone, labFocus, mode, "AB"[batch:batch+1], card, i, seed, e.policy,
							e.now, stats.travel, stats.wait, stats.pickup, stats.packs, e.kills, e.downs, e.aborts, e.audit.actions, e.audit.switches,
							e.coins, e.sale, e.audit.spend[0], e.audit.spend[1], e.wear-penalty, penalty, e.coins+e.sale-e.buy-e.wear, e.xpEarned, ev.warnings, ev.steps)
					}
				}
			}
		}
	}
}
