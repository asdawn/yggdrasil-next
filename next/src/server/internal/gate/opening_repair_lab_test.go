package gate

import (
	"os"
	"testing"

	"reliquia/server/internal/next/night"
	"reliquia/server/internal/nxstore"
)

// Compare the level of each early zone with neighbouring player levels.
// For both loadouts, test claiming books at the level gate and never
// claiming any. Keep the same seeds, equipment and three selection policies.
func TestOpeningRepairLab(t *testing.T) {
	dir := os.Getenv("BALANCE_OUT")
	kind := os.Getenv("BALANCE_OPENING_REPAIRS")
	if dir == "" || kind != "1" && kind != "snow" {
		t.Skip("opening repair and skill book controls")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	p := atlasPack(t)
	write := labCSV(t, "cost", "focus", "zone", "level", "trial", "card", "seed", "policy", "mins", "xp", "net", "coins", "resale", "repairs", "reds", "blues", "kill", "deaths", "timeouts", "arm", "hp", "mp", "basic", "s1", "s2", "s3")
	base, confirm, seeds := 251091, 1702741, 6
	modes := []string{"untrained", "start", "full", "minimal"}
	if kind == "snow" {
		// Limit the expanded sample to the initial skill, with a white
		// offhand, three accessories and all available mastery tiers.
		base, confirm, seeds = 119935813, 432014831, 90
		modes = []string{"minimal"}
	}
	if os.Getenv("BALANCE_CONFIRM") == "1" {
		base = confirm
	}
	for _, g := range circuitGraphs(t, p) {
		var levels []int
		switch g.zone {
		case "grassland.farm", "grassland.ravine", "grassland.quarry", "greenmarch.trail", "shadowmoor.trail", "cave.well":
			if kind == "1" {
				for lv := max(1, g.level-5); lv <= min(25, g.level+5); lv++ {
					levels = append(levels, lv)
				}
			}
		case "frostvalley.foot":
			if kind == "snow" {
				levels = []int{47}
			}
		case "frostvalley.drift":
			if kind == "snow" {
				levels = []int{53, 58, 60}
			}
		}
		for _, lv := range levels {
			for _, mode := range modes {
				extras := mode == "full" || mode == "minimal"
				for _, card := range fieldCards[:6] {
					for i := range seeds {
						seed := int64(base + i*29)
						e := labLoadout(p.Runes, card, lv, lv, 60, 0, 0, seed, extras)
						e.a.zoneKey, e.policy = g.zone, i%3
						if kind == "snow" {
							e.a.training.Skills[0] = 1500
						}
						if extras {
							e.a.training.Gear, e.a.training.Job = 3000, 12000
							for slot, family := range [...]int{1061, 1061, 1062} {
								e.a.addAccessory(nxstore.Holding{Container: nxstore.BoxEquip, Slot: 8 + slot, Tpl: family*1000 + lv, Qty: 1, Grade: night.QGreen, MaxDur: 1000, Dur: 1000})
							}
							updateLimits(&e.a)
							e.a.hp, e.a.mp = e.a.maxHP, e.a.maxMP
						}
						e.afterLoot = priceExtraFieldDrops
						e.audit = &impactAudit{}
						if mode == "start" || mode == "minimal" {
							e.audit.name = "untrained"
						}
						runCircuit(t, g, &e, 1, map[int]bool{})
						if extras && lv > 20 {
							e.wear += 3 * 20 * repairUnit(lv) * e.downs
						}
						if e.audit.spend[0]+e.audit.spend[1] != e.buy {
							t.Fatal("supply total", mode, card, seed)
						}
						write(labFocus, g.zone, lv, mode, card, seed, e.policy, float64(e.now)/1200, e.xpEarned, e.coins+e.sale-e.wear-e.buy,
							e.coins, e.sale, e.wear, e.audit.spend[0], e.audit.spend[1], e.kills, e.downs, e.aborts, e.a.arm, e.a.maxHP, e.a.maxMP, e.use[0], e.use[1], e.use[2], e.use[3])
					}
				}
			}
		}
	}
}
