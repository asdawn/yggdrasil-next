package gate

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/repo"
)

// Fixed-level stress runs hold the loadout and level constant. They do not
// assume free level-up heals. Kill income is credited in full; dropped weapons
// are sold, armour is ignored. Track outlays even if the wallet goes negative.
type expeditionLab struct {
	scoreSkill                                                                        func(no, points, score int) int
	focusAt                                                                           int
	gems                                                                              [3]int
	runeCounts                                                                        [6]int
	xpEarned                                                                          int
	hour                                                                              *hourCounter
	afterLoot                                                                         func(*expeditionLab, []night.Grant)
	afterKill                                                                         func(*actor, night.MobActor)
	trialRecovery                                                                     func(*expeditionLab, night.MobActor)
	journey                                                                           *journeyLab
	evasion                                                                           *bossEvasion
	audit                                                                             *impactAudit
	matchDeficit                                                                      bool
	bought                                                                            [3]int
	a                                                                                 actor
	pots                                                                              [2][3]int
	buy, wear, coins, sale, kills, downs, aborts, hit, now, nextCast, nextBasic, lock int
	shards, powder, upgrades, lootSlots, rank                                         int
	use                                                                               [7]int
	adjust                                                                            func(night.Skill) night.Skill
	policy                                                                            int
}

func (e *expeditionLab) stock(group int) int {
	bag := e.pots[group]
	return bag[0] + bag[1] + bag[2]
}

// Spend a dropped potion first. Prefer the smallest sufficient tier, or
// the largest in stock when none can cover the deficit. Use small refills
// unless the comparison specifically enables level-appropriate purchases.
func (e *expeditionLab) supply() {
	a := &e.a
	for i := 0; i < 2; i++ {
		value, limit, until := &a.hp, a.maxHP, a.pots.HPUntil
		if i == 1 {
			value, limit, until = &a.mp, a.maxMP, a.pots.MPUntil
		}
		if e.now < until || i == 0 && *value*10 > 7*limit || i == 1 && *value*2 > limit {
			continue
		}
		// Optional low-level comparisons only. Neither this experiment
		// nor the default 70%/50% policy triggers drinks on the live server.
		if e.audit != nil && (i == 0 && e.audit.laterHP && *value*2 > limit || i == 1 && e.audit.laterMP && *value*4 > limit) {
			continue
		}
		base := 2100001 + 10*i
		tier := -1
		for j, n := range e.pots[i] {
			if n == 0 {
				continue
			}
			tier = j
			p, _ := night.PotionOf(base + j)
			if p.Restore >= limit-*value {
				break
			}
		}
		if tier < 0 && e.journey != nil {
			continue
		}
		tpl := base + max(0, tier)
		if tier < 0 && e.matchDeficit {
			ceiling := 0
			if a.level >= 110 {
				ceiling = 2
			} else if a.level >= 40 {
				ceiling = 1
			}
			for tpl < base+ceiling {
				dose, _ := night.PotionOf(tpl)
				if dose.Restore >= limit-*value {
					break
				}
				tpl++
			}
		}
		if i == 0 && e.audit != nil && e.audit.reserve && tpl == 2100001 {
			small, _ := night.PotionOf(tpl)
			if small.Restore < limit-*value {
				tier, tpl = -1, 2100002
			}
		}
		a.pots.HP, a.pots.MP = 1, 1
		a.pots.Life, a.pots.Mana = a.hp, a.mp
		if !a.pots.Drink(e.now, limit, tpl) {
			continue
		}
		a.hp, a.mp = a.pots.Life, a.pots.Mana
		if e.audit != nil {
			e.audit.lastDose[i] = tpl
		}
		unit, _ := potionPrice(int64(tpl))
		if e.hour != nil {
			e.hour.supplies += unit
		}
		if tier >= 0 {
			e.pots[i][tier]--
		} else {
			e.bought[tpl-base]++
			e.buy += unit
			if e.audit != nil {
				e.audit.spend[i] += unit
			}
		}
	}
}

func (e *expeditionLab) collect(m night.MobActor, id int) {
	a := &e.a
	e.kills++
	xp := progress.FieldXP(a.level, m.Level, m.Elite)
	if a.job == 90 {
		xp *= 2
	}
	e.xpEarned += xp
	a.recordBeast()
	if e.trialRecovery != nil {
		e.trialRecovery(e, m)
	} else if e.afterKill != nil {
		e.afterKill(a, m)
		a.runicKill()
	} else {
		a.fieldRecovery(m.Level, m.Elite)
	}
	if a.climb != nil {
		return
	}
	money, items := fieldRewards(a, m.Level, m.Elite, uint32(id+1), e.now)
	e.coins += money
	if e.hour != nil {
		e.hour.loot(items)
	}
	if e.journey != nil {
		e.journey.xp += progress.FieldXP(a.level, m.Level, m.Elite)
		e.journey.loot = append(e.journey.loot, items...)
	}
	for _, it := range items {
		switch {
		case it.Tpl >= 2100001 && it.Tpl <= 2100003:
			e.pots[0][it.Tpl-2100001]++
		case it.Tpl >= 2100011 && it.Tpl <= 2100013:
			e.pots[1][it.Tpl-2100011]++
		case it.Tpl == nxstore.GemLife:
			e.gems[0]++
		case it.Tpl == nxstore.GemSoul:
			e.gems[1]++
		case it.Tpl == nxstore.GemHarmony:
			e.gems[2]++
		case it.Tpl == 2000008:
			e.powder++
		case it.Tpl >= 2000031 && it.Tpl <= 2000036:
			e.shards++
			e.runeCounts[it.Tpl-2000031]++
		case it.Tpl < 2000000:
			e.lootSlots++
			if _, lv, ok := weaponInfo(it.Tpl); ok {
				if e.journey == nil && it.Bind == 0 {
					e.sale += 30 + 10*lv
				}
				candidate := 3*lv + gearBoost(nxstore.Holding{Tpl: it.Tpl, Grade: it.Grade, Plus: it.Plus})
				if candidate > e.rank && lv <= a.level {
					e.upgrades++
					e.rank = candidate
				}
			}
		}
	}
	if e.afterLoot != nil {
		e.afterLoot(e, items)
	}
}

// The route plays with an explicit target. Committed ground attacks keep
// their centre, and a point spell never transfers later hits to a bystander.
func (e *expeditionLab) impact(row night.Skill, aim spellAim, mobs []night.MobActor, target int, committed bool) []night.Cand {
	a := &e.a
	reach := row.TargetReach()
	canHit := func(m night.MobActor) bool {
		if row.No == 0 {
			return night.WeaponReach(a.job, a.mainTemplate, m.X-a.x, m.Y-a.y)
		}
		return inReach(a.job, m.X-a.x, m.Y-a.y, reach)
	}
	if !committed || row.Kind == night.KindPoint {
		if target < 0 || target >= len(mobs) || mobs[target].HP <= 0 || !canHit(mobs[target]) {
			return nil
		}
		if row.Kind == night.KindPoint {
			return []night.Cand{{Eid: uint32(target + 1), Selected: true}}
		}
	}
	x, y := a.x, a.y
	locked := row.LocksArea() || row.ID == leapSkill
	if locked {
		x, y = aim.x, aim.y
	}
	candidates := make([]night.Cand, 0, len(mobs))
	for i, m := range mobs {
		if m.HP <= 0 || !locked && !canHit(m) {
			continue
		}
		candidates = append(candidates, night.Cand{
			Eid: uint32(i + 1), Selected: i == target, X: (m.X - x) * 1000, Y: (m.Y - y) * 1000,
		})
	}
	return aim.pick(row.Shape(), a.x, a.y, candidates)
}

// Default routes choose the nearest enemy for each new action, as before.
// The focus variant repeats clicks on the same living target, mirroring the
// PC attack loop. Neither policy transfers a cast already in flight.
var labFocus = os.Getenv("BALANCE_FOCUS") == "1"

// Account for the time between packs as movement. Circuit routes explicitly
// distinguish standing for a respawn from travel. Other labs spend 80 ticks
// gathering items and approaching the next pack, enough to drain all stacks.
func (e *expeditionLab) focusUntil(end int, moving bool) {
	if e.a.job != 3 || end <= e.focusAt {
		return
	}
	if e.a.level < 80 {
		e.focusAt = end
		return
	}
	for t := e.focusAt; t < end; t++ {
		e.a.focus.Tick(t, moving)
	}
	e.focusAt = end
}

func TestCampaignReturnResources(t *testing.T) {
	p := atlasPack(t)
	for _, card := range []int{3, 4, 5} {
		e := labSetup(p.Runes, card, 200, 200, 60, 0, 41)
		a := &e.a
		a.zoneKey = "wasteland.throne"
		if card == 3 {
			a.focus.F = 3
		} else {
			a.charge, a.lastSkill = 5, card*100+1
		}
		a.barrier = 50
		m := night.Encounter(a.zoneKey, "重击", 'R', 200, 0, false, 20, 20)
		m.Wind, m.Atk = 1, 1000000
		e.fight([]night.MobActor{m}, true)
		if e.downs != 1 || a.hp != a.maxHP || a.barrier != 0 || a.focus.F != 0 || a.charge != 0 || a.lastSkill != 0 {
			t.Errorf("card %d down=%d hp=%d/%d shield=%d focus=%d charge=%d previous=%d", card, e.downs, a.hp, a.maxHP, a.barrier, a.focus.F, a.charge, a.lastSkill)
		}
	}
}

func (e *expeditionLab) fight(pack []night.MobActor, rotation bool) {
	a := &e.a
	e.focusUntil(e.now, true)
	a.embers = nil // a new pack contains new monster lives
	mobs := append([]night.MobActor(nil), pack...)
	first := mobs[0]
	if e.audit != nil {
		e.audit.enter(e)
	}
	a.x, a.y = first.X-1, first.Y
	if a.job == 2 || a.job == 3 || a.job == 4 || a.job == 6 {
		a.x -= 4
	}
	attack, _ := a.attack()
	duration := e.now + 1200
	var skill night.Skill
	var power strikePower
	var aim spellAim
	targetAtStart := -1
	focus := -1
	committed := false
	seg, commit := 0, 0
	landed := false
	// A basic click may land between independent ground strikes. Give it
	// its own target and practice while preserving the cast's snapshot,
	// first-hit state and all subsequent strikes.
	resolve := func(skill night.Skill, power strikePower, aim spellAim, targetAtStart int, landed bool) bool {
		if skill.No == 0 {
			power = a.strikePower()
		}
		landings := e.impact(skill, aim, mobs, targetAtStart, true)
		practice := !landed && len(landings) > 0
		firstHit := practice && skill.No > 0
		if firstHit && e.audit != nil {
			e.audit.hits[skill.No]++
		}
		for _, c := range landings {
			m := &mobs[c.Eid-1]
			if !landed {
				landed = true
				if a.job != 90 {
					if e.journey != nil {
						e.journey.wear(1, 1)
						if a.offhand.skill != 0 {
							e.journey.wear(2, 1)
						}
					} else {
						e.wear += repairUnit(a.level)
						if a.offhand.skill != 0 {
							e.wear += offhandRepairUnit(a.level)
						}
					}
				}
			}
			a.critTick = e.now
			dmg, _ := power.damage(a, m, c.Eid, skill.Coeff)
			if skill.No == 0 {
				ticks, _ := night.BasicProfile(a.mainTemplate)
				dmg = night.BasicDamage(dmg, ticks)
			}
			m.Hurt(e.now, dmg)
			if skill.ID == night.FrostNova && dmg > 0 && !respawnObjective(m) {
				m.BindFrost(e.now)
			}
			if skill.ID == night.Fireball && dmg > 0 && m.HP > 0 {
				a.ignite(m, c.Eid, pendSeg{at: e.now}, power)
			}
			e.hit++
			if m.HP == 0 {
				e.collect(*m, int(c.Eid)-1)
			}
		}
		if firstHit {
			a.rally(skill.ID, e.now, len(landings), power)
		}
		if e.journey != nil && len(landings) > 0 {
			// An empty opening pulse does not consume the skill's first hit.
			e.journey.train(e, skill.No, practice)
			attack, _ = a.attack()
		}
		return landed
	}
	lastClick := -1
	var approaching bool
	recordClick := func(no, target int) {
		e.use[no]++
		if e.audit != nil {
			e.audit.actions++
			if lastClick >= 0 && lastClick != target && mobs[lastClick].HP > 0 {
				e.audit.switches++
			}
		}
		lastClick = target
	}
	basic := night.Skill{Coeff: night.B, Segs: []int{0}}
	extraBasic := -1
	for ; e.now < duration; e.now++ {
		if e.hour != nil && e.now >= 72000 {
			return
		}
		if len(a.embers) > 0 {
			left := a.embers[:0]
			for _, b := range a.embers {
				m := &mobs[b.target-1]
				if !m.ActiveLife(b.life) {
					continue
				}
				if b.at > e.now {
					left = append(left, b)
					continue
				}
				m.Hurt(e.now, b.damage(a, m))
				if m.HP == 0 {
					e.collect(*m, int(b.target)-1)
				}
			}
			a.embers = left
		}
		target, distance := -1, math.MaxInt
		hurt := 0
		evading := e.evasion != nil && e.evasion.step(a, mobs)
		if a.job == 3 {
			e.focusUntil(e.now+1, evading || approaching)
			approaching = false
		}
		if evading && !committed {
			// The live move tick cancels a spell in windup without spending
			// MP or starting cooldown. Already committed hits still resolve.
			seg = len(skill.Segs)
		}
		for i := range mobs {
			m := &mobs[i]
			if m.HP == 0 {
				continue
			}
			m.PlanRing(a.x, a.y, mobs, nil)
			if m.Tactic == night.Flank {
				m.PlanFlank(a.x, a.y, mobs, nil)
			}
			marked := false
			if a.parryUntil > e.now {
				_, marked = areaMarker(m)
			}
			dmg := m.Tick(e.now, a.x, a.y, a.arm, false, nil)
			if m.Tactic == night.Flank && m.Flanked(a.x, a.y, mobs) {
				dmg *= 2
			}
			if dmg > 0 && (mobSnap{parryUntil: a.parryUntil}).canParry(e.now, m, marked) {
				dmg, a.parryUntil = 0, 0
			}
			hurt += levelDamage(dmg, a.level, m.Level) + levelDamage(m.Rockfall(a.x, a.y, a.arm)+m.PillarWave(a.x, a.y, a.arm), a.level, m.Level)
			if dist := cellDistanceSquared(a.x, a.y, m.X, m.Y); dist < distance {
				distance = dist
				target = i
			}
		}
		if labFocus {
			if focus >= 0 && mobs[focus].HP > 0 {
				target = focus
			} else {
				focus = target
			}
		}
		if target < 0 {
			return
		}
		if hurt > 0 {
			damage := a.fieldDamage(hurt, e.now)
			a.hp -= damage
			if a.job != 90 && damage > 0 {
				if e.journey != nil {
					e.journey.damage(e, false)
				} else {
					e.wear += repairUnit(a.level)
				}
			}
			if a.hp <= 0 {
				if e.audit != nil {
					e.audit.down(e, mobs, target, damage, cheb(a.x, a.y, mobs[target].X, mobs[target].Y))
				}
				e.downs++
				// Live camp returns also clear cleric and assassin charges,
				// the previous builder, barriers and delayed attacks.
				a.resetFieldMotion()
				if a.level > 20 && a.job != 90 {
					if e.journey != nil {
						e.journey.damage(e, true)
					} else {
						e.wear += 6 * 20 * repairUnit(a.level)
						if a.offhand.skill != 0 {
							e.wear += 20 * offhandRepairUnit(a.level)
						}
					}
				}
				a.hp = a.maxHP
				e.now += 400
				return
			}
		}
		e.supply()
		if extraBasic >= 0 {
			resolve(basic, strikePower{}, spellAim{}, extraBasic, false)
			extraBasic = -1
		}
		if seg < len(skill.Segs) {
			if !committed && e.now >= commit && skill.No > 0 {
				m := mobs[targetAtStart]
				if m.HP <= 0 || skill.ID != leapSkill && !inReach(a.job, m.X-a.x, m.Y-a.y, skill.TargetReach()) {
					seg = len(skill.Segs)
					continue
				}
				if skill.ID == leapSkill {
					if !leapOpen(mobs, m.Zone, aim.x, aim.y) {
						seg = len(skill.Segs)
						continue
					}
					a.x, a.y = aim.x, aim.y
				}
				committed = true
				skill.Coeff, power = a.commitStrike(skill.ID, skill.Coeff)
				if skill.LocksArea() {
					aim.x, aim.y = m.X, m.Y
				}
				a.mp -= a.skillCost(skill)
				if e.audit != nil {
					e.audit.commits[skill.No]++
					e.audit.mana[skill.No] += a.skillCost(skill)
				}
				e.nextCast = commit + skill.CD
				e.lock = commit + skill.Rec
			}
			if e.now < commit+skill.Segs[seg] {
				// Use the same one-tick delay as an ordinary basic attack.
				// No new spell is selected during the shared cooldown.
				if committed && night.IndependentGround(skill.ID) && e.now >= e.lock && e.now >= e.nextBasic {
					m := mobs[target]
					if night.WeaponReach(a.job, a.mainTemplate, m.X-a.x, m.Y-a.y) {
						recordClick(0, target)
						extraBasic = target
						ticks, _ := night.BasicProfile(a.mainTemplate)
						e.nextBasic = e.now + ticks
					}
				}
				continue
			}
			landed = resolve(skill, power, aim, targetAtStart, landed)
			seg++
			continue
		}
		if e.now < e.lock {
			continue
		}
		mob := mobs[target]
		aim = spellAim{night.DirTo(a.x, a.y, mob.X, mob.Y), mob.X, mob.Y}
		choiceAim := aim
		choice := night.Skill{}
		best := 0
		if rotation && e.now >= e.nextCast {
			for n := 1; n <= 6; n++ {
				if e.audit != nil && e.audit.bound > 0 && e.audit.bound != n {
					continue
				}
				row, ok := night.SkillOf(a.job*100 + n)
				if !ok || row.Coeff <= 0 || !night.SkillKnown(a.job, a.level, true, true, true, row.ID) {
					continue
				}
				// Stress the route of a player who has not claimed books or
				// advancements. Hero skills still unlock at their normal levels.
				if (e.journey != nil && e.journey.starterOnly || e.audit != nil && e.audit.name == "untrained") && !a.knows(row.ID) {
					continue
				}
				if e.adjust != nil {
					row = e.adjust(row)
				}
				row = a.empowered(row)
				if a.skillCost(row) > a.mp {
					continue
				}
				preview := aim
				if row.ID == leapSkill {
					// The lab has open terrain. It still respects occupants
					// and danger markers both now and after windup.
					preview, ok = leapLanding(a.x, a.y, &mob, row, func(x, y int) bool {
						return leapOpen(mobs, mob.Zone, x, y)
					})
					if !ok {
						continue
					}
				}
				targets := e.impact(row, preview, mobs, target, false)
				base := row
				row.Coeff = a.previewCoeff(row.ID, row.Coeff)
				score := len(targets) * len(row.Segs) * row.Coeff * 100 / (row.Wind + row.Rec + 12 + row.Segs[len(row.Segs)-1]/2)
				switch e.policy {
				case 1: // sustained damage, weighting the shared cooldown
					score = score * 100 / (45 + row.CD)
				case 2: // avoid overkill and excess mana on a wounded group
					potential := 0
					for _, t := range targets {
						enemy := mobs[t.Eid-1]
						hit := night.Strike(attack, row.Coeff, enemy.Armor, a.level, night.B, false, false, false)
						potential += min(enemy.HP, hit*len(row.Segs))
					}
					score = potential * 100 / (a.skillCost(row) + 12)
				}
				if e.scoreSkill != nil {
					score = e.scoreSkill(row.No, a.charge, score)
				}
				if score > best {
					best = score
					// Choose using visible stacks. Release recalculates after
					// windup, without applying the preview bonus twice.
					choice = base
					choiceAim = preview
				}
			}
		}
		if best == 0 {
			if !night.WeaponReach(a.job, a.mainTemplate, mob.X-a.x, mob.Y-a.y) {
				approaching = true
				if e.now%5 == 0 {
					a.x += max(-1, min(1, mob.X-a.x))
					a.y += max(-1, min(1, mob.Y-a.y))
				}
				continue
			}
			if e.now < e.nextBasic {
				continue
			}
			choice = basic
			ticks, _ := night.BasicProfile(a.mainTemplate)
			e.nextBasic = e.now + ticks
		}
		recordClick(choice.No, target)
		aim = choiceAim
		skill, commit, seg, landed = choice, e.now+choice.Wind, 0, false
		targetAtStart, committed = target, false
	}
	e.aborts++
}

func TestEnduranceLab(t *testing.T) {
	out := os.Getenv("BALANCE_OUT")
	if out == "" {
		t.Skip("set BALANCE_OUT for the economic and pack probes")
	}
	if err := os.MkdirAll(out, 0755); err != nil {
		t.Fatal(err)
	}
	p, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	write := labCSV(t, "expeditions", "job", "level", "rotation", "pair", "groups", "kills", "deaths", "timeouts", "minutes", "coins", "sales", "repairs", "potionSpend", "net", "spareHP", "spareMP", "gear", "recordWeaponUpgrades", "runes", "powder", "basic", "skill1", "skill2", "skill3", "skill4")
	groups := [][]night.MobActor{}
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
	for _, job := range []int{1, 2, 3, 90} {
		for _, lv := range []int{5, 10, 20, 35, 50, 70, 85, 95, 100, 115, 140, 165, 185, 199} {
			pool := [][]night.MobActor{}
			for _, g := range groups {
				m := g[0]
				if lv <= 10 && parentOf(m.Zone) != map[int]string{1: "grassland", 2: "shadowmoor", 3: "greenmarch", 90: "grassland"}[job] {
					continue
				}
				if max(lv-m.Level, m.Level-lv) <= 5 {
					pool = append(pool, g)
				}
			}
			if len(pool) == 0 {
				t.Fatal("unreachable", job, lv)
			}
			for _, pair := range []int{0, 31, 33, 35} {
				if job == 3 && pair > 31 {
					continue
				}
				for _, rotation := range []bool{false, true} {
					if !rotation && pair != 0 {
						continue
					}
					e := expeditionLab{a: actor{job: job, sex: 2, cid: 7501, level: lv}}
					a := &e.a
					if job == 1 {
						a.sex = 1
					}
					a.hunt.Beasts = 100
					axis, _ := progress.MainAxis(a.baseJob())
					a.invested[axis] = progress.Budget(lv) * 3 / 5
					a.invested[2] = progress.Budget(lv) - a.invested[axis]
					hand := nxstore.Holding{Tpl: map[int]int{1: 1001000, 2: 1003000, 3: 1002000, 90: 1090000}[job] + lv, Slot: 1, Container: 2, MaxDur: 1000, Dur: 1000}
					if job == 90 {
						hand.Tpl, hand.Grade = 1090001, 5
					}
					if pair != 0 {
						hand.Rune1 = 2000000 + pair
						hand.Rune2 = hand.Rune1 + 1
					}
					gear := []nxstore.Holding{hand}
					if job != 90 {
						for s := 3; s <= 7; s++ {
							gear = append(gear, nxstore.Holding{Tpl: 1028000 + 1000*s + lv, Slot: s, Container: 2, MaxDur: 1000, Dur: 1000})
						}
					}
					a.loadEquipment(gear, p.Runes)
					a.weaponBonus = equippedBonus(a, gear)
					e.rank = a.weaponBonus
					a.hp = a.maxHP
					a.mp = a.maxMP
					const cycles = 40
					for i := 0; i < cycles; i++ {
						e.fight(pool[i%len(pool)], rotation)
						e.now += 80
					}
					write(job, lv, rotation, pair, cycles, e.kills, e.downs, e.aborts, float64(e.now)/1200, e.coins, e.sale, e.wear, e.buy, e.coins+e.sale-e.wear-e.buy, e.stock(0), e.stock(1), e.lootSlots, e.upgrades, e.shards, e.powder, e.use[0], e.use[1], e.use[2], e.use[3], e.use[4])
				}
			}
		}
	}
}
