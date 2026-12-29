package gate

import (
	"os"
	"testing"

	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
)

func TestTowerPayoutTable(t *testing.T) {
	first := [...]int{6, 6, 15, 10, 8, 15, 8, 10, 15, 24}
	repeat := [...]int{4, 4, 8, 4, 4, 4, 4, 4, 4, 5}
	if len(atlas.Floors) != progress.TowerHeight || len(first) != progress.TowerHeight {
		t.Fatal("tower height differs from the encounter atlas")
	}
	for level := 1; level <= 200; level++ {
		for i, f := range atlas.Floors {
			base := progress.FieldXP(level, f.Level, false)
			if progress.TowerXP(level, i+1, true) != base*first[i] || progress.TowerXP(level, i+1, false) != base*repeat[i] {
				t.Fatal("tower payout", level, i+1, f.Level)
			}
		}
	}
}

// A paired, fixed-level replay. All payouts see exactly the same hits,
// cooldowns, healing and deaths. Split pulls follow the encounter atlas lab.
// The pressure case pulls all enemies in a wave at once, uses gear at 70% of
// the player's level and brings no potions. Neither case simulates hazard
// damage, detours in combat or hunting reinforcements. Travel is a separate
// estimate through the actual anchors at the default running speed.
func TestTowerExperienceLab(t *testing.T) {
	if os.Getenv("BALANCE_TOWER") != "1" || os.Getenv("BALANCE_OUT") == "" {
		t.Skip("set BALANCE_TOWER=1 and BALANCE_OUT for paired tower replays")
	}
	p := atlasPack(t)
	write := labCSV(t, "tower", "level", "card", "seed", "pressure", "floor", "walkTicks", "fightTicks", "won", "down", "kills", "oldXP", "sealedXP", "priorOld", "priorSealed", "repeatXP", "priorRepeat")
	type floor struct {
		pulls [2][][]night.MobActor
		walk  int
		count int
	}
	floors := make([]floor, len(atlas.Floors))
	for i, f := range atlas.Floors {
		row := &floors[i]
		last := 0
		for _, p := range f.Anchors {
			last = max(last, p.Tick)
		}
		r := towerRun{number: i + 1, ready: true}
		for ; r.age <= last; r.age++ {
			start := len(r.mobs)
			r.wave()
			if len(r.mobs) == start {
				continue
			}
			row.pulls[1] = append(row.pulls[1], r.mobs[start:])
			for _, p := range f.Anchors {
				if p.Tick != r.age || p.Solo == 0 {
					continue
				}
				row.pulls[0] = append(row.pulls[0], r.mobs[start:start+p.Solo])
				start += p.Solo
			}
		}
		row.count = len(r.mobs)
		origin := f.Spawn
		stops := append([][2]int{f.Ready}, f.Points...)
		for _, dest := range append(stops, f.Exit) {
			steps, ok := route(f.grid, origin[0], origin[1], dest[0], dest[1], "tower")
			if !ok {
				t.Fatalf("floor %d cannot reach %+v", i+1, dest)
			}
			cost := 0
			for _, step := range steps {
				cost += step.cost
			}
			row.walk += (cost + stepMilli - 1) / stepMilli
			origin = dest
		}
	}
	for _, lv := range []int{90, 95, 100, 105, 110, 115, 120} {
		for _, card := range fieldCards {
			for pressure := 0; pressure <= 1; pressure++ {
				for seed := 0; seed < 24; seed++ {
					gear := lv
					if pressure != 0 {
						gear = lv * 7 / 10
					}
					e := labLoadout(p.Runes, card, lv, gear, 60, 0, 0, int64(470113+seed*37), true)
					e.policy = seed % 3
					e.a.mapKey = "tower"
					if pressure != 0 {
						e.a.pots.HPUntil, e.a.pots.MPUntil = 100000, 100000
					}
					paid, replay := 0, 0
					for i, row := range floors {
						e.a.changeFloor(i + 1)
						e.now += row.walk
						start, kills, old := e.now, e.kills, e.xpEarned
						for _, pack := range row.pulls[pressure] {
							e.fight(pack, true)
							if e.downs+e.aborts > 0 {
								break
							}
						}
						won := e.downs+e.aborts == 0
						gain, repeat := 0, 0
						if won {
							if e.kills-kills != row.count {
								t.Fatal("missed combatants", lv, card, i+1)
							}
							gain = progress.TowerXP(lv, i+1, true)
							repeat = progress.TowerXP(lv, i+1, false)
							if e.a.job == 90 {
								gain *= 2
								repeat *= 2
							}
						}
						write(lv, card, seed, pressure, i+1, row.walk, e.now-start-400*e.downs, won, e.downs, e.kills-kills, e.xpEarned-old, gain, old, paid, repeat, replay)
						paid += gain
						replay += repeat
						if !won {
							break
						}
					}
				}
			}
		}
	}
}
