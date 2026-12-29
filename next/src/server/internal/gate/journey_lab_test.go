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

// A continuing character. Model the standard weapon-vendor route without
// borrowing, free armour sales or out-of-combat healing. Unwanted armour is
// left on the ground. Retired pieces are counted as storage pressure.
type journeyLab struct {
	mediumHP, huntBook                                                                       bool
	starterOnly                                                                              bool
	rules                                                                                    dataspec.NextRuneRules
	seed                                                                                     int64
	pair, goal                                                                               int
	gear                                                                                     [12]nxstore.Holding
	regional                                                                                 [4]int // bow, cloak, body, gloves equipped
	offhands                                                                                 int
	accessoryDrops, accessoryChanges                                                         [2]int
	materials                                                                                [7]int
	recyclable, dustYield, boundYield                                                        int
	loot                                                                                     []night.Grant
	xp, unbanked, waiting, retired, fees, visits, etched, changes, powder, broken, shortages int
	rng                                                                                      *rand.Rand
}

func (j *journeyLab) init(p *dataspec.NextPack, card int, seed int64, pair, policy int) expeditionLab {
	*j = journeyLab{rules: p.Runes, seed: seed, pair: pair, rng: rand.New(rand.NewSource(seed)), goal: 60}
	job, sex := labIdentity(card)
	a := actor{job: job, sex: sex, cid: seed, level: 1, training: progress.Training{Level: 1}}
	issue := func(slot, tpl int) {
		j.gear[slot] = nxstore.Holding{Tpl: tpl, Qty: 1, Container: nxstore.BoxEquip, Slot: slot, Bind: nxstore.BindStarter, MaxDur: 1000, Dur: 1000}
	}
	issue(1, map[int]int{1: 1001001, 2: 1003001, 3: 1002001, 4: 1004001, 5: 1005001, 90: 1090001}[job])
	if job == 90 {
		issue(4, 1090002)
		issue(11, 1090003)
	} else if origin, ok := progress.OriginOf(job, sex); ok {
		issue(origin.Slot, origin.Tpl)
	}
	e := expeditionLab{journey: j, a: a, policy: policy}
	j.refresh(&e)
	e.a.hp, e.a.mp = e.a.maxHP, e.a.maxMP
	return e
}

func (j *journeyLab) refresh(e *expeditionLab) {
	a := &e.a
	axis, _ := progress.MainAxis(a.baseJob())
	a.invested[axis] = progress.Budget(a.level) * j.goal / 100
	a.invested[2] = progress.Budget(a.level) - a.invested[axis]
	a.mainTemplate = 0
	if h := j.gear[1]; h.Dur > 0 || h.MaxDur == 0 {
		a.mainTemplate = h.Tpl
	}
	a.loadEquipment(j.gear[:], j.rules)
	a.weaponBonus = equippedBonus(a, j.gear[:])
}

func (j *journeyLab) train(e *expeditionLab, no int, practice bool) {
	a := &e.a
	t := a.training.Earn(progress.Reward{XP: j.xp, Practice: practice, SkillNo: no, Unarmed: a.mainTemplate == 0}, a.job == 90)
	j.xp = 0
	if a.setTraining(t) {
		j.refresh(e)
	}
}

func (j *journeyLab) wear(slot, amount int) {
	h := &j.gear[slot]
	if h.Dur <= 0 {
		return
	}
	h.Dur = max(0, h.Dur-amount)
	if h.Dur == 0 {
		j.broken++
	}
}

func (j *journeyLab) damage(e *expeditionLab, camp bool) {
	if camp {
		for i := 1; i < len(j.gear); i++ {
			j.wear(i, 20)
		}
		return
	}
	var slots [9]int
	n := 0
	for i := 3; i < len(j.gear); i++ {
		if j.gear[i].Dur > 0 {
			slots[n] = i
			n++
		}
	}
	if n > 0 {
		j.wear(slots[night.Basis(j.seed, 1, e.now, "armour.wear")%n], 1)
	}
}

func (j *journeyLab) wallet(e *expeditionLab) int {
	return e.coins + e.sale - e.wear - e.buy - j.fees
}

func (j *journeyLab) retire(h nxstore.Holding) {
	if h.Tpl == 0 {
		return
	}
	if h.Slot == 1 && h.Bind == 0 {
		j.unbanked += 30 + 10*(h.Tpl%1000)
		j.waiting++
	} else {
		j.retired++
		// Report an optional salvage route without silently recycling gear
		// or adding its powder to the main expedition ledger.
		if dust := nxstore.SalvagePowder(h); dust > 0 {
			j.recyclable++
			j.dustYield += dust
			if h.Bind != 0 {
				j.boundYield += dust
			}
		}
	}
}

func accessoryScore(h nxstore.Holding) int {
	if !nxstore.FieldAccessory(h) || h.Dur <= 0 {
		return 0
	}
	// Prefer the larger reserve. At equal level take the lucky item.
	return 2*(h.Tpl%1000) + h.Grade
}

func (j *journeyLab) keep(e *expeditionLab) {
	for _, g := range j.loot {
		switch {
		case g.Tpl == 2000008:
			j.powder++
		case g.Tpl >= 2000031 && g.Tpl <= 2000036:
			j.materials[g.Tpl-2000030]++
		case g.Tpl >= 1001001 && g.Tpl < 1090000 && e.a.job != 90:
			slot := 1
			if _, _, isWeapon := weaponInfo(g.Tpl); !isWeapon {
				// Named drops do not encode their equipment slot in the
				// last digit. Use the same restrictions as a player.
				slot = 0
				for _, candidate := range [...]int{2, 3, 4, 5, 6, 7, 8, 10, 11} {
					if canEquip(g.Tpl, e.a.job, e.a.level, candidate) {
						slot = candidate
						break
					}
				}
				if slot == 0 {
					continue
				}
				if slot == 8 && accessoryScore(j.gear[9]) < accessoryScore(j.gear[8]) {
					slot = 9
				}
			}
			h := nxstore.Holding{Tpl: g.Tpl, Qty: 1, Bind: g.Bind, Container: nxstore.BoxEquip, Slot: slot, Grade: g.Grade, Plus: g.Plus, MaxDur: 1000, Dur: 1000}
			prev := j.gear[slot]
			if slot == 1 {
				fit := canEquip(h.Tpl, e.a.job, e.a.level, slot)
				if j.pair > 0 && h.Grade != 1 {
					fit = false
				}
				if prev.Rune1 != 0 {
					// Keep the current sigil until another full pair is affordable.
					fit = fit && j.canEtch(e, h) && g.Tpl%1000 >= prev.Tpl%1000+12
				}
				if !fit || equippedBonus(&e.a, []nxstore.Holding{h}) <= equippedBonus(&e.a, []nxstore.Holding{prev}) {
					j.retire(h)
					continue
				}
				if off := j.gear[2]; off.Tpl != 0 && !nxstore.MatchingHands(h.Tpl, off.Tpl) {
					j.retire(off)
					j.gear[2] = nxstore.Holding{}
				}
			} else if slot == 2 {
				if !nxstore.MatchingHands(j.gear[1].Tpl, h.Tpl) || prev.Dur > 0 && h.Tpl%1000 <= prev.Tpl%1000 {
					continue
				}
				j.offhands++
			} else if slot >= 8 && slot <= 10 {
				idx := h.Tpl/1000 - 1061
				if idx < 0 || idx >= len(j.accessoryDrops) {
					continue
				}
				j.accessoryDrops[idx]++
				if accessoryScore(h) <= accessoryScore(prev) {
					continue
				}
				j.accessoryChanges[idx]++
			} else if armourBonus(h) <= armourBonus(prev) {
				continue
			}
			j.retire(prev)
			if nxstore.BindsOnEquip(h.Tpl, h.Grade) {
				h.Bind = nxstore.BindStarter
			}
			switch h.Tpl / 1000 {
			case 1074:
				j.regional[0]++
			case 1064, 1076:
				j.regional[1]++
			case 1077, 1078:
				j.regional[h.Tpl/1000-1075]++
			}
			if e.hour != nil && slot != 1 {
				e.hour.ref += referenceGear(h.Tpl, h.Grade)
			}
			j.gear[slot] = h
			j.changes++
		}
	}
	j.loot = j.loot[:0]
	j.refresh(e)
}

func (j *journeyLab) canEtch(e *expeditionLab, h nxstore.Holding) bool {
	if j.pair == 0 || h.Grade > 1 || h.Rune1 != 0 || j.powder < 2 || h.MaxDur > 0 && h.Dur == 0 {
		return false
	}
	i := j.pair - 30
	if j.materials[i] == 0 || j.materials[i+1] == 0 {
		return false
	}
	if _, ok := j.rules.Fit(h.Tpl/1000-1000, []int{2000000 + j.pair, 2000001 + j.pair}); !ok {
		return false
	}
	fee, ok := j.rules.SocketCoin(601, h.Tpl%1000)
	return ok && int(2*fee) <= j.wallet(e)
}

func (j *journeyLab) returnToTown(e *expeditionLab) {
	j.visits++
	e.now += 20 * 45
	e.sale += j.unbanked
	j.unbanked, j.waiting = 0, 0
	// The board route is opt-in. Only visit on a regular town stop, using
	// the live proof requirement. SkillKnown still checks the level gate.
	if j.huntBook && e.a.job >= 1 && e.a.job <= 5 {
		e.a.hunt.ChooseKit("stand")
	}
	for slot, h := range j.gear {
		cost, ok := repairFee(h)
		if !ok {
			continue
		}
		if int(cost) > j.wallet(e) {
			j.shortages++
			continue
		}
		e.wear += int(cost)
		j.gear[slot].Dur = h.MaxDur
	}
	h := &j.gear[1]
	if j.canEtch(e, *h) {
		fee, _ := j.rules.SocketCoin(601, h.Tpl%1000)
		j.fees += int(2 * fee)
		j.powder -= 2
		j.materials[j.pair-30]--
		j.materials[j.pair-29]--
		h.Rune1 = 2000000 + j.pair
		h.Rune2 = h.Rune1 + 1
		h.Bind = 1
		j.etched++
	}
	// Prefer life before mana. A declined purchase grants nothing.
	for i := range e.pots {
		tier := 0
		if j.mediumHP && i == 0 && e.a.level >= 40 {
			tier = 1
		}
		price, _ := potionPrice(int64(2100001 + 10*i + tier))
		want := max(0, []int{24, 12}[i]-e.stock(i))
		qty := min(want, j.wallet(e)/price)
		e.buy += qty * price
		e.pots[i][tier] += qty
		if qty < want {
			j.shortages++
		}
	}
	j.refresh(e)
}

func (j *journeyLab) step(e *expeditionLab, pool [][]night.MobActor) {
	before := e.downs
	pack := pool[j.rng.Intn(len(pool))]
	e.a.zoneKey = pack[0].Zone
	e.fight(pack, true)
	e.now += 80
	j.keep(e)
	if e.hour != nil && e.now >= 72000 {
		return
	}
	if e.downs > before || j.waiting >= 24 || j.canEtch(e, j.gear[1]) ||
		e.stock(0) == 0 && e.a.hp*2 < e.a.maxHP && j.wallet(e) >= 100 ||
		j.gear[1].MaxDur > 0 && j.gear[1].Dur < 100 ||
		j.gear[2].MaxDur > 0 && j.gear[2].Dur < 100 {
		j.returnToTown(e)
	}
}

func TestJourneyStarterRoutes(t *testing.T) {
	groups := labGroups()
	for _, card := range fieldCards {
		var j journeyLab
		e := j.init(&dataspec.NextPack{}, card, 71051, 0, 0)
		a := &e.a
		if a.level != 1 || a.mainTemplate == 0 || a.mainTemplate != j.gear[1].Tpl {
			t.Fatalf("card %d missing starting weapon", card)
		}
		if a.job == 90 {
			if a.mainTemplate != 1090001 || j.gear[4].Tpl != 1090002 || j.gear[11].Tpl != 1090003 {
				t.Fatal("hero outfit", card)
			}
		} else {
			origin, ok := progress.OriginOf(a.job, a.sex)
			if !ok || j.gear[origin.Slot].Tpl != origin.Tpl || !canEquip(a.mainTemplate, a.job, 1, 1) {
				t.Fatal("origin", card)
			}
		}
		for _, h := range j.gear {
			if h.Tpl != 0 && (h.Dur != 1000 || h.Bind != nxstore.BindStarter || nxstore.SalvagePowder(h) != 0) {
				t.Fatal("invalid starter", card, h)
			}
		}
		for lv := 1; lv <= 10; lv++ {
			if len(labPool(groups, a.job, lv)) == 0 {
				t.Fatal("unreachable starter hunt", card, lv)
			}
		}
	}
	for lv := 11; lv < 200; lv++ {
		pool := labPool(groups, 1, lv)
		if len(pool) == 0 || progress.FieldXP(lv, pool[0][0].Level, false) == 0 {
			t.Fatal("no productive pack", lv)
		}
	}
}

func TestJourneyRegionalGear(t *testing.T) {
	p := atlasPack(t)
	var j journeyLab
	e := j.init(p, 3, 77, 0, 0)
	e.a.level, e.a.training.Level = 190, 190
	j.gear[5] = nxstore.Holding{} // compare against empty slots
	j.refresh(&e)
	for _, tc := range []struct {
		zone                     string
		level, slot, tpl, armour int
	}{
		{"frostvalley.drift", 58, 11, 1064058, 11},
		{"wasteland.camp", 147, 4, 1077147, 53},
		{"wasteland.citadel", 187, 5, 1078187, 72},
	} {
		before := e.a.gearArmour
		j.loot = regionLoot(tc.zone, 3, 190, tc.level, true, func(string) int { return 0 })
		j.keep(&e)
		if j.gear[tc.slot].Tpl != tc.tpl || e.a.gearArmour-before != tc.armour {
			t.Errorf("wrong %s gear: slot %d got %d, armour gain %d", tc.zone, tc.slot, j.gear[tc.slot].Tpl, e.a.gearArmour-before)
		}
	}
	j.loot = []night.Grant{{Tpl: 1074040, Grade: 1}}
	j.keep(&e)
	if j.gear[1].Bind != nxstore.BindStarter || j.gear[1].Tpl != 1074040 {
		t.Error("expected bound spine bow", j.gear[1])
	}
	j.loot = []night.Grant{{Tpl: 1023190, Grade: 1}}
	j.keep(&e)
	if j.gear[1].Tpl != 1023190 || j.unbanked != 0 {
		t.Error("sold a bound bow", j.unbanked)
	}
	j.loot = []night.Grant{{Tpl: 1076050, Grade: 1}, {Tpl: 1078195, Grade: 3}, {Tpl: 1042190, Grade: 7}}
	j.keep(&e)
	if j.gear[11].Tpl != 1064058 || j.gear[4].Tpl != 1077147 || j.gear[5].Tpl != 1078187 {
		t.Fatal("invalid replacement")
	}
	if j.regional != [4]int{1, 1, 1, 1} {
		t.Fatal("wrong number of regional replacements", j.regional)
	}
}

func TestJourneyRewardZone(t *testing.T) {
	var j journeyLab
	e := j.init(atlasPack(t), 1, 97, 0, 0)
	pack := labPool(labGroups(), 1, 1)[0]
	j.step(&e, [][]night.MobActor{pack})
	if e.a.zoneKey != pack[0].Zone {
		t.Fatal("missing regional loot context", e.a.zoneKey, pack[0].Zone)
	}
}

func TestJourneyTownChoices(t *testing.T) {
	var j journeyLab
	e := j.init(atlasPack(t), 5, 71051, 0, 0)
	j.starterOnly, j.mediumHP, j.huntBook = true, true, true
	for range 9 {
		e.a.recordBeast()
	}
	e.a.level = 9
	e.coins = 499
	j.returnToTown(&e)
	if e.pots[0] != [3]int{4, 0, 0} || j.wallet(&e) != 99 || e.a.hunt.Book2 {
		t.Fatal("unearned proof or early medium", e.pots, j.wallet(&e), e.a.hunt)
	}
	e.a.recordBeast()
	j.returnToTown(&e)
	if !e.a.hunt.Book2 || e.a.knows(502) {
		t.Fatal("level gate", e.a.hunt)
	}
	e.a.level = 40
	e.coins += 20*400 + 12*100
	j.returnToTown(&e)
	if !e.a.knows(502) || e.a.knows(503) || e.a.knows(504) || e.pots[0] != [3]int{4, 20, 0} || e.pots[1] != [3]int{12, 0, 0} || j.wallet(&e) != 99 {
		t.Fatal("mixed refill", e.a.hunt, e.pots, j.wallet(&e))
	}
}

// Compare the optional town grant against an otherwise identical opening.
// Each card gets the same seed under both loadouts. No free town purchases.
func TestOpeningSuppliesLab(t *testing.T) {
	out := os.Getenv("BALANCE_OUT")
	if out == "" || os.Getenv("BALANCE_OPENING") != "1" {
		t.Skip("set BALANCE_OPENING and BALANCE_OUT for the opening replay")
	}
	if err := os.MkdirAll(out, 0755); err != nil {
		t.Fatal(err)
	}
	p, groups := atlasPack(t), labGroups()
	write := labCSV(t, "opening", "focus", "card", "seed", "policy", "supplies", "packs", "level", "kills", "deaths", "lv1", "lv3", "timeouts", "seconds", "purchases", "wallet", "reds", "blues")
	for _, base := range []int{71051, 8071051, 17441591} {
		for id := range 120 {
			seed := int64(base + id*577)
			for _, card := range fieldCards {
				for _, supplies := range []bool{false, true} {
					var j journeyLab
					e := j.init(p, card, seed, 0, id%3)
					if supplies {
						e.pots[0][0], e.pots[1][0] = 5, 3
					}
					var deaths [11]int
					packs := 0
					for e.a.level < 11 {
						if packs >= 300 {
							t.Fatal("stalled", card, seed, supplies)
						}
						lv, before := e.a.level, e.downs
						j.step(&e, labPool(groups, e.a.job, lv))
						deaths[lv] += e.downs - before
						packs++
					}
					write(labFocus, card, seed, id%3, supplies, packs, e.a.level, e.kills, e.downs, deaths[1], deaths[3], e.aborts,
						float64(e.now)/20, e.buy, j.wallet(&e), e.stock(0), e.stock(1))
				}
			}
		}
	}
}

// BALANCE_TRIPS is separate from the fast CI checks. Each row is a cumulative
// checkpoint so the differences between rows include all cash and time costs.
func TestCampaignLab(t *testing.T) {
	out := os.Getenv("BALANCE_OUT")
	if out == "" || os.Getenv("BALANCE_TRIPS") == "" {
		t.Skip("extended progression test")
	}
	n, err := strconv.Atoi(os.Getenv("BALANCE_TRIPS"))
	if err != nil || n < 1 || n > 200 {
		t.Fatal("BALANCE_TRIPS must be in 1..200")
	}
	if err = os.MkdirAll(out, 0755); err != nil {
		t.Fatal(err)
	}
	p, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	write := labCSV(t, "campaign", "job", "seed", "policy", "pair", "checkpoint", "level", "packs", "kills", "deaths", "timeouts", "hours", "coins", "sales", "unbanked", "purchases", "repairs", "etchFees", "wallet", "visits", "shortages", "breaks", "newEquipment", "etchedPairs", "retired", "shards", "powder", "heldLevel", "basic", "s1", "s2", "s3", "s4", "recyclable", "dustYield", "boundYield", "spineBows", "cloaks", "cuirasses", "gloves", "offhands", "ringDrops", "crestDrops", "rings", "crests", "ringHP", "crestMP", "accessoryLuck", "offLevel", "mainID")
	groups := labGroups()
	starterOnly := os.Getenv("BALANCE_STARTER_ONLY") == "1"
	support := os.Getenv("BALANCE_SUPPORT")
	if support != "" && support != "medium" && support != "second" {
		t.Fatal("BALANCE_SUPPORT must be medium, second or empty")
	}
	if support == "second" && !starterOnly {
		t.Fatal("second-book comparison needs BALANCE_STARTER_ONLY=1")
	}
	only := os.Getenv("BALANCE_ONLY_CARD")
	found := false
	for _, job := range fieldCards {
		if only != "" && only != strconv.Itoa(job) {
			continue
		}
		found = true
		profession, _ := labIdentity(job)
		for id := 0; id < n; id++ {
			for _, pair := range []int{0, map[int]int{1: 33, 2: 35, 3: 31, 4: 35, 5: 31, 90: 33}[profession]} {
				j := journeyLab{}
				seed := int64(71051 + id*577)
				if os.Getenv("BALANCE_CONFIRM") == "1" {
					seed += 8000000
				}
				e := j.init(p, job, seed, pair, id%3)
				j.starterOnly = starterOnly
				j.mediumHP, j.huntBook = support == "medium", support == "second"
				checkpoint, old, stuck := 5, 0, 0
				var pool [][]night.MobActor
				for i := 1; i <= 120000; i++ {
					if old != e.a.level {
						pool = labPool(groups, profession, e.a.level)
						old = e.a.level
						stuck = 0
					}
					if len(pool) == 0 {
						t.Fatal("no target", job, old)
					}
					j.step(&e, pool)
					if j.wallet(&e) < 0 {
						t.Fatal("borrowed", job, old)
					}
					stuck++
					stop := stuck >= 1600 || i == 120000
					if e.a.level < checkpoint && !stop {
						continue
					}
					write(job, seed, e.policy, pair, checkpoint, e.a.level, i, e.kills, e.downs, e.aborts, float64(e.now)/72000, e.coins, e.sale, j.unbanked, e.buy, e.wear, j.fees, j.wallet(&e), j.visits, j.shortages, j.broken, j.changes, j.etched, j.retired, e.shards, e.powder, j.gear[1].Tpl%1000, e.use[0], e.use[1], e.use[2], e.use[3], e.use[4], j.recyclable, j.dustYield, j.boundYield, j.regional[0], j.regional[1], j.regional[2], j.regional[3], j.offhands, j.accessoryDrops[0], j.accessoryDrops[1], j.accessoryChanges[0], j.accessoryChanges[1], e.a.accessories.life, e.a.accessories.mana, e.a.accessories.luck, j.gear[2].Tpl%1000, j.gear[1].Tpl)
					if e.a.level >= 200 || stop {
						t.Logf("job %d seed %d pair %d level %d packs %d", job, seed, pair, e.a.level, i)
						break
					}
					checkpoint += 5
				}
			}
		}
	}
	if !found {
		t.Fatal("unknown BALANCE_ONLY_CARD", only)
	}
}
