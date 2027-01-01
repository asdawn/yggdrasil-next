package gate

import (
	"reliquia/server/internal/contract"
	"reliquia/server/internal/directory"
	"reliquia/server/internal/next/progress"
)

const divineAvailable byte = 1 << 5

type partyBlessing struct {
	source, party      int64
	recipients         []int64
	zone               string
	x, y, heal, shield int
	mastery            jobMastery
	assist             bool
	scene, origin, seq uint32
}

// Match field damage timing. A miss, later segment, road or private room
// must never turn into a party-wide heal.
func (a *actor) blessingFor(skill int, power strikePower) *partyBlessing {
	if (a.job != 4 && !(skill == 207 && a.legend == 35)) || a.climb != nil || a.hp <= 0 {
		return nil
	}
	b := &partyBlessing{source: a.cid, zone: a.zoneKey, x: a.x, y: a.y, mastery: power.mastery}
	switch skill {
	case 207:
		b.heal = 12
	case 402:
		b.heal, b.shield = 2, 5
	case 403:
		b.heal = 2
	case 404:
		b.shield = 10
	case 405:
		b.heal = 6
	case 406:
		b.heal, b.shield = 2+2*power.spent, 5
	default:
		return nil
	}
	if a.legend == 38 && waterSpell(skill) {
		b.heal *= 2
	}
	// Reserve at most one assist. Settlement cancels it when the caster
	// already gained a point from self-healing after kill recovery.
	if (skill == 403 || skill == 405) && a.charge < 5 {
		b.assist = true
		b.scene, b.origin, b.seq = a.scene, a.moveOrigin(), a.castSeq
	}
	return b
}

func (b *partyBlessing) apply(a *actor) bool {
	if a == nil || a.hp <= 0 || a.cid == b.source || a.climb != nil || a.zoneKey != b.zone || cheb(a.x, a.y, b.x, b.y) > 6 {
		return false
	}
	hp, shield := a.hp, a.barrier
	a.hp = min(a.maxHP, a.hp+b.mastery.apply(a.maxHP*b.heal/100))
	a.barrier = max(a.barrier, b.mastery.apply(a.maxHP*b.shield/100))
	return hp != a.hp || shield != a.barrier
}

// Capture party and range before releasing the caster lock. The delivery
// pass may run much later, after movement fanout or a teammate's busy tick.
// Use the last published positions so we never lock two players together.
func (s *NxServer) captureBlessing(b *partyBlessing) *partyBlessing {
	if b == nil {
		return nil
	}
	pid, ids := s.parties.partyMembers(b.source)
	if len(ids) < 2 {
		return nil
	}
	var local [5]directory.PartyVital
	rows := local[:0]
	for _, id := range ids {
		if id != b.source {
			rows = append(rows, directory.PartyVital{CID: id})
		}
	}
	s.dir.FillVitals(rows)
	b.party, b.recipients = pid, ids[:0]
	for _, p := range rows {
		if p.HP > 0 && zoneAt(p.MapKey, p.X, p.Y) == b.zone && cheb(p.X, p.Y, b.x, b.y) <= 6 {
			b.recipients = append(b.recipients, p.CID)
		}
	}
	return b
}

func (n *nxConn) blessPeers(b *partyBlessing) {
	if b == nil {
		return
	}
	s := n.s
	healed := false
	for _, cid := range b.recipients {
		s.withPlayer(cid, func(c *nxConn, a *actor) {
			before := a.hp
			if c.roadID == 0 && s.parties.stillTogether(b.party, b.source, cid) && b.apply(a) {
				healed = healed || a.hp > before
				c.savePlace()
				c.noteLocked()
				c.writeSnapshot()
			}
		})
	}
	if healed && b.assist {
		n.creditAssist(b)
	}
}

// Do not hold two player locks at once, or credit a new character, map,
// life or cast if the caster has left during party delivery.
func (n *nxConn) creditAssist(b *partyBlessing) {
	n.mu.Lock()
	defer n.mu.Unlock()
	a := n.act
	if a == nil || a.cid != b.source || a.scene != b.scene || a.moveOrigin() != b.origin || a.castSeq != b.seq ||
		a.hp <= 0 || a.job != 4 || a.zoneKey != b.zone || a.charge >= 5 || n.roadID != 0 || a.climb != nil {
		return
	}
	a.charge++
	if n.offered&contract.BitFieldUI != 0 {
		n.writeSnapshot()
	}
}

// Passive field recovery grows from levels 31 to 80. Archers and assassins
// gain one more percentage point of HP recovery between levels 140 and 180.
// Return basis points of maximum HP and MP, independent of skill mastery.
func (a *actor) recoveryBP() (int, int) {
	scale := 2 * max(0, min(50, a.level-30))
	switch a.job {
	case 1:
		return scale * 2, scale
	case 3, 5:
		late := min(40, max(0, a.level-140)) * 100 / 40
		return scale*4 + late, scale
	case 2, 4, 6, 90:
		return scale * 6, scale
	}
	return 0, 0
}

func (a *actor) fieldRecovery(mobLevel int, elite bool) {
	if a.hp <= 0 || progress.FieldXP(a.level, mobLevel, elite) == 0 {
		return
	}
	hp, mp := a.recoveryBP()
	if elite {
		hp *= 2
		mp *= 2
	}
	a.hp = max(a.hp, min(a.maxHP*65/100, a.hp+a.maxHP*hp/10000))
	a.mp = max(a.mp, min(a.maxMP*40/100, a.mp+a.maxMP*mp/10000))
	// The separate rune bonus may continue above the passive's soft caps.
	a.runicKill()
}

// Apply resource effects on the first hit. Melee group recovery additionally
// requires multiple targets and its own cooldown.
func (a *actor) rally(skill, now, targets int, power strikePower) {
	// Only the first effective hit of a cast grants resources.
	switch skill {
	case 207:
		a.hp = min(a.maxHP, a.hp+power.mastery.apply(a.maxHP*12/100))
	case heroParrySkill:
		if a.heroField() && a.knows(heroParrySkill) {
			a.parryUntil = now + parryTicks
		}
	case 104, 304, 9005:
		a.barrier = max(a.barrier, power.mastery.apply(a.maxHP/8))
	case 401, 402, 403, 404, 405, 406:
		heal := 2
		if skill == 405 {
			heal = 6
		}
		if skill == 406 {
			heal += power.spent * 2
		}
		if skill == 402 || skill == 404 {
			a.barrier = max(a.barrier, power.mastery.apply(a.maxHP/10))
		}
		if skill == 403 {
			a.mp = min(a.maxMP, a.mp+a.maxMP/30)
		}
		if a.legend == 38 && waterSpell(skill) {
			heal *= 2
		}
		before := a.hp
		a.hp = min(a.maxHP, a.hp+power.mastery.apply(a.maxHP*heal/100))
		if skill == 401 || skill == 402 || skill == 404 || (skill == 403 || skill == 405) && a.hp > before {
			a.charge = min(5, a.charge+1)
		}
	case 501, 502, 503, 504:
		if skill == 502 {
			a.barrier = max(a.barrier, power.mastery.apply(a.maxHP/8))
		}
		gain := 1
		if a.lastSkill != 0 && a.lastSkill != skill {
			gain++
		}
		a.charge = min(5, a.charge+gain)
		a.lastSkill = skill
	case 505, 506:
		a.hp = min(a.maxHP, a.hp+power.mastery.apply(a.maxHP*power.spent/100))
		if skill == 506 && power.spent >= 2 {
			a.sheath.grant(now, power.mastery.apply(power.attack*18*power.spent/100))
		}
	case 601:
		a.charge = min(3, a.charge+1)
	case 603:
		a.mp = min(a.maxMP, a.mp+a.maxMP*a.charge/60)
		a.charge = 0
	case 604:
		a.barrier = max(a.barrier, power.mastery.apply(a.maxHP*(a.charge+1)/30))
	case 605:
		a.charge = 3
	case 606:
		a.charge = 0
	}
	if targets < 2 || now < a.rallyReady {
		return
	}
	if (a.job == 5 && (skill == 502 || skill == 503)) || (a.job == 1 && (skill == 102 || skill == 103)) || (a.job == 90 && skill == 9004) {
		a.hp = min(a.maxHP, a.hp+a.maxHP*8/100)
		a.rallyReady = now + 120
	}
}
