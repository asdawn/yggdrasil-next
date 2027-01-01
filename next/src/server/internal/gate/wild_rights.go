package gate

import (
	"slices"

	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
)

// A public drop follows the character who first dealt real damage in this
// engagement, even if that hit is no longer recent enough for shared XP.
// Only copy loot inputs, never keep a reference to a live character.
type huntClaim struct {
	life                  *night.MobLife
	owner                 int64
	party                 []int64
	job, level, luck, sex int
	replacement, legend   int
}

func fieldLuck(a *actor) int {
	luck, _ := progress.Luck(a.baseJob(), a.sex, a.level)
	return a.luckScale(luck + a.equipmentLuck())
}

func (s *NxServer) claimAt(a *actor, life *night.MobLife) *huntClaim {
	return &huntClaim{life: life, owner: a.cid, legend: a.legend, party: s.parties.mates(a.cid), job: a.job, level: a.level, sex: a.sex,
		luck: fieldLuck(a), replacement: a.replacementFamily()}
}

// Called with fieldMu held in actual damage order. The monster invalidates
// its life on death or disengagement, but keeps it during phase changes.
func (s *NxServer) claimHit(index int, life *night.MobLife, a *actor, killed bool) *huntClaim {
	if life == nil {
		return nil
	}
	c := s.firstHit[index]
	if c == nil || c.life != life {
		if c != nil {
			delete(s.hitRoster, index)
		}
		c = s.claimAt(a, life)
		if !killed {
			if s.firstHit == nil {
				s.firstHit = make(map[int]*huntClaim)
			}
			s.firstHit[index] = c
		}
	}
	if killed {
		delete(s.firstHit, index)
	}
	return c
}

// Per-character milestones use the killer's own battle count. They may be
// mixed with ordinary loot of the same template, so mark positions, not IDs.
type fieldRoll struct {
	source      string
	first       *huntClaim
	personal    []int
	doubleShare bool
}

func (r *fieldRoll) markPersonal(index int) {
	if r.first != nil || r.doubleShare {
		r.personal = append(r.personal, index)
	}
}

func (it *groundItem) protect(claim *huntClaim) {
	if claim != nil {
		it.Owner = claim.owner
		it.claim = claim
		it.Party = 0
	}
}

// A single decision supplies both the drop packet and the pickup check.
// Private rooms keep their existing party-number rule. Coins never go public.
func (it *groundItem) priority(cid, pid, now int64) (byte, int64) {
	if it.Coin > 0 {
		if it.Owner == cid {
			return 1, it.Until
		}
		return 4, it.Until
	}
	age := now - it.Land
	if age >= partyFreeTicks {
		return 3, it.Until
	}
	end := min(it.Until, it.Land+partyFreeTicks)
	if age < ownerOnlyTicks {
		end = min(end, it.Land+ownerOnlyTicks)
	}
	if it.Owner == cid {
		return 1, end
	}
	if age >= ownerOnlyTicks {
		member := pid != 0 && pid == it.Party
		if it.claim != nil {
			member = slices.Contains(it.claim.party, cid)
		}
		if member {
			return 2, end
		}
	}
	return 4, end
}
