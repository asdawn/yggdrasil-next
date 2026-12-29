package gate

// Numerical lab, never opens player data. Run with BALANCE_OUT pointing at
// an output directory. Each encounter reuses authoritative actors and formulas.
import (
	"encoding/csv"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"sort"
	"strconv"
	"testing"
)

type sample struct{ seconds, hurt, mana, actions, win float64 }

func (v sample) add(u sample) sample {
	return sample{v.seconds + u.seconds, v.hurt + u.hurt, v.mana + u.mana, v.actions + u.actions, v.win + u.win}
}
func (v sample) avg(n float64) sample {
	return sample{v.seconds / n, v.hurt / n, v.mana / n, v.actions / n, v.win / n}
}

// A stand-and-fight probe. Standard build spends 60% of points on the
// main axis and 40% on vitality. Untrained variant deliberately spends none.
func spar(job, lv int, m night.MobActor, seed int, skills, trained bool) sample {
	a := actor{job: job, sex: 2, level: lv}
	if job == 1 {
		a.sex = 1
	}
	if trained {
		axis, _ := progress.MainAxis(a.baseJob())
		a.invested[axis] = progress.Budget(lv) * 3 / 5
		a.invested[2] = progress.Budget(lv) - a.invested[axis]
		if job != 90 && lv > 1 {
			a.weaponBonus = 3 * max(1, lv-3)
		}
	}
	updateLimits(&a)
	attack, _ := a.attack()
	x, y := m.X-1, m.Y
	if job == 2 || job == 3 {
		x = m.X - 5
	}
	skill, _ := night.SkillOf(job*100 + 1)
	incoming, mp, hits, ready := 0, 0, 0, 0
	// Vary crit and the opening phase by seed. No teleport, potion or
	// assumed frontal bonus. Timings are in 20 Hz field ticks.
	for tick := 0; tick < 1200; tick++ {
		dmg := m.Tick(tick, x, y, a.arm, false, nil)
		dmg += m.Rockfall(x, y, a.arm) + m.PillarWave(x, y, a.arm)
		incoming += dmg
		if incoming >= a.maxHP {
			return sample{float64(tick+1) / 20, float64(incoming) / float64(a.maxHP), float64(mp), float64(hits), 0}
		}
		coeff := night.B
		if skills {
			coeff = skill.Coeff
		}
		if tick >= ready {
			if !night.BasicReach(job, x-m.X, y-m.Y) {
				x = m.X - 1
				y = m.Y
				continue
			}
			hits++
			if skills {
				mp += skill.Cost(a.maxMP)
			}
			for i := 0; i < 1 || (skills && i < len(skill.Segs)); i++ {
				crit := night.Basis(int64(1+seed), uint32(m.Level), tick+i, "crit") < 1000
				deal := night.Strike(attack, coeff, m.Armor, lv, night.B, crit, false, false)
				m.Hurt(tick, m.Incoming(x, y, deal))
				if m.HP <= 0 {
					end := tick + 4
					if skills {
						end = tick + skill.Wind + skill.Segs[i]
					}
					return sample{float64(end) / 20, float64(incoming) / float64(a.maxHP), float64(mp), float64(hits), 1}
				}
			}
			ready = tick + 20
			if skills {
				ready = tick + skill.Wind + skill.CD
			}
		}
	}
	return sample{60, float64(incoming) / float64(a.maxHP), float64(mp), float64(hits), 0}
}

func labCSV(t *testing.T, name string, cols ...string) func(...any) {
	f, err := os.Create(filepath.Join(os.Getenv("BALANCE_OUT"), name+".csv"))
	if err != nil {
		t.Fatal(err)
	}
	w := csv.NewWriter(f)
	if err = w.Write(cols); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		w.Flush()
		if w.Error() != nil {
			t.Error(w.Error())
		}
		if err := f.Close(); err != nil {
			t.Error(err)
		}
	})
	return func(args ...any) {
		if len(args) != len(cols) {
			t.Fatal(name, args)
		}
		row := []string{}
		for _, v := range args {
			if n, ok := v.(float64); ok {
				row = append(row, strconv.FormatFloat(n, 'f', 4, 64))
			} else {
				row = append(row, fmt.Sprint(v))
			}
		}
		if err := w.Write(row); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBalanceLab(t *testing.T) {
	dir := os.Getenv("BALANCE_OUT")
	if dir == "" {
		t.Skip("set BALANCE_OUT for the off-line numerical sweep")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	roster := night.Populate()
	zones := map[string][]night.MobActor{}
	mobs := []night.MobActor{}
	for _, m := range roster {
		if !night.OpenHunt(m.Zone) {
			continue
		}
		zones[m.Zone] = append(zones[m.Zone], m)
		if m.Slot == 0 {
			mobs = append(mobs, m)
		}
	}
	zone := labCSV(t, "distribution", "zone", "count", "minLv", "maxLv", "elite", "maxWithin6", "species")
	names := []string{}
	for key := range zones {
		names = append(names, key)
	}
	sort.Strings(names)
	for _, key := range names {
		v := zones[key]
		low, high, e, mx := 999, 0, 0, 0
		kinds := map[string]bool{}
		for _, m := range v {
			low = min(low, m.Level)
			high = max(high, m.Level)
			if m.Elite {
				e++
			}
			count := 0
			for _, o := range v {
				if cheb(o.X, o.Y, m.X, m.Y) <= 6 {
					count++
				}
			}
			mx = max(mx, count)
			kinds[m.Name] = true
		}
		zone(key, len(v), low, high, e, mx, len(kinds))
	}
	f := labCSV(t, "combat", "job", "zone", "monster", "lv", "elite", "mode", "seconds", "lostHP", "mana", "actions", "wins")
	for _, job := range []int{1, 2, 3, 90} {
		for _, m := range mobs {
			for mode := 0; mode < 3; mode++ {
				v := sample{}
				for i := 0; i < 16; i++ {
					v = v.add(spar(job, m.Level, m, 100+i, mode == 1, mode != 2))
				}
				v = v.avg(16)
				f(job, m.Zone, m.Name, m.Level, m.Elite, mode, v.seconds, v.hurt, v.mana, v.actions, v.win)
			}
		}
	}
	pace := labCSV(t, "pace", "job", "level", "zone", "mob", "mobLevel", "gap", "kills", "minutes", "singleSpawnGroupMinutes", "avgHPpct", "castCost", "casts", "win", "basicSeconds", "skillSeconds")
	for _, job := range []int{1, 2, 3, 90} {
		starter := map[int]string{1: "grassland", 2: "shadowmoor", 3: "greenmarch", 90: "grassland"}[job]
		for lv := 1; lv < 200; lv++ {
			best := math.MaxInt
			var chosen night.MobActor
			for _, m := range mobs {
				if m.Elite || (lv < 20 && parentOf(m.Zone) != starter) {
					continue
				}
				// Nearest level, preferring the higher level in a tie.
				gap := max(lv-m.Level, m.Level-lv) * 10
				if lv > m.Level {
					gap++
				}
				if gap < best {
					best, chosen = gap, m
				}
			}
			if best == math.MaxInt {
				t.Fatal("no targets", job, lv)
			}
			m := chosen
			matches := 0
			for _, o := range zones[m.Zone] {
				if o.Name == m.Name && o.Level == m.Level {
					matches++
				}
			}
			xp := progress.FieldXP(lv, m.Level, false)
			if job == 90 {
				xp *= 2
			}
			if xp <= 0 {
				t.Fatalf("zero xp %d %s", lv, m.Zone)
			}
			kills := float64(progress.Need(lv)) / float64(xp)
			skill, basic := sample{}, sample{}
			for seed := 20; seed < 28; seed++ {
				skill = skill.add(spar(job, lv, m, seed, true, true))
				basic = basic.add(spar(job, lv, m, seed, false, true))
			}
			skill = skill.avg(8)
			basic = basic.avg(8)
			// 2s for selecting/approaching the next target. The second estimate
			// waits on the entire group instead of moving between groups.
			per := skill.seconds + 2
			delay := map[byte]int{'M': 240, 'W': 220, 'S': 260, 'R': 300, 'B': 360}[m.Kind]
			pace(job, lv, m.Zone, m.Name, m.Level, best/10, kills, kills*per/60, kills*math.Max(per, (float64(delay)/20+skill.seconds)/float64(matches))/60, skill.hurt*100, skill.mana, skill.actions, skill.win, basic.seconds, skill.seconds)
		}
	}
	// Same random stream across revisions. Include guaranteed starter gear.
	econ := labCSV(t, "drops", "job", "level", "elite", "kills", "coin", "weapons", "armour", "life", "mana", "runes", "powder", "other", "sale")
	for _, job := range []int{1, 2, 3, 90} {
		for _, lv := range []int{1, 8, 20, 40, 70, 90, 110, 140, 180, 200} {
			for _, elite := range []bool{false, true} {
				a := actor{cid: 53, job: job, sex: 2, level: lv}
				if job == 1 {
					a.sex = 1
				}
				totals := [9]int{}
				const count = 10000
				for i := 1; i <= count; i++ {
					a.recordBeast()
					gold, grants := fieldRewards(&a, lv, elite, uint32(lv), i)
					totals[0] += gold
					for _, it := range grants {
						id := it.Tpl
						_, level, weapon := weaponInfo(id)
						switch {
						case weapon:
							totals[1]++
							if it.Bind == 0 {
								totals[8] += 30 + 10*level
							}
						case id < 2000000:
							totals[2]++
						case id >= 2100001 && id <= 2100003:
							totals[3]++
						case id >= 2100011 && id <= 2100013:
							totals[4]++
						case id >= 2000031 && id <= 2000036:
							totals[5]++
						case id == 2000008:
							totals[6]++
						default:
							totals[7]++
						}
					}
				}
				econ(job, lv, elite, count, totals[0], totals[1], totals[2], totals[3], totals[4], totals[5], totals[6], totals[7], totals[8])
			}
		}
	}
	t.Logf("tested %d public zones, %d spawns, %d spawn groups", len(zones), len(roster), len(mobs))
}
