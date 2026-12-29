package gate

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/repo"
)

// Vary only the mana rebate. Hold the +12 mana, resistance, skill rank,
// discount and gear policy constant for every etched character.
type tideTrial struct {
	bp, ticks, ready, procs, recovered int
}

func (v *tideTrial) recover(e *expeditionLab, m night.MobActor) {
	a := &e.a
	if a.hp <= 0 || progress.FieldXP(a.level, m.Level, m.Elite) == 0 {
		return
	}
	r := a.runes
	a.runes = inscription{}
	a.fieldRecovery(m.Level, m.Elite)
	a.runes = r
	if r.has(2000035) && e.now >= v.ready && v.bp > 0 {
		before := a.mp
		a.mp = min(a.maxMP, a.mp+max(1, a.maxMP*v.bp/10000))
		v.ready = e.now + v.ticks
		v.procs++
		v.recovered += a.mp - before
	}
}

func TestTideTrial(t *testing.T) {
	out := os.Getenv("BALANCE_OUT")
	if out == "" || os.Getenv("BALANCE_TIDE") == "" {
		t.Skip("full mage campaign comparisons")
	}
	n, err := strconv.Atoi(os.Getenv("BALANCE_TIDE"))
	if err != nil || n < 3 || n > 60 || n%3 != 0 {
		t.Fatal("choose a multiple of three in 3..60")
	}
	if err = os.MkdirAll(out, 0755); err != nil {
		t.Fatal(err)
	}
	p, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	groups := labGroups()
	write := labCSV(t, "tide", "seed", "policy", "pair", "manaBP", "ticks", "level", "hours", "deaths", "procs", "recovered", "purchases", "repairs", "wallet", "visits", "kills", "shards", "powder", "s1", "s2", "s3", "s4")
	options := [][3]int{{0, 0, 0}, {35, 100, 0}, {35, 100, 1}, {35, 100, 20}, {35, 100, 60}, {35, 75, 0}, {35, 50, 0}, {35, 0, 0}}
	start := 5650991
	if os.Getenv("BALANCE_TIDE_LONG") == "1" {
		options = [][3]int{{0, 0, 0}, {35, 100, 0}, {35, 100, 100}, {35, 100, 160}, {35, 100, 240}, {35, 40, 0}, {35, 25, 0}, {35, 0, 0}}
		start = 6190021
	}
	for _, option := range options {
		total, downs := 0, 0
		for i := 0; i < n; i++ {
			seed := int64(start + i*107)
			j := journeyLab{}
			e := j.init(p, 2, seed, option[0], i%3)
			v := tideTrial{bp: option[1], ticks: option[2]}
			e.trialRecovery = v.recover
			var pool [][]night.MobActor
			old := 0
			for k := 0; k < 120000 && e.a.level < 200; k++ {
				if e.a.level != old {
					old = e.a.level
					pool = labPool(groups, 2, old)
				}
				if len(pool) == 0 {
					t.Fatal("no monsters", old)
				}
				j.step(&e, pool)
			}
			if e.a.level != 200 || j.wallet(&e) < 0 {
				t.Fatal(seed, option, e.a.level)
			}
			total += e.now
			downs += e.downs
			write(seed, e.policy, option[0], option[1], option[2], e.a.level, float64(e.now)/72000, e.downs, v.procs, v.recovered, e.buy, e.wear, j.wallet(&e), j.visits, e.kills, e.shards, e.powder, e.use[1], e.use[2], e.use[3], e.use[4])
		}
		t.Logf("pair/bp/ticks %v hours %.2f deaths %.1f", option, float64(total)/float64(72000*n), float64(downs)/float64(n))
	}
}
