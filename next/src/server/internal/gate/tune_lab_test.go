package gate

import (
	"math"
	"os"
	"testing"

	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
)

// Offline grid search. Candidates are evaluated on the same random seeds.
// Never changes live stats. Rebuild baseline stats from the original formulas
// even when a candidate has already been applied.
func TestTuneLab(t *testing.T) {
	if os.Getenv("BALANCE_OUT") == "" {
		t.Skip("set BALANCE_OUT to enumerate candidates")
	}
	if err := os.MkdirAll(os.Getenv("BALANCE_OUT"), 0755); err != nil {
		t.Fatal(err)
	}
	save := labCSV(t, "tuning", "metric", "p1", "p2", "p3", "score", "observation")
	best := math.Inf(1)
	var win [3]int
	for tree := 90; tree <= 96; tree++ {
		for crab := 97; crab <= 104; crab++ {
			for spirit := 105; spirit <= 112; spirit++ {
				score, worst := 0, 0
				for l := 85; l <= 115; l++ {
					d := 100
					for _, target := range []int{85, tree, crab, spirit, 115} {
						d = min(d, max(l-target, target-l))
					}
					worst = max(worst, d)
					score += d * d
				}
				v := float64(score + 100*worst)
				save("bridge", tree, crab, spirit, v, worst)
				if v < best {
					win = [3]int{tree, crab, spirit}
					best = v
				}
			}
		}
	}
	t.Log("lowest squared level gaps + 100 times maximum", win, best)
	best = math.Inf(1)
	roster := night.Populate()
	for hp := 100; hp <= 320; hp += 20 {
		for atk := 100; atk <= 150; atk += 10 {
			s := sample{}
			n := 0
			for _, m := range roster {
				if !m.Elite || m.Name == "魔像" || m.Tactic == night.Pillar {
					continue
				}
				base, _, power := night.Mob(m.Level)
				m.Max = base * hp / 100
				m.HP = m.Max
				m.Atk = power * atk / 100
				for _, j := range []int{1, 2, 3, 90} {
					for seed := 0; seed < 6; seed++ {
						s = s.add(spar(j, m.Level, m, seed, true, true))
						n++
					}
				}
			}
			s = s.avg(float64(n))
			score := math.Abs(s.seconds-5.5) + 10*math.Abs(s.hurt-0.18) + 100*(1-s.win)
			save("elite", hp, atk, 0, score, s.seconds)
			if score < best {
				win = [3]int{hp, atk}
				best = score
			}
		}
	}
	t.Log("closest elite to 5.5s and 18% hp", win, best)
	best = math.Inf(1)
	for rate := 2; rate <= 10; rate++ {
		for divisor := 8; divisor <= 80; divisor += 4 {
			end, qty := 0.0, 0
			for lv := 140; lv < 200; lv++ {
				d := lv - 140
				k := 470 + rate*d + d*d/divisor
				end = float64(k) * float64(100+10*lv) / float64(progress.FieldXP(lv, 197, false)) * 3.5 / 60
				qty += k
			}
			score := math.Abs(end-42) + math.Abs(float64(qty)-36000)/500
			save("late", rate, divisor, 0, score, end)
			if score < best {
				win = [3]int{rate, divisor}
				best = score
			}
		}
	}
	t.Log("closest final level to 42min and late 36000 kills", win, best)
}
