package gate

import (
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/repo"
)

// Reference is the exact post-targeting build. Paths and starting profiles
// are paired by seed so that different proposals see the same encounters.
func labVariant(v int, s night.Skill) night.Skill {
	if v == 4 {
		return s
	} // shipped values for out-of-sample verification
	set := map[int][4]rotationCase{
		1:  {{13500, 11800, 16500, 0}, {13500, 11800, 15000, 0}, {13500, 14900, 16500, 0}, {13500, 14000, 16000, 0}},
		2:  {{13200, 11200, 18500, 13800}, {13200, 12700, 21000, 13800}, {13200, 13800, 21000, 14600}, {13200, 12800, 20000, 14500}},
		3:  {{12800, 4700, 11500, 0}, {12800, 4700, 14400, 0}, {12800, 5000, 14200, 0}, {12800, 5100, 13600, 0}},
		90: {{7500, 0, 0, 18000}, {9000, 0, 0, 19500}, {8500, 0, 0, 21000}, {8000, 0, 0, 21500}},
	}
	s = set[s.Job][v].apply(s)
	switch s.ID {
	case 102:
		s.CD = [4]int{50, 50, 42, 40}[v]
		s.MP = [4]int{650, 650, 410, 370}[v]
	case 202:
		s.CD = [4]int{70, 70, 45, 42}[v]
		s.MP = [4]int{700, 700, 500, 460}[v]
	case 303:
		s.CD = [4]int{45, 45, 38, 34}[v]
		s.MP = [4]int{650, 650, 500, 440}[v]
	}
	return s
}

func labGroups() [][]night.MobActor {
	var groups [][]night.MobActor
	for _, m := range night.Populate() {
		if !night.OpenHunt(m.Zone) {
			continue
		}
		if m.Slot == 0 {
			groups = append(groups, nil)
		}
		j := len(groups) - 1
		groups[j] = append(groups[j], m)
	}
	return groups
}

func TestLabHuntSpawns(t *testing.T) {
	s := &NxServer{pack: atlasPack(t)}
	s.primeMobs()
	var field []night.MobActor
	for _, m := range s.mobs {
		// Lab groups model the procedural field packs. Delphi is verified against the bestiary separately.
		if night.OpenHunt(m.Zone) && !m.WorldBoss && m.Zone != "tower.ruins" {
			field = append(field, m)
		}
	}
	i := 0
	for _, pack := range labGroups() {
		for _, m := range pack {
			if i >= len(field) || field[i] != m {
				t.Fatal("lab differs from field", i, m.Zone, m.Name, m.Slot)
			}
			i++
		}
	}
	if i != len(field) {
		t.Fatal("field size", i, len(field))
	}
}

func labPool(groups [][]night.MobActor, job, lv int) [][]night.MobActor {
	var pool [][]night.MobActor
	hometown := map[int]string{1: "grassland", 2: "shadowmoor", 3: "greenmarch", 4: "grassland", 5: "greenmarch", 90: "grassland"}[job]
	for _, g := range groups {
		m := g[0]
		if lv <= 10 && parentOf(m.Zone) != hometown {
			continue
		}
		if max(lv-m.Level, m.Level-lv) <= 5 {
			pool = append(pool, g)
		}
	}
	return pool
}

func labSetup(rules dataspec.NextRuneRules, job, lv, gearLevel, mainPercent, pair int, cid int64) expeditionLab {
	first, second := 0, 0
	if pair != 0 {
		first, second = 2000000+pair, 2000001+pair
	}
	return labSocketSetup(rules, job, lv, gearLevel, mainPercent, first, second, cid)
}

func labIdentity(card int) (job, sex int) {
	// Card 11 and card 1 use the same class with different stat growth.
	job, sex = card, 2
	switch job {
	case 1, 2, 5:
		sex = 1
	case 11:
		job = 1
	case 25: // Representative male hidden character.
		job = 90
		sex = 1
	}
	return job, sex
}

func labSocketSetup(rules dataspec.NextRuneRules, card, lv, gearLevel, mainPercent, first, second int, cid int64) expeditionLab {
	return labLoadout(rules, card, lv, gearLevel, mainPercent, first, second, cid, false)
}

func labLoadout(rules dataspec.NextRuneRules, card, lv, gearLevel, mainPercent, first, second int, cid int64, offhand bool) expeditionLab {
	job, sex := labIdentity(card)
	e := expeditionLab{a: actor{job: job, sex: sex, cid: cid, level: lv}}
	a := &e.a
	a.hunt.Beasts = 100
	axis, _ := progress.MainAxis(a.baseJob())
	a.invested[axis] = progress.Budget(lv) * mainPercent / 100
	a.invested[2] = progress.Budget(lv) - a.invested[axis]
	h := nxstore.Holding{Tpl: map[int]int{1: 1001000, 2: 1003000, 3: 1002000, 4: 1004000, 5: 1005000, 6: 1006000}[job] + gearLevel, Slot: 1, Container: 2, MaxDur: 1000, Dur: 1000}
	if job == 90 {
		if sex == 2 {
			h.Tpl, h.Grade = 1090001, 5
		} else {
			h.Tpl = 1001000 + gearLevel
		}
	}
	h.Rune1, h.Rune2 = first, second
	gear := []nxstore.Holding{h}
	if offhand && job >= 1 && job <= 5 {
		gear = append(gear, nxstore.Holding{Tpl: h.Tpl + 10000, Slot: 2, Container: nxstore.BoxEquip, Grade: 1, MaxDur: 1000, Dur: 1000})
	}
	if job == 90 && sex == 2 {
		gear = append(gear,
			nxstore.Holding{Tpl: 1090002, Grade: 5, Slot: 4, Container: nxstore.BoxEquip, MaxDur: 1000, Dur: 1000},
			nxstore.Holding{Tpl: 1090003, Grade: 5, Slot: 11, Container: nxstore.BoxEquip, MaxDur: 1000, Dur: 1000},
		)
	} else {
		base := map[int]int{1: 1041000, 2: 1031000, 3: 1051000, 4: 1031000, 5: 1051000, 6: 1031000, 90: 1041000}[job]
		for slot := 3; slot <= 7; slot++ {
			gear = append(gear, nxstore.Holding{Tpl: base + (slot-3)*1000 + gearLevel, Slot: slot, Container: 2, MaxDur: 1000, Dur: 1000})
		}
	}
	a.mainTemplate = h.Tpl
	a.loadEquipment(gear, rules)
	a.weaponBonus = equippedBonus(a, gear)
	e.rank = a.weaponBonus
	a.hp, a.mp = a.maxHP, a.maxMP
	return e
}

func TestBalanceSoak(t *testing.T) {
	out := os.Getenv("BALANCE_OUT")
	if out == "" || os.Getenv("BALANCE_SEEDS") == "" {
		t.Skip("set BALANCE_OUT and BALANCE_SEEDS for extended offline replay")
	}
	seeds, err := strconv.Atoi(os.Getenv("BALANCE_SEEDS"))
	if err != nil || seeds < 1 || seeds > 512 {
		t.Fatal("BALANCE_SEEDS must be in 1..512")
	}
	if err = os.MkdirAll(out, 0755); err != nil {
		t.Fatal(err)
	}
	p, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	groups := labGroups()
	const packs = 32
	variants := []int{0, 1, 2, 3}
	start := 100509
	if os.Getenv("BALANCE_CONFIRM") == "1" {
		variants = []int{0, 4}
		start = 800357
	}
	write := labCSV(t, "stress", "job", "levelFrom", "levelTo", "pair", "variant", "runs", "groups", "kills", "downs", "lossRuns", "timeouts", "seconds", "net", "potions", "repair", "s1", "s2", "s3", "s4", "topShare")
	for _, job := range []int{1, 2, 3, 90} {
		for b := 1; b <= 200; b += 5 {
			for _, pair := range []int{0, map[int]int{1: 33, 2: 35, 3: 31, 90: 33}[job]} {
				for _, v := range variants {
					sum := labResult{}
					net, potions, repair := 0, 0, 0
					for seed := 0; seed < seeds; seed++ {
						cid := int64(start + seed*307 + b)
						rng := rand.New(rand.NewSource(cid))
						lv := b + rng.Intn(5)
						pool := labPool(groups, job, lv)
						if len(pool) == 0 {
							t.Fatal("no pack", job, lv)
						}
						gearLV := max(1, lv-rng.Intn(9))
						main := 50 + rng.Intn(31)
						path := make([]int, packs)
						for i := range path {
							path[i] = rng.Intn(len(pool))
						}
						for policy := 0; policy < 3; policy++ {
							e := labSetup(p.Runes, job, lv, gearLV, main, pair, cid)
							e.adjust = func(s night.Skill) night.Skill { return labVariant(v, s) }
							if v != 4 {
								e.afterKill = recoveryProposal{}.kill
							}
							e.policy = policy
							for _, g := range path {
								e.fight(pool[g], true)
								e.now += 80
							}
							sum.add(&e)
							net += e.coins + e.sale - e.buy - e.wear
							potions += e.buy
							repair += e.wear
						}
					}
					write(job, b, b+4, pair, v, int(sum.runs), int(sum.runs)*packs, int(sum.kills), int(sum.down), int(sum.loss), int(sum.failed), sum.seconds, net, potions, repair, sum.counts[1], sum.counts[2], sum.counts[3], sum.counts[4], sum.share())
				}
			}
			if b%25 == 21 {
				t.Logf("completed job %d through level %d", job, b+4)
			}
		}
	}
}
