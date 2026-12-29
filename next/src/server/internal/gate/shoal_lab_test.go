package gate

import (
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"testing"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/repo"
)

// Schools of fish and jellyfish use six simultaneous bodies. Compare lighter
// individuals against the same population, patrols, rewards and other mobs.
type shoalVariant struct{ life, attack int }

func (v shoalVariant) mobs(names [2]string) [][]night.MobActor {
	groups := labGroups()
	for _, g := range groups {
		for i, m := range g {
			if m.Name != names[0] && m.Name != names[1] {
				continue
			}
			hp, _, atk := night.Mob(m.Level)
			g[i].HP = hp * v.life / 100
			g[i].Max = g[i].HP
			g[i].Atk = atk * v.attack / 100
		}
	}
	return groups
}

func TestShoalSearch(t *testing.T) {
	searchSea(t, "shoal", [2]string{"鱼群", "水母"}, [][]int{{120, 140}, {115, 118, 124, 136, 144}}, 0)
}

// Four fast attackers share a level band but never share the six-body pool.
func TestReefSearch(t *testing.T) {
	searchSea(t, "reef", [2]string{"鳐群", "海蛇"}, [][]int{{124, 127}, {121, 123, 125, 128, 130}}, 1900000)
}

func searchSea(t *testing.T, group string, names [2]string, bands [][]int, offset int) {
	out := os.Getenv("BALANCE_OUT")
	if out == "" || os.Getenv("BALANCE_SHOAL") == "" {
		t.Skip("numerical aquatic swarm search")
	}
	seeds, err := strconv.Atoi(os.Getenv("BALANCE_SHOAL"))
	if err != nil || seeds < 6 || seeds > 60 || seeds%6 != 0 {
		t.Fatal("choose a multiple of six seeds")
	}
	if err = os.MkdirAll(out, 0755); err != nil {
		t.Fatal(err)
	}
	p, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	orders := []string{"ABC", "BCA", "CAB", "ACB", "CBA", "BAC"}
	write := labCSV(t, group+"_search", "phase", "hpPct", "attackPct", "seeds", "hours", "blocks", "score", "worstRX", "worstRY", "failXP", "failYield", "deaths", "kills", "cashLossHours")
	details := labCSV(t, group+"_blocks", "phase", "hpPct", "attackPct", "level", "sex", "pair", "seeds", "rx", "ry", "xp1", "xp2", "xp3", "net1", "net2", "net3", "downs1", "downs2", "downs3")
	var options []shoalVariant
	for _, hp := range []int{100, 95, 90, 85, 80, 75, 70, 65} {
		for _, atk := range []int{100, 85, 70} {
			options = append(options, shoalVariant{hp, atk})
		}
	}
	ranks := map[shoalVariant]float64{}
	for phase, levels := range bands {
		name, n, first := "train", seeds, 612001
		if phase == 1 {
			name, n, first = "validation", seeds*2, 3230001
			sort.SliceStable(options, func(i, j int) bool { return ranks[options[i]] < ranks[options[j]] })
			options = options[:4:4]
			base := shoalVariant{100, 100}
			found := false
			for _, v := range options {
				if v == base {
					found = true
				}
			}
			if !found {
				options = append(options, base)
			}
		}
		for _, v := range options {
			groups := v.mobs(names)
			total, worstX, worstY := 0.0, 1.0, 1.0
			blocks, downs, kills, neg, badX, badY := 0, 0, 0, 0, 0, 0
			for _, lv := range levels {
				for sex := 1; sex <= 2; sex++ {
					for _, pair := range []int{0, 31} {
						var res [3]performance
						for i := 0; i < n; i++ {
							seed := int64(first + offset + i*997)
							for job := 1; job <= 3; job++ {
								h := runHour(t, p, groups, job, sex, lv, seed, pair, i, orders[i%6], nil, nil)
								res[job-1].add(h)
							}
						}
						a, b, c := res[0], res[1], res[2]
						rx := relative(max(a.xp, b.xp, c.xp), min(a.xp, b.xp, c.xp))
						ry := relative(max(a.net, b.net, c.net), min(a.net, b.net, c.net))
						if rx > 1.15 {
							badX++
						}
						if ry > 1.20 {
							badY++
						}
						worstX = max(worstX, rx)
						worstY = max(worstY, ry)
						neg += a.negative + b.negative + c.negative
						downs += a.downs + b.downs + c.downs
						kills += a.kills + b.kills + c.kills
						total += math.Pow(rx-1, 2) + math.Pow(ry-1, 2) + 8*math.Pow(max(0, rx-1.15), 2) + 8*math.Pow(max(0, ry-1.2), 2)
						blocks++
						details(name, v.life, v.attack, lv, sex, pair, n, rx, ry, a.xp, b.xp, c.xp, a.net, b.net, c.net, a.downs, b.downs, c.downs)
					}
				}
			}
			hours := n * blocks * 3
			// Discourage trivial packs and avoid unnecessary stat changes.
			ranks[v] = total/float64(blocks) + float64(neg)/float64(hours) + 0.0002*float64(200-v.life-v.attack) + .005*max(0, 3-float64(downs)/float64(hours))
			write(name, v.life, v.attack, n, hours, blocks, ranks[v], worstX, worstY, badX, badY, downs, kills, neg)
			if phase > 0 {
				t.Logf("%s %v loss %.4f worst %.4f / %.4f  outside %d / %d", name, v, ranks[v], worstX, worstY, badX, badY)
			}
		}
	}
}

// Isolate the two ranged opponents in the last hunt. Keep rewards, number
// of spawns, armour and player values unchanged for every treatment.
type throneTrial struct{ priestHP, priestAttack, guardAttack int }

func (v throneTrial) groups() [][]night.MobActor {
	g := labGroups()
	for _, pack := range g {
		for i, m := range pack {
			if m.Zone != "wasteland.throne" {
				continue
			}
			hp, _, atk := night.Mob(m.Level)
			switch m.Name {
			case "祭司":
				pack[i].HP = hp * v.priestHP / 100
				pack[i].Max = pack[i].HP
				pack[i].Atk = atk * v.priestAttack / 100
			case "禁军":
				pack[i].Atk = (atk * 150 / 100) * v.guardAttack / 100
			}
		}
	}
	return g
}

func TestThroneTrial(t *testing.T) {
	out := os.Getenv("BALANCE_OUT")
	if out == "" || os.Getenv("BALANCE_THRONE") != "1" {
		t.Skip("endgame validation")
	}
	if err := os.MkdirAll(out, 0755); err != nil {
		t.Fatal(err)
	}
	p, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	orders := []string{"ABC", "BCA", "CAB", "ACB", "CBA", "BAC"}
	write := labCSV(t, "throne", "phase", "priestHP", "priestAtk", "guardAtk", "level", "sex", "profile", "seeds", "xpRatio", "yieldRatio", "net1", "net2", "net3", "downs1", "downs2", "downs3", "lossHours")
	var variants []throneTrial
	for _, h := range []int{100, 90, 80, 70} {
		for _, a := range []int{100, 85, 70} {
			for _, b := range []int{100, 90} {
				variants = append(variants, throneTrial{h, a, b})
			}
		}
	}
	loss := map[throneTrial]float64{}
	for phase := 0; phase < 2; phase++ {
		bands := []int{200}
		sexes, profiles, base := []int{1}, []int{99}, 15901213
		if phase == 1 {
			sort.SliceStable(variants, func(i, j int) bool { return loss[variants[i]] < loss[variants[j]] })
			variants = append(variants[:2:2], throneTrial{100, 100, 100})
			bands = []int{195, 200}
			sexes, profiles, base = []int{1, 2}, []int{0, 31, 99}, 16539001
		}
		for _, v := range variants {
			groups := v.groups()
			for _, lv := range bands {
				for _, sex := range sexes {
					for _, profile := range profiles {
						var stats [3]performance
						for i := 0; i < 18; i++ {
							for job := 1; job <= 3; job++ {
								pair := profile
								if pair == 99 {
									pair = []int{0, 33, 35, 31}[job]
								}
								h := runHour(t, p, groups, job, sex, lv, int64(base+701*i), pair, i/6, orders[i%6], nil, nil)
								stats[job-1].add(h)
							}
						}
						a, b, c := stats[0], stats[1], stats[2]
						ry := relative(max(a.net, b.net, c.net), min(a.net, b.net, c.net))
						rx := 0.0
						if lv < 200 {
							rx = relative(max(a.xp, b.xp, c.xp), min(a.xp, b.xp, c.xp))
						}
						loss[v] = ry + 0.00085*float64(300-v.priestHP-v.priestAttack-v.guardAttack)
						write(phase, v.priestHP, v.priestAttack, v.guardAttack, lv, sex, profile, 18, rx, ry, a.net, b.net, c.net, a.downs, b.downs, c.downs, a.negative+b.negative+c.negative)
					}
				}
			}
			t.Logf("phase %d variant %v loss %.4f", phase, v, loss[v])
		}
	}
}
