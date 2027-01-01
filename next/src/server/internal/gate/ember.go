package gate

import (
	"reliquia/server/internal/next/night"
)

// Each direct hit owns its two pulses. Do not put them into the cast's
// native segment queue: a later click can legally start before the second.
type ember struct {
	reflection  int
	life        *night.MobLife
	zone        string
	target, seq uint32
	at          int
	power       strikePower
}

func (a *actor) ignite(m *night.MobActor, eid uint32, seg pendSeg, power strikePower) {
	for i := 1; i <= night.EmberCount; i++ {
		a.embers = append(a.embers, ember{life: m.Life(), zone: m.Zone, target: eid, seq: seg.seq, at: seg.at + i*night.EmberInterval, power: power})
	}
}

// C02 §3. Once applied, burn damage follows that monster, without a new
// range check, critical roll, weapon wear, or secondary effect.
func (b ember) damage(a *actor, m *night.MobActor) int {
	if b.reflection > 0 {
		return b.reflection
	}
	raw := night.Strike(b.power.attack, night.EmberCoeff, m.Armor, b.power.level, night.B, false, false, false)
	return m.Incoming(a.x, a.y, raw)
}

func (s *NxServer) strikeEmber(a *actor, b ember) landHit {
	s.fieldMu.Lock()
	defer s.fieldMu.Unlock()
	mobs := a.foes(s)
	index := int(b.target) - 1
	if index < 0 || index >= len(mobs) || mobs[index].Zone != b.zone || !mobs[index].ActiveLife(b.life) {
		return landHit{}
	}
	m := &mobs[index]
	hit := s.resolveHit(a, m, index, b.damage(a, m))
	hit.ember = true
	return hit
}

func (n *nxConn) stepEmbersLocked(now int, hits []hitOut, side *killSide) []hitOut {
	a := n.act
	if a.hp <= 0 || a.layer != 0 || a.climb == nil && campAt(a.mapKey, a.x, a.y) {
		a.embers = nil
		return hits
	}
	keep := a.embers[:0]
	for _, b := range a.embers {
		if b.zone != a.zoneKey {
			continue
		}
		if b.at > now {
			keep = append(keep, b)
			continue
		}
		hit := n.s.strikeEmber(a, b)
		if hit.dmg > 0 {
			seg := pendSeg{skill: night.Fireball, at: b.at, seq: b.seq}
			if b.reflection > 0 {
				seg.skill = 0
			}
			hits = n.settleCast(seg, []landHit{hit}, hits, side)
		}
	}
	clear(a.embers[len(keep):])
	a.embers = keep
	return hits
}
