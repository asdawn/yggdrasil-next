package gate

import (
	"slices"

	"reliquia/server/internal/contract"
)

// Each living spawn remembers damage for 60 ticks, independently of the
// shorter credit window for XP and boss proofs. Protected by fieldMu.
type threatHit struct {
	tick   uint64
	amount int
}

type threatSource struct {
	scene, returns uint32
	tauntUntil     uint64
	total          int
	present        bool
	hits           []threatHit
}

type threatWindow map[int64]*threatSource

func (w threatWindow) tauntedBy(cid int64) bool {
	return w[cid] != nil && w[cid].tauntUntil != 0
}

// The last successful war cry replaces any earlier one, without inflating
// damage or credit. Called under fieldMu immediately after a nonlethal hit.
func (w threatWindow) warCry(cid int64) {
	source := w[cid]
	if source == nil || len(source.hits) == 0 {
		return
	}
	for _, other := range w {
		other.tauntUntil = 0
	}
	source.tauntUntil = source.hits[len(source.hits)-1].tick + 2*contract.TickHz
}

func (w threatWindow) damage(cid int64) int {
	if source := w[cid]; source != nil {
		return source.total
	}
	return 0
}

func (s *NxServer) noteThreat(index int, a *actor, now uint64, amount int, killed bool) {
	if a.climb != nil || a.cid == 0 {
		return
	}
	if killed {
		delete(s.threat, index)
		return
	}
	if amount <= 0 {
		return
	}
	if s.threat == nil {
		s.threat = make(map[int]threatWindow)
	}
	w := s.threat[index]
	if w == nil {
		w = make(threatWindow)
		s.threat[index] = w
	}
	source := w[a.cid]
	if source == nil || source.scene != a.scene || source.returns != a.returns {
		source = &threatSource{scene: a.scene, returns: a.returns}
		w[a.cid] = source
	}
	source.total += amount
	if n := len(source.hits); n > 0 && source.hits[n-1].tick == now {
		source.hits[n-1].amount += amount
	} else {
		source.hits = append(source.hits, threatHit{now, amount})
	}
}

func (s *NxServer) recentThreat(index int, now uint64, zone string, snaps []mobSnap) threatWindow {
	w := s.threat[index]
	if len(w) == 0 {
		return nil
	}
	for _, sn := range snaps {
		if sn.zone == zone && !sn.safe {
			if source := w[sn.cid]; source != nil && sn.scene == source.scene && sn.returns == source.returns {
				source.present = true
				if source.tauntUntil != 0 && (now >= source.tauntUntil || !s.mobs[index].CanFocus(sn.x, sn.y, nil)) {
					source.tauntUntil = 0
				}
			}
		}
	}
	for cid, source := range w {
		if !source.present {
			delete(w, cid)
			continue
		}
		source.present = false
		n := 0
		for _, h := range source.hits {
			if now < h.tick+3*contract.TickHz {
				break
			}
			source.total -= h.amount
			n++
		}
		if n == len(source.hits) {
			delete(w, cid)
		} else if n > 0 {
			source.hits = slices.Delete(source.hits, 0, n)
		}
	}
	if len(w) == 0 {
		delete(s.threat, index)
	}
	return w
}
