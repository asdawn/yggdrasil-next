package gate

import (
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"testing"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/repo"
)

// Candidate recovery applies only to meaningful foes while injured. Even a
// huge pack cannot refill a healthy actor. Rune heals are always additional.
type recoveryProposal struct{ hpPct, normalDamagePct int }

func (p recoveryProposal) kill(a *actor, m night.MobActor) {
	if p.hpPct == 0 || a.level <= 30 || progress.FieldXP(a.level, m.Level, m.Elite) == 0 {
		return
	}
	rate := min(50, a.level-30)
	if m.Elite {
		rate *= 2
	}
	a.hp = max(a.hp, min(a.maxHP*65/100, a.hp+a.maxHP*p.hpPct*rate/5000))
	a.mp = max(a.mp, min(a.maxMP*40/100, a.mp+a.maxMP*rate/5000))
}
func (p recoveryProposal) adjust(pool [][]night.MobActor) [][]night.MobActor {
	out := make([][]night.MobActor, len(pool))
	for i, g := range pool {
		out[i] = append([]night.MobActor(nil), g...)
		for k, m := range g {
			if !m.Elite && m.Level > 30 {
				out[i][k].Atk = m.Atk * (5000 - (100-p.normalDamagePct)*min(50, m.Level-30)) / 5000
			}
		}
	}
	return out
}

type recoverEstimate struct {
	labResult
	net, potions, repair int
}

func (m recoverEstimate) score() float64 {
	// Weight the non-kiting stress case. Aim for two lost packs per hundred.
	// Preserve chance of danger and penalise economic failure and timeouts.
	return 2*math.Abs(100*m.down/(m.runs*40)-2) + 15*m.loss/m.runs + 30*m.failed/m.runs + 0.4*m.seconds/math.Max(1, m.kills)
}

func TestRecoverySearch(t *testing.T) {
	out := os.Getenv("BALANCE_OUT")
	if out == "" || os.Getenv("BALANCE_RECOVERY") == "" {
		t.Skip("set BALANCE_RECOVERY and BALANCE_OUT for sustained combat search")
	}
	seeds, err := strconv.Atoi(os.Getenv("BALANCE_RECOVERY"))
	if err != nil || seeds < 1 || seeds > 200 {
		t.Fatal("BALANCE_RECOVERY must be in 1..200")
	}
	if err = os.MkdirAll(out, 0755); err != nil {
		t.Fatal(err)
	}
	p, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	write := labCSV(t, "recovery", "phase", "job", "hpPct", "damagePct", "level", "pair", "runs", "groups", "kills", "downs", "lossRuns", "timeouts", "seconds", "net", "potions", "repairs", "s1", "s2", "s3", "s4", "score")
	groups := labGroups()
	for _, job := range []int{1, 2, 3, 90} {
		var options []recoveryProposal
		for _, atk := range []int{100, 85} {
			for _, hp := range []int{0, 2, 4, 6, 8, 10, 12, 15} {
				options = append(options, recoveryProposal{hp, atk})
			}
		}
		scores := map[recoveryProposal]float64{}
		for phase, levels := range [][]int{{35, 50, 70, 85, 95, 100, 115, 125, 140, 155, 165, 185, 199}, {42, 58, 63, 73, 83, 92, 99, 107, 118, 130, 145, 160, 170, 180, 188, 194, 200}} {
			stage := "train"
			if phase == 1 {
				stage = "validation"
				sort.SliceStable(options, func(i, j int) bool { return scores[options[i]] < scores[options[j]] })
				options = options[:3:3]
				base := recoveryProposal{0, 100}
				if options[0] != base && options[1] != base && options[2] != base {
					options = append(options, base)
				}
			}
			for _, option := range options {
				total := recoverEstimate{}
				all := option.adjust(groups)
				for _, lv := range levels {
					pool := labPool(all, job, lv)
					if len(pool) == 0 {
						t.Fatalf("no zone %d at %d", job, lv)
					}
					for _, pair := range []int{0, map[int]int{1: 33, 2: 35, 3: 31, 90: 33}[job]} {
						result := recoverEstimate{}
						for seed := 0; seed < seeds; seed++ {
							cid := int64(440021 + phase*75000 + seed*257 + lv)
							rng := rand.New(rand.NewSource(cid))
							gear, main := max(1, lv-rng.Intn(9)), 50+rng.Intn(31)
							var path [40]int
							for i := range path {
								path[i] = rng.Intn(len(pool))
							}
							for policy := 0; policy < 3; policy++ {
								e := labSetup(p.Runes, job, lv, gear, main, pair, cid)
								e.policy = policy
								e.afterKill = option.kill
								e.adjust = func(s night.Skill) night.Skill { return labVariant(2, s) }
								for _, g := range path {
									e.fight(pool[g], true)
									e.now += 80
								}
								result.add(&e)
								total.add(&e)
								result.potions += e.buy
								result.repair += e.wear
								result.net += e.coins + e.sale - e.buy - e.wear
							}
						}
						write(stage, job, option.hpPct, option.normalDamagePct, lv, pair, int(result.runs), int(result.runs)*40, int(result.kills), int(result.down), int(result.loss), int(result.failed), result.seconds, result.net, result.potions, result.repair, result.counts[1], result.counts[2], result.counts[3], result.counts[4], result.score())
					}
				}
				scores[option] = total.score()
				if phase == 1 {
					t.Logf("job %d option %v validation score %.3f, downs %.3f%%, losses %.0f", job, option, total.score(), 100*total.down/(40*total.runs), total.loss)
				}
			}
		}
	}
}
