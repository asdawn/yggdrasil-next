package gate

import (
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/repo"
)

// Factorial comparison at identical loadout, route, skill policy and level.
// Include single holes and both orders. Never force an illegal bow layout.
func TestSocketStudy(t *testing.T) {
	out := os.Getenv("BALANCE_OUT")
	if out == "" || os.Getenv("BALANCE_SOCKETS") == "" {
		t.Skip("extended socket comparison")
	}
	seeds, err := strconv.Atoi(os.Getenv("BALANCE_SOCKETS"))
	if err != nil || seeds < 1 || seeds > 120 {
		t.Fatal("BALANCE_SOCKETS must be in 1..120")
	}
	if err = os.MkdirAll(out, 0755); err != nil {
		t.Fatal(err)
	}
	p, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	groups := labGroups()
	write := labCSV(t, "sockets", "job", "level", "first", "second", "policy", "runs", "packs", "kills", "downs", "lossRuns", "timeouts", "seconds", "net", "potions", "repair", "s1", "s2", "s3", "s4", "topShare")
	const packs = 48
	for _, job := range []int{1, 2, 3, 90} {
		base := map[int]int{1: 1, 2: 3, 3: 2, 90: 90}[job]
		slots := [][2]int{{}}
		for i := 2000031; i <= 2000036; i++ {
			if _, ok := p.Runes.Fit(base, []int{i}); !ok {
				continue
			}
			slots = append(slots, [2]int{i, 0})
			for j := 2000031; j <= 2000036; j++ {
				if _, ok := p.Runes.Fit(base, []int{i, j}); ok {
					slots = append(slots, [2]int{i, j})
				}
			}
		}
		want := 13
		if job == 3 {
			want = 5
		}
		if len(slots) != want {
			t.Fatal("unexpected number of legal builds", job, len(slots))
		}
		for _, lv := range []int{35, 80, 120, 140, 165, 180, 200} {
			pool := labPool(groups, job, lv)
			if len(pool) == 0 {
				t.Fatal("empty level pool", lv)
			}
			for _, holes := range slots {
				for policy := 0; policy < 3; policy++ {
					var total labResult
					net, potions, repair := 0, 0, 0
					for k := 0; k < seeds; k++ {
						cid := int64(9510401 + k*223 + lv)
						rng := rand.New(rand.NewSource(cid))
						e := labSocketSetup(p.Runes, job, lv, lv, 60, holes[0], holes[1], cid)
						if e.a.runes.first != holes[0] || e.a.runes.second != holes[1] {
							t.Fatal(job, holes)
						}
						e.policy = policy
						for g := 0; g < packs; g++ {
							e.fight(pool[rng.Intn(len(pool))], true)
							e.now += 80
						}
						total.add(&e)
						net += e.coins + e.sale - e.buy - e.wear
						potions += e.buy
						repair += e.wear
					}
					write(job, lv, holes[0], holes[1], policy, seeds, seeds*packs, int(total.kills), int(total.down), int(total.loss), int(total.failed), total.seconds, net, potions, repair, total.counts[1], total.counts[2], total.counts[3], total.counts[4], total.share())
				}
			}
			t.Logf("job %d level %d tested %d layouts", job, lv, len(slots))
		}
	}
}
