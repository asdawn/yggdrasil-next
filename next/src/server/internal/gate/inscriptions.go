package gate

import (
	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/next/attire"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

// Passive values are rebuilt from the equipped instance. Proc clocks stay
// on the actor so a weapon swap cannot reset the internal cooldown.
type inscription struct {
	first, second                                       int
	life, mana, armour, haste, hit, resist, luck, skill int
}

func (r inscription) has(id int) bool     { return r.first == id || r.second == id }
func (r inscription) ordered(id int) bool { return r.first == id && r.second == id+1 }

func readRunes(h nxstore.Holding, rules dataspec.NextRuneRules) inscription {
	if h.Rune1 == 0 || h.Grade > 1 && h.Tpl != 1090001 || (h.MaxDur > 0 && h.Dur == 0) {
		return inscription{}
	}
	holes := [2]int{h.Rune1, h.Rune2}
	n := 1
	if h.Rune2 != 0 {
		n++
	}
	fit, ok := rules.Fit((h.Tpl-1000000)/1000, holes[:n])
	if !ok {
		return inscription{}
	}
	v := fit.Stats
	r := inscription{first: h.Rune1, second: h.Rune2, life: v["hp"], mana: v["mp"], armour: v["armor"], haste: v["haste_bp"], hit: v["hit_bp"], resist: v["resist_bp"], luck: v["luck"], skill: v["skill"]}
	if r.has(2000032) {
		r.luck = 80
	}
	if r.has(2000036) {
		r.skill = 1
	}
	return r
}

// An extra skill rank improves only an already learned damaging first skill.
// Never modify the permanent training record, skill mask or book ownership.
func (a *actor) empowered(row night.Skill) night.Skill {
	if p, ok := progress.OriginOf(a.job, a.sex); ok && !a.jobless() && p.Skill == row.ID {
		if p.Bonus > 0 {
			row.Coeff = row.Coeff * (100 + p.Bonus) / 100
		} else {
			row.CD = max(1, (row.CD*(100+p.Bonus)+50)/100)
		}
	}
	if row.ID == 606 {
		row.Coeff = row.Coeff * (100 + 6*a.charge) / 100
	}
	if row.ID == 602 || row.ID == 605 {
		row.Coeff = row.Coeff * (100 + 3*a.charge) / 100
	}
	if row.No == 1 && a.runes.skill > 0 {
		row.Coeff = row.Coeff * (100 + 8*a.runes.skill) / 100
	}
	if a.runes.haste > 0 {
		row.CD = max(1, row.CD*night.B/(night.B+a.runes.haste))
	}
	// Keep the rune's existing whole-tick duration. Add main-hand
	// mastery to that same haste pool and round only its marginal effect.
	// At 20 Hz flooring again would take a full tick off even a short
	// first skill for the very first half-percent of mastery.
	if a.mainTemplate != 0 && a.training.Gear > 0 {
		base := night.B + a.runes.haste
		speed := base + 50*progress.MasteryTier("gear", a.training.Gear, a.level)
		row.CD = max(1, (row.CD*base+speed/2)/speed)
	}
	if a.runes.ordered(2000031) {
		row.CD = max(1, (row.CD*92+50)/100)
	}
	return row
}
func (a *actor) runicHit(dmg, now int) int {
	if dmg <= 0 {
		return 0
	}
	dmg = a.sheath.absorb(now, dmg)
	absorbed := min(dmg, a.barrier)
	a.barrier -= absorbed
	dmg -= absorbed
	if dmg == 0 {
		return 0
	}
	bp := min(9000, a.runes.resist+a.gearStats.reduce*100)
	if a.runes.has(2000033) {
		if now >= a.wardReady {
			a.wardReady = now + 160
			a.wardUntil = now + 60
		}
		if now < a.wardUntil {
			bp += 1200
		}
	}
	return max(1, dmg*(night.B-bp)/night.B)
}
func (a *actor) runicKill() {
	if a.runes.has(2000034) {
		heal := max(1, a.maxHP/100)
		if a.runes.ordered(2000033) {
			heal *= 2
		}
		a.hp = min(a.maxHP, a.hp+heal)
	}
	if a.runes.has(2000035) {
		// Every defeated target pays separately, including area attacks.
		a.mp = min(a.maxMP, a.mp+max(1, a.maxMP/400))
	}
}
func (a *actor) loadEquipment(holds []nxstore.Holding, rules dataspec.NextRuneRules) {
	a.runes = inscription{}
	a.accessories = accessoryBonus{}
	a.gearArmour = 0
	a.gearStats = outfitBonus{}
	w := a.wearer()
	active := func(h nxstore.Holding) bool {
		return !attire.Has(h.Tpl) || (attire.ValidGrade(h.Tpl, h.Grade) && w.CanEquip(h.Tpl, h.Slot))
	}
	var focusBoot int64
	var main, off int
	for _, h := range holds {
		if h.Container != nxstore.BoxEquip || !active(h) || h.MaxDur > 0 && h.Dur <= 0 {
			continue
		}
		if h.Slot != 2 {
			a.gearStats.add(h)
		}
		if h.Slot == 1 {
			a.runes = readRunes(h, rules)
			if h.Dur > 0 {
				main = h.Tpl
			}
		}
		if h.Slot == 2 && h.Dur > 0 {
			off = h.Tpl
		}
		if h.Slot == 7 && h.Tpl == 1073022 && h.Dur > 0 {
			focusBoot = h.IID
		}
		if h.Slot >= 8 && h.Slot <= 10 {
			a.addAccessory(h)
		}
		a.gearArmour += armourBonus(h)
	}
	a.focus.KeepBoot(focusBoot)
	a.offhand = a.offhandBonus(main, off)
	a.runes.applyCharm(holds)
	for _, h := range holds {
		if h.Container != nxstore.BoxEquip || !active(h) || h.Dur <= 0 {
			continue
		}
		if h.Slot == 2 && a.offhand.skill != 0 {
			a.gearStats.add(h)
		}
		for _, stone := range []int{h.Jewel1, h.Jewel2} {
			if !nxstore.SocketStone(stone) {
				continue
			}
			t := stone % 10
			switch (stone - 2010000) / 10 {
			case 0:
				a.runes.life += t * 24
			case 1:
				a.runes.mana += t * 18
			case 2:
				a.runes.luck += t * 30
			case 3:
				a.gearArmour += t * 4
			case 4:
				a.runes.resist += t * 100
			}
		}
	}
	a.gearStats.activate()
	updateLimits(a)
	a.hp = min(a.maxHP, a.hp)
	a.mp = min(a.maxMP, a.mp)
}

func armourBonus(h nxstore.Holding) int {
	if h.MaxDur <= 0 || h.Dur <= 0 {
		return 0
	}
	if h.Slot == 11 && (nxstore.ArmouredCloak(h.Tpl) || h.Tpl == 1090003) {
		return max(1, h.Tpl%1000/6) + gearBoost(h)
	}
	if h.Slot >= 3 && h.Slot <= 7 {
		return max(1, h.Tpl%1000/3) + gearBoost(h)
	}
	return 0
}

func gearBoost(h nxstore.Holding) int {
	lv := h.Tpl % 1000
	base := max(0, h.Grade-1) * (1 + lv/40)
	return base + h.Addition + 3*h.Plus + max(0, h.Plus-9)*(max(0, h.Plus-9)+1)/2
}

func (n *nxConn) engrave(r itemRequest) {
	if n.roadID != 0 || n.act.hp <= 0 || n.act.layer != 0 || !dataspec.Town(n.act.mapKey) || n.s.pack == nil ||
		r.srcBox != nxstore.BoxBag || r.dstBox != nxstore.BoxEquip || r.dstSlot != 1 {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeRange, 0, 0))
		return
	}
	op := nxstore.Etch{
		Source: r.iid, SourceRev: r.revision, Slot: int(r.srcSlot), SourceQty: int(r.qty),
		Weapon: r.q16, WeaponRev: r.q22, Clear: r.verb == 12,
	}
	bag, err := n.s.dir.Engrave(n.aid, n.act.cid, n.conn, op, n.s.pack.Runes)
	if err != nil {
		n.write(wire.MsgReject, rejectBody(0, nil, shopCode(err), 0, 0))
		return
	}
	n.act.bagRev = bag
	if coin, rev, err := n.s.dir.Wallet(n.act.cid); err == nil {
		n.act.coins, n.act.walletRev = coin, rev
	}
	n.writeSnapshot()
}

// A geometric tail with a 44% continuation rate. Quartering the draw
// guarantees elite equipment at least +1. Preserve the seasonal +11 cap.
func fieldEnhancement(level int, elite bool, roll int) int {
	limit := min(11, 1+level/18)
	if elite {
		roll /= 4
	}
	value := 0
	for value < limit && roll < 4400 {
		value++
		roll = roll * 100 / 44
	}
	return value
}

// Modest overlevel taper. A high-level player revisiting an old map
// can still collect low-level gear. The coin factor bottoms out at 65%.
func fieldCoin(coin, level, enemy int) int {
	d := max(0, min(10, level-enemy-15))
	return coin * (200 - 7*d) / 200
}

// roster.kit bits 0..14 hold books, promotions, checkpoints and honours.
// Set these three pending bits only on the corresponding kill. Old saves
// beyond the milestones must not receive the lessons a second time.
const (
	lessonLife = 1 << (15 + iota)
	lessonFirstRune
	lessonSecondRune
	pendingLessons = lessonLife | lessonFirstRune | lessonSecondRune
)

// A gem and one ordered pair of rune and powder replace independent rolls.
// If both runes are overdue, the second waits for the next eligible kill.
func (a *actor) takeTeachingDrops(eligible bool) int {
	switch a.hunt.Beasts {
	case 1:
		a.advances |= lessonLife
	case 4:
		a.advances |= lessonFirstRune
	case 9:
		a.advances |= lessonSecondRune
	}
	if !eligible {
		return 0
	}
	give := a.advances & pendingLessons
	if give&lessonFirstRune != 0 {
		give &^= lessonSecondRune
	}
	a.advances &^= give
	return give
}

// Every roll (including the guaranteed starter set) comes through the same
// path in the numerical lab and the live server. Domains are independent.
func fieldRewards(a *actor, level int, elite bool, eid uint32, tick int) (int, []night.Grant) {
	return new(fieldRoll).rewards(a, level, elite, eid, tick)
}

func (r *fieldRoll) rewards(a *actor, level int, elite bool, eid uint32, tick int) (int, []night.Grant) {
	legend := a.legend
	cid, job, wearer, luck := a.cid, a.job, a.level, fieldLuck(a)
	if f := r.first; f != nil {
		legend = f.legend
		cid, job, wearer, luck = f.owner, f.job, f.level, f.luck
	}
	r.doubleShare = legend == 39
	roll := func(domain string) int { return night.Basis(cid, eid, tick, domain) }
	// A guaranteed weapon replaces the random weapon slot. Keep exactly
	// one roll, fitted to the player reaching this personal milestone.
	milestone := weaponMilestone(a.job, int(a.hunt.Beasts))
	job = nxstore.GearJob(job)
	weaponJob := job
	if milestone {
		weaponJob = nxstore.GearJob(a.job)
	}
	coin, items := night.KillGrants(elite, level, weaponJob, roll("gear"), roll("quality"), roll("pot"), luck)
	if milestone {
		items = fieldGear(a, level, items)
		for i, it := range items {
			if _, _, ok := weaponInfo(it.Tpl); ok {
				r.markPersonal(i)
			}
		}
	} else {
		items = fieldWeapon(job, wearer, 0, level, items)
	}
	arm, armourMilestone := armourDrop(a, level)
	if armourMilestone {
		arm.Grade, _ = night.RollGrade(0, roll("armour.grade"), elite, luck)
		r.markPersonal(len(items))
		items = append(items, arm)
	}
	for i, it := range items {
		if it.Tpl < 1001001 || it.Tpl >= 1090000 && !attire.Has(it.Tpl) {
			continue
		}
		if it.Grade == 0 {
			items[i].Grade = 1
		}
		// All first-kill starter sets are plain and personal.
		if milestone && a.hunt.Beasts == 1 {
			items[i].Grade = 1
			continue
		}
		domain := "weapon.plus"
		if it.Tpl >= 1030000 {
			domain = "armour.plus"
		}
		items[i].Plus = fieldEnhancement(level, elite, roll(domain))
	}
	// Random materials follow the same opening level as their loot claim.
	// A finisher can only replace a roll with an eligible personal reward.
	claimXP := progress.FieldXP(wearer, level, elite) > 0
	eligible := progress.FieldXP(a.level, level, elite) > 0
	lessons := a.takeTeachingDrops(eligible)
	k := a.hunt.Beasts
	// Noa only unlocks foreign main hands. Keep such a replacement as a
	// weapon instead of offering an offhand its opener cannot equip.
	family := a.replacementFamily()
	if !milestone && r.first != nil {
		family = r.first.replacement
	}
	if claimXP && len(items) > 0 && items[0].Tpl < 2000000 && !elite && !milestone &&
		a.maze.ID == 0 && a.climb == nil && night.OpenHunt(a.zoneKey) {
		rollFieldGear(&items[0], min(wearer, level), roll("gear.accessory"), family == 0)
	}
	if family != 0 {
		for i, it := range items {
			if _, lv, weapon := weaponInfo(it.Tpl); weapon {
				items[i].Tpl = night.Gear(family, lv)
				break
			}
		}
	}
	if claimXP {
		items = append(items, regionLoot(a.zoneKey, job, wearer, level, elite, roll)...)
	}
	firstGem := lessons&lessonLife != 0
	if claimXP || firstGem {
		if firstGem {
			r.markPersonal(len(items))
		}
		items = append(items, gemRewards(level, elite, firstGem, roll)...)
	}
	if eligible && a.level <= 10 && k > 0 && k%6 == 0 {
		r.markPersonal(len(items))
		items = append(items, night.Grant{Tpl: 2100011, Bind: 1})
	}
	start := map[int]int{1: 2000033, 2: 2000035, 3: 2000031, 4: 2000035, 5: 2000031, 6: 2000035, 90: 2000033}[a.job]
	if lessons&(lessonFirstRune|lessonSecondRune) != 0 && start > 0 {
		if lessons&lessonSecondRune != 0 {
			start++
		}
		r.markPersonal(len(items))
		r.markPersonal(len(items) + 1)
		items = append(items, night.Grant{Tpl: start}, night.Grant{Tpl: 2000008})
	} else if claimXP {
		shard, powder := 130, 300
		if elite {
			shard, powder = 1600, 2500
		}
		if roll("rune.drop") < shard {
			items = append(items, night.Grant{Tpl: 2000031 + (roll("rune.type") * 6 / night.B)})
		}
		if roll("rune.powder") < powder {
			items = append(items, night.Grant{Tpl: 2000008})
		}
	}
	if a.zoneKey == "tower.ruins" && elite && eligible {
		tpl := nxstore.HarmonyShard
		if level == atlas.Floors[len(atlas.Floors)-1].Level {
			tpl = nxstore.GuardPattern
		}
		r.markPersonal(len(items))
		items = append(items, night.Grant{Tpl: tpl, Bind: nxstore.BindStarter})
	}
	// Keep guaranteed lessons and progression rewards on the item branch.
	guaranteed := milestone || armourMilestone || lessons != 0 ||
		(eligible && a.level <= 10 && k > 0 && k%6 == 0) || (a.zoneKey == "tower.ruins" && elite && eligible)
	// Include the ordinary weapon interval in the item interval, so the
	// original 3% weapon chance is not reduced to 0.6%. Elite gear already
	// has a separate 30% table and must leave room for other drops.
	kind := roll("gear")
	if elite {
		kind = roll("reward.kind")
	}
	if !guaranteed && kind >= 2000 {
		coins := max(1, fieldCoin(coin, a.level, level))
		if legend == 39 {
			coins *= 2
		}
		return coins, nil
	}
	// Thin only non-guaranteed equipment. Keep the original 80/20
	// money/item split and replace failed gear rolls with potions.
	if !guaranteed {
		kept := items[:0]
		sex := a.sex
		if r.first != nil {
			sex = r.first.sex
		}
		for _, it := range items {
			if it.Tpl >= 1000000 && it.Tpl < 2000000 {
				if roll("equipment.keep") >= 6000 && (level > 10 || it.Grade <= 1) {
					continue
				}
				if _, _, weapon := weaponInfo(it.Tpl); weapon && claimXP && r.source != "" && family == 0 {
					pick := roll("equipment.kind")
					rel := attire.Relic(r.source, level, roll("equipment.relic"))
					p, _ := attire.Get(rel)
					switch {
					case rel != 0 && (pick < 400 || (p.Source == r.source && pick < 3500)):
						it.Tpl = rel
					case pick >= 7500 && pick < 7900:
						it.Tpl = 1090001 + roll("equipment.noven")%3
						it.Grade, it.Bind = attire.NamedGrade(roll("equipment.legend.grade")), 0
					case level >= 100 && pick >= 3500 && pick < 4500:
						it.Tpl = attire.Legend(level, roll("equipment.legend"))
						it.Grade, it.Bind = attire.NamedGrade(roll("equipment.legend.grade")), 0
					case pick >= 4500 && pick < 7500 && sex > 0:
						if id := attire.Standard(job, sex, level, roll("equipment.slot")%5); id != 0 {
							it.Tpl = id
						}
					}
				}
			}
			kept = append(kept, it)
		}
		items = kept
	}
	if len(items) == 0 {
		// A failed equipment roll still yields a level-appropriate potion.
		_, items = night.KillGrants(false, level, weaponJob, night.B, 0, 0, 0)
	}
	if r.doubleShare {
		for i, it := range items {
			personal := false
			for _, index := range r.personal {
				if i == index {
					personal = true
					break
				}
			}
			if !personal {
				items = append(items, it)
			}
		}
	}
	return 0, items
}
