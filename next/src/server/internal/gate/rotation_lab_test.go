package gate

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/repo"
)

type rotationCase struct {
	first, second, third, fourth int
}

func (v rotationCase) apply(s night.Skill) night.Skill {
	if x := [7]int{0, v.first, v.second, v.third, v.fourth}[s.No]; x > 0 {
		s.Coeff = x
	}
	return s
}
func rotations(job int) []rotationCase {
	var result []rotationCase
	var sets [][]int
	switch job {
	case 1:
		sets = [][]int{{13500}, {11800, 12700, 13600}, {14500, 15000, 15500, 16500}, {0}}
	case 2:
		sets = [][]int{{13200}, {11200, 12700, 13800}, {18500, 19800, 21000}, {11800, 12700, 13800}}
	case 3:
		sets = [][]int{{12800}, {4400, 4700, 5100}, {11500, 13200, 14400}, {0}}
	case 90:
		sets = [][]int{{7500, 8000, 8500, 9000}, {0}, {0}, {15000, 16500, 18000, 19500}}
	}
	for _, i := range sets[0] {
		for _, j := range sets[1] {
			for _, k := range sets[2] {
				for _, l := range sets[3] {
					result = append(result, rotationCase{i, j, k, l})
				}
			}
		}
	}
	return result
}

type labResult struct {
	counts                                   [7]int
	runs, down, loss, seconds, kills, failed float64
}

func (s *labResult) add(e *expeditionLab) {
	s.runs++
	s.down += float64(e.downs)
	s.kills += float64(e.kills)
	s.seconds += float64(e.now) / 20
	s.failed += float64(e.aborts)
	if e.coins+e.sale < e.wear+e.buy {
		s.loss++
	}
	for i, n := range e.use {
		s.counts[i] += n
	}
}
func (s labResult) share() float64 {
	total, peak := 0, 0
	for _, n := range s.counts[1:] {
		total += n
		peak = max(peak, n)
	}
	return float64(peak) / float64(max(1, total))
}
func (s labResult) score() float64 {
	// A pack-fighting build should not be forced into one skill. Preserve some
	// danger; penalise net losing runs, timeouts and high outlier death counts.
	return math.Abs(s.down/s.runs-1.8)*1.5 + 5*s.loss/s.runs + 20*s.failed/s.runs + math.Max(0, s.share()-.70)*10 + .25*s.seconds/math.Max(1, s.kills)
}

func TestRotationSearch(t *testing.T) {
	out := os.Getenv("BALANCE_OUT")
	if out == "" {
		t.Skip("offline only")
	}
	if err := os.MkdirAll(out, 0755); err != nil {
		t.Fatal(err)
	}
	pack, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	write := labCSV(t, "rotations", "phase", "job", "coeff1", "coeff2", "coeff3", "coeff4", "score", "groups", "kills", "deaths", "netLossRuns", "timeouts", "s1", "s2", "s3", "s4", "topShare")
	groups := [][]night.MobActor{}
	for _, m := range night.Populate() {
		if !night.OpenHunt(m.Zone) {
			continue
		}
		if m.Slot == 0 {
			groups = append(groups, nil)
		}
		groups[len(groups)-1] = append(groups[len(groups)-1], m)
	}
	for _, job := range []int{1, 2, 3, 90} {
		vv := rotations(job)
		scores := map[rotationCase]float64{}
		for split, levels := range [][]int{{35, 70, 100, 115, 140, 185}, {25, 50, 85, 95, 125, 155, 165, 199}} {
			if split > 0 {
				sort.SliceStable(vv, func(i, j int) bool { return scores[vv[i]] < scores[vv[j]] })
				// Only evaluate the highest ranked and the current live set on holdout.
				vv = append(vv[:1:1], rotationCase{})
			}
			for _, v := range vv {
				result := labResult{}
				for _, lv := range levels {
					var pool [][]night.MobActor
					for _, g := range groups {
						if max(lv-g[0].Level, g[0].Level-lv) <= 5 {
							pool = append(pool, g)
						}
					}
					if len(pool) == 0 {
						t.Fatal("empty pool", lv)
					}
					for policy := 0; policy < 3; policy++ {
						for runes := 0; runes < 2; runes++ {
							e := expeditionLab{a: actor{job: job, sex: 2, cid: int64(10001 + split*1000 + policy*7 + runes), level: lv}, adjust: v.apply, policy: policy}
							a := &e.a
							if job == 1 {
								a.sex = 1
							}
							a.hunt.Beasts = 100
							axis, _ := progress.MainAxis(a.baseJob())
							a.invested[axis] = progress.Budget(lv) * 3 / 5
							a.invested[2] = progress.Budget(lv) - a.invested[axis]
							h := nxstore.Holding{Tpl: map[int]int{1: 1001000, 2: 1003000, 3: 1002000, 90: 1090000}[job] + lv, Slot: 1, Container: 2, MaxDur: 1000, Dur: 1000}
							if job == 90 {
								h.Tpl, h.Grade = 1090001, 5
							}
							if runes > 0 {
								h.Rune1 = map[int]int{1: 2000033, 2: 2000035, 3: 2000031, 90: 2000033}[job]
								h.Rune2 = h.Rune1 + 1
							}
							a.loadEquipment([]nxstore.Holding{h}, pack.Runes)
							if job != 90 {
								a.arm += 5 * max(1, lv/3)
							}
							a.weaponBonus = equippedBonus(a, []nxstore.Holding{h})
							a.hp = a.maxHP
							a.mp = a.maxMP
							for i := 0; i < 24; i++ {
								e.fight(pool[(i+policy+split)%len(pool)], true)
								e.now += 80
							}
							result.add(&e)
						}
					}
				}
				scores[v] = result.score()
				tag := "train"
				if split > 0 {
					tag = "holdout"
					if v == (rotationCase{}) {
						tag = "reference"
					}
					t.Logf("%s job %d %v score %.3f K %.0f D %.0f LOSS %.0f share %.2f", tag, job, v, result.score(), result.kills, result.down, result.loss, result.share())
				}
				write(tag, job, v.first, v.second, v.third, v.fourth, result.score(), result.runs*24, result.kills, result.down, result.loss, result.failed, result.counts[1], result.counts[2], result.counts[3], result.counts[4], result.share())
			}
		}
		if len(vv) == 0 {
			t.Fatal(fmt.Sprint("no candidates for ", job))
		}
	}
}
