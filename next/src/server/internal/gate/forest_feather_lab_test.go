package gate

import (
	"os"
	"testing"

	"reliquia/server/internal/next/night"
	"reliquia/server/internal/nxstore"
)

func TestForestFeatherLab(t *testing.T) {
	if os.Getenv("BALANCE_OUT") == "" || os.Getenv("BALANCE_FEATHER") != "1" {
		t.Skip("optional forest routes")
	}

	p := atlasPack(t)
	write := labCSV(t, "feather", "batch", "focus", "zone", "card", "seed", "level", "armour", "minutes", "kills", "deaths", "timeouts", "xp", "net", "powder", "feather", "firstSetMin")
	for _, g := range circuitGraphs(t, p) {
		if g.zone != "elfwood.grove" && g.zone != "elfwood.blight" {
			continue
		}
		if len(atlas.Drops[g.zone]) != 2 {
			t.Fatal(g.zone, atlas.Drops[g.zone])
		}
		for _, card := range fieldCards {
			for batch, base := range []int{251091, 1702741} {
				for seed := 0; seed < 6; seed++ {
					for _, armour := range []int{0, 13} {
						if armour > 0 && (g.level < 80 || card == 90 || card == 25) {
							continue
						}
						e := labSetup(p.Runes, card, g.level, g.level, 60, 0, int64(base+seed*29))
						e.a.arm += armour
						e.a.zoneKey = g.zone
						e.a.training.Gear, e.a.training.Job = 3000, 12000
						e.policy = seed % 3
						feathers, firstSet := 0, 0
						e.afterLoot = func(e *expeditionLab, items []night.Grant) {
							for _, it := range items {
								if it.Tpl == nxstore.ForestFeather {
									feathers++
								}
							}
							if firstSet == 0 && feathers >= 3 && e.powder >= 4 && e.coins+e.sale-e.buy-e.wear >= 10000 {
								firstSet = e.now
							}
						}
						runCircuit(t, g, &e, 1, map[int]bool{})
						write(batch, os.Getenv("BALANCE_FOCUS"), g.zone, card, seed, g.level, armour, float64(e.now)/1200, e.kills, e.downs, e.aborts, e.xpEarned, e.coins+e.sale-e.buy-e.wear, e.powder, feathers, float64(firstSet)/1200)
					}
				}
			}
		}
	}
}
