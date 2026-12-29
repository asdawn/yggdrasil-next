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

// Only change the targeted area spells. In particular the single-target
// projectile, piercing line and melee attacks retain their own role.
type areaVariant struct{ power, delay, heal int }

func (v areaVariant) apply(s night.Skill) night.Skill {
	s = labVariant(2, s)
	if s.LocksArea() {
		s.Coeff = s.Coeff * v.power / 100
		s.CD = (s.CD*v.delay + 50) / 100
	}
	return s
}

type performanceKey struct{ lv, sex, pair int }
type performance struct {
	xp, net, downs, kills, negative int
}

func (v *performance) add(h hourSnapshot) {
	v.xp += h.xp
	v.net += h.coins + h.ref - h.supplies - h.wear
	v.downs += h.downs
	v.kills += h.kills
	if h.coins+h.sales-h.bought-h.wear-h.etch < 0 {
		v.negative++
	}
}
func relative(a, b int) float64 {
	if min(a, b) <= 0 {
		return 5
	}
	return float64(max(a, b)) / float64(min(a, b))
}
func (v performance) compare(other performance, lv, seeds int) (float64, float64, float64) {
	rx := 1.0
	if lv < 200 {
		rx = relative(v.xp, other.xp)
	}
	ry := relative(v.net, other.net)
	// Prefer staying well inside the limits, penalising the worst outliers
	// more strongly. Equal weights for each start level, sex and rune profile.
	score := math.Pow(rx-1, 2) + math.Pow(ry-1, 2) + 4*math.Pow(max(0, rx-1.15), 2) + 4*math.Pow(max(0, ry-1.20), 2)
	score += float64(v.negative) / float64(seeds)
	return rx, ry, score
}

func TestPerformanceSearch(t *testing.T) {
	out := os.Getenv("BALANCE_OUT")
	if out == "" || os.Getenv("BALANCE_SEARCH") == "" {
		t.Skip("set BALANCE_SEARCH to a multiple of 6")
	}
	seeds, err := strconv.Atoi(os.Getenv("BALANCE_SEARCH"))
	if err != nil || seeds < 6 || seeds%6 != 0 || seeds > 60 {
		t.Fatal("BALANCE_SEARCH must be a multiple of six in [6,60]")
	}
	if err = os.MkdirAll(out, 0755); err != nil {
		t.Fatal(err)
	}
	p, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	groups := labGroups()
	orders := []string{"ABC", "BCA", "CAB", "ACB", "CBA", "BAC"}
	write := labCSV(t, "area_search", "phase", "job", "powerPct", "cooldownPct", "healPct", "hours", "avgScore", "worstRX", "worstRY", "xpWithin", "xpBlocks", "yieldWithin", "yieldBlocks", "deaths", "kills", "cashLossHours")
	details := labCSV(t, "area_blocks", "phase", "job", "powerPct", "cooldownPct", "healPct", "level", "sex", "pair", "seeds", "xp", "net", "downs", "kills", "cashLossHours", "xpWarrior", "netWarrior", "rx", "ry")
	anchors := map[performanceKey]performance{}
	for _, job := range []int{2, 3} {
		goal := map[int]int{2: 4, 3: 2}[job]
		base := areaVariant{100, 100, goal}
		var options []areaVariant
		for _, power := range []int{100, 112, 124, 136, 148} {
			for _, delay := range []int{100, 75, 55} {
				for _, heal := range []int{goal, goal + 1, goal + 2} {
					options = append(options, areaVariant{power, delay, heal})
				}
			}
		}
		scores := map[areaVariant]float64{}
		for phase, levels := range [][]int{{35, 80, 120, 165, 200}, {140, 180}} {
			stage, count, offset := "train", seeds, 612001
			if phase == 1 {
				stage, count, offset = "validation", 2*seeds, 1928123
				sort.SliceStable(options, func(i, j int) bool { return scores[options[i]] < scores[options[j]] })
				options = options[:5:5]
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
			for idx, v := range options {
				worstX, worstY, loss := 1.0, 1.0, 0.0
				xCount, yCount, xGood, yGood, deaths, kills, negative := 0, 0, 0, 0, 0, 0, 0
				for _, lv := range levels {
					for sex := 1; sex <= 2; sex++ {
						for _, pair := range []int{0, 31} {
							key := performanceKey{lv, sex, pair}
							anchor, done := anchors[key]
							perf := performance{}
							for i := 0; i < count; i++ {
								seed := int64(offset + i*997)
								order := orders[i%6]
								if !done {
									anchor.add(runHour(t, p, groups, 1, sex, lv, seed, pair, i, order, nil, nil))
								}
								perf.add(runHour(t, p, groups, job, sex, lv, seed, pair, i, order, &v, nil))
							}
							anchors[key] = anchor
							rx, ry, score := perf.compare(anchor, lv, count)
							loss += score
							worstX = max(worstX, rx)
							worstY = max(worstY, ry)
							if lv < 200 {
								xCount++
								if rx <= 1.15 {
									xGood++
								}
							}
							yCount++
							if ry <= 1.2 {
								yGood++
							}
							deaths += perf.downs
							kills += perf.kills
							negative += perf.negative
							details(stage, job, v.power, v.delay, v.heal, lv, sex, pair, count, perf.xp, perf.net, perf.downs, perf.kills, perf.negative, anchor.xp, anchor.net, rx, ry)
						}
					}
				}
				scores[v] = loss / float64(yCount)
				write(stage, job, v.power, v.delay, v.heal, count*yCount, scores[v], worstX, worstY, xGood, xCount, yGood, yCount, deaths, kills, negative)
				if phase == 1 || idx%10 == 0 {
					t.Logf("%s role %d %d/%d %v loss %.4f worst %.3f %.3f", stage, job, idx+1, len(options), v, scores[v], worstX, worstY)
				}
			}
		}
	}
}
