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

// Numerical subset of I02 / T01. A single continuous hour, 20 minutes
// per terrain. The reference value is kept separate from cash sales.
type hourCounter struct {
	ref, supplies int
}

func (h *hourCounter) loot(items []night.Grant) {
	for _, it := range items {
		if _, ok := potionPrice(int64(it.Tpl)); ok {
			continue
		}
		if it.Bind != 0 {
			continue
		}
		switch {
		case it.Tpl >= 2000031 && it.Tpl <= 2000036:
			h.ref += 1500
		case it.Tpl == 2000008:
			h.ref += 500
		case it.Tpl >= 1001001 && it.Tpl < 1090000:
			if _, _, weapon := weaponInfo(it.Tpl); !weapon {
				continue
			} // only picked-up armour is valued on equip
			h.ref += referenceGear(it.Tpl, it.Grade)
		}
	}
}
func referenceGear(tpl, grade int) int {
	// I01 has six colours. Excellent and set correspond to the same cyan row.
	if grade > 5 {
		grade--
	}
	return (100 + 20*(tpl%1000)) * (max(1, grade) + 1)
}

func hourPool(groups [][]night.MobActor, kind byte, lv int) ([][]night.MobActor, int) {
	// No invented elites. Prefer ±5, otherwise record the actual wider gap.
	gap := 1000
	for _, g := range groups {
		if !hourKind(g, kind) {
			continue
		}
		gap = min(gap, max(g[0].Level-lv, lv-g[0].Level))
	}
	pool := [][]night.MobActor{}
	for _, g := range groups {
		if hourKind(g, kind) && max(g[0].Level-lv, lv-g[0].Level) <= max(5, gap) {
			pool = append(pool, g)
		}
	}
	return pool, gap
}
func hourKind(g []night.MobActor, kind byte) bool {
	switch kind {
	case 'A':
		return !g[0].Elite && len(g) >= 3
	case 'B':
		return !g[0].Elite && len(g) <= 2
	default:
		return g[0].Elite
	}
}

type hourSnapshot struct {
	xp, kills, coins, ref, supplies, wear, sales, bought, etch, downs, visits int
}

func snapHour(e *expeditionLab, start int) hourSnapshot {
	return hourSnapshot{progress.Total(e.a.level) + e.a.training.XP - progress.Total(start), e.kills, e.coins - 1000000, e.hour.ref, e.hour.supplies, e.wear, e.sale, e.buy, e.journey.fees, e.downs, e.journey.visits}
}

func TestHourLab(t *testing.T) {
	hourStudy(t, false)
}

func TestStarterHourLab(t *testing.T) {
	hourStudy(t, true)
}

func hourStudy(t *testing.T, starters bool) {
	out := os.Getenv("BALANCE_OUT")
	if out == "" || os.Getenv("BALANCE_HOURS") == "" {
		t.Skip("paired hourly comparisons")
	}
	n, err := strconv.Atoi(os.Getenv("BALANCE_HOURS"))
	if err != nil || n < 1 || n > 200 {
		t.Fatal("BALANCE_HOURS must be in 1..200")
	}
	if starters {
		if os.Getenv("BALANCE_STARTERS") != "1" {
			t.Skip("enable starter profiles explicitly")
		}
		if n%18 != 0 {
			t.Fatal("use a multiple of 18 for balanced starter routes")
		}
	}
	if err = os.MkdirAll(out, 0755); err != nil {
		t.Fatal(err)
	}
	p, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	name := "hours"
	if starters {
		name = "starter_hours"
	}
	write := labCSV(t, name, "start", "sex", "pair", "seed", "job", "policy", "order", "segment", "kind", "endLevel", "gap", "packs", "kills", "downs", "visits", "xp", "coins", "reference", "consumed", "repair", "yield", "sales", "bought", "etch", "netCash")
	groups := labGroups()
	orders := []string{"ABC", "BCA", "CAB", "ACB", "CBA", "BAC"}
	levels := []int{35, 80, 120, 140, 165, 180, 200}
	if os.Getenv("BALANCE_CAP_ONLY") == "1" {
		levels = []int{200}
	}
	for _, lv := range levels {
		for sex := 1; sex <= 2; sex++ {
			for _, pair := range []int{0, 31} {
				for i := 0; i < n; i++ {
					seed := int64(612001 + i*997)
					if os.Getenv("BALANCE_CONFIRM") == "1" {
						seed += 830057
					}
					order := orders[i%len(orders)]
					for _, job := range []int{1, 2, 3, 90} {
						if job == 90 && sex != 2 {
							continue
						}
						holes, policy := pair, i%3
						if starters {
							seed = int64(14350081 + i*809)
							policy = i / 6 % 3
							if pair != 0 {
								holes = map[int]int{1: 33, 2: 35, 3: 31, 90: 33}[job]
							}
						}
						runHour(t, p, groups, job, sex, lv, seed, holes, policy, order, nil, write)
					}
				}
			}
		}
		t.Logf("hourly block complete, level %d", lv)
	}
}

func runHour(t *testing.T, p *dataspec.NextPack, groups [][]night.MobActor, job, sex, lv int, seed int64, pair, i int, order string, v *areaVariant, write func(...any)) hourSnapshot {
	j := journeyLab{}
	e := j.init(p, job, seed, pair, i%3)
	if v != nil {
		e.adjust = v.apply
		e.afterKill = recoveryProposal{hpPct: v.heal, normalDamagePct: 100}.kill
	}
	e.a.sex = sex
	e.a.level, e.a.training.Level = lv, lv
	e.a.hunt.Beasts = 100
	e.hour = &hourCounter{}
	e.coins = 1000000
	e.pots[0][0], e.pots[1][0] = 24, 12
	if job != 90 {
		j.gear[1].Tpl += lv - 1
		j.gear[1].Grade = 1
		j.gear[1].Bind = 0
		for k := 3; k <= 7; k++ {
			h := j.gear[1]
			h.Slot = k
			h.Tpl = map[int]int{1: 1041000, 2: 1031000, 3: 1051000}[job] + 1000*(k-3) + lv
			j.gear[k] = h
		}
	}
	if pair != 0 {
		j.gear[1].Rune1 = 2000000 + pair
		j.gear[1].Rune2 = 2000001 + pair
		j.gear[1].Bind = 1
	}
	j.refresh(&e)
	e.a.hp, e.a.mp = e.a.maxHP, e.a.maxMP
	for segment := 0; segment < 3; segment++ {
		before := snapHour(&e, lv)
		kind := order[segment]
		e.now += 300 // 15s transition, no reset
		packs, wide, last := 0, 0, 0
		var pool [][]night.MobActor
		for e.now < (segment+1)*24000 {
			if e.a.level != last {
				last = e.a.level
				var gap int
				pool, gap = hourPool(groups, kind, last)
				if len(pool) == 0 {
					t.Fatal("empty pool", kind, last)
				}
				wide = max(wide, gap)
			}
			j.step(&e, pool)
			if kind == 'B' {
				e.now += 60
			} else if kind == 'C' {
				e.now += 160
			}
			packs++
		}
		after := snapHour(&e, lv)
		score := after.coins - before.coins + after.ref - before.ref - (after.supplies - before.supplies) - (after.wear - before.wear)
		cash := after.coins - before.coins + after.sales - before.sales - (after.bought - before.bought) - (after.wear - before.wear) - (after.etch - before.etch)
		if write != nil {
			write(lv, sex, pair, seed, job, i%3, order, segment+1, string(kind), e.a.level, wide, packs, after.kills-before.kills, after.downs-before.downs, after.visits-before.visits, after.xp-before.xp, after.coins-before.coins, after.ref-before.ref, after.supplies-before.supplies, after.wear-before.wear, score, after.sales-before.sales, after.bought-before.bought, after.etch-before.etch, cash)
		}
	}
	return snapHour(&e, lv)
}

// TestWindCheck is kept separate from the primary confidence intervals.
// Fully cross each skill policy with all route orders. Compare the common
// wind pair with unetched gear and the three guaranteed starter pairs.
func TestWindCheck(t *testing.T) {
	out := os.Getenv("BALANCE_OUT")
	if out == "" || os.Getenv("BALANCE_WIND") == "" {
		t.Skip("targeted level-35 confirmation")
	}
	n, err := strconv.Atoi(os.Getenv("BALANCE_WIND"))
	if err != nil || n < 18 || n > 720 || n%18 != 0 {
		t.Fatal("choose a multiple of 18 up to 720")
	}
	if err = os.MkdirAll(out, 0755); err != nil {
		t.Fatal(err)
	}
	p, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	groups := labGroups()
	write := labCSV(t, "wind", "seed", "order", "policy", "job", "profile", "pair", "xp", "yield", "kills", "downs", "netCash", "visits")
	orders := []string{"ABC", "BCA", "CAB", "ACB", "CBA", "BAC"}
	for i := 0; i < n; i++ {
		seed := int64(12345619 + i*167)
		order, policy := orders[i%6], i/6%3
		for job := 1; job <= 3; job++ {
			results := make(map[int]hourSnapshot)
			for profile, pair := range []int{0, 31, []int{0, 33, 35, 31}[job]} {
				h, seen := results[pair]
				if !seen {
					h = runHour(t, p, groups, job, 1, 35, seed, pair, policy, order, nil, nil)
					results[pair] = h
				}
				write(seed, order, policy, job, profile, pair, h.xp, h.coins+h.ref-h.supplies-h.wear, h.kills, h.downs, h.coins+h.sales-h.bought-h.wear-h.etch, h.visits)
			}
		}
	}
}
