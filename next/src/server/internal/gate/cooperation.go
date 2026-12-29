package gate

import (
	"math"
	"slices"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
)

type contribution struct {
	tick uint64
	job  int
}

type attackers map[int64]contribution

// One entry per character and public spawn. A new hit refreshes only that
// character's timestamp. Detach the ledger on death before releasing fieldMu.
func (s *NxServer) recordHit(index int, a *actor, now uint64, killed bool) attackers {
	if a.climb != nil || a.cid == 0 {
		return nil
	}
	hits := s.hitRoster[index]
	if hits == nil {
		if killed { // one-shot solo kill
			return nil
		}
		if s.hitRoster == nil {
			s.hitRoster = make(map[int]attackers)
		}
		hits = make(attackers)
		s.hitRoster[index] = hits
	}
	for id, h := range hits {
		if now-h.tick > 2*contract.TickHz {
			delete(hits, id)
		}
	}
	hits[a.cid] = contribution{now, a.job}
	if !killed {
		return nil
	}
	delete(s.hitRoster, index)
	return hits
}

// Both normal and skill hits pass this point, including each target of a
// multi-hit skill. Only damage accepted by the world is a contribution.
func (s *NxServer) resolveHit(a *actor, m *night.MobActor, index, damage int) landHit {
	h := landHit{eid: uint32(index + 1), level: m.Level, elite: m.Elite, mx: m.X, my: m.Y}
	// A skill can land after the deadline but before the next monster tick.
	if a.climb == nil {
		if c, _ := s.rescue.convoy(index); c != nil && c.Phase == nxstore.RescuePortal && time.Now().Unix() >= c.TeleportAt {
			return h
		}
	}
	before := m.HP
	var life *night.MobLife
	if before > 0 && damage > 0 && a.cid != 0 && a.climb == nil && a.maze.ID == 0 && a.zoneKey == m.Zone && night.OpenHunt(m.Zone) {
		life = m.Life()
	}
	h.dmg = s.hurtMob(a, m, h.eid, damage)
	h.killed = before > 0 && m.HP == 0
	if h.dmg > 0 {
		h.first = s.claimHit(index, life, a, h.killed)
		s.rescueHit(a, index, h.dmg)
		now := s.cap.Tick()
		s.noteThreat(index, a, now, before-m.HP, h.killed)
		h.hits = s.recordHit(index, a, now, h.killed)
	}
	return h
}

type xpShares map[int64]int

// Same-map party members receive a share, but only actual attackers raise
// the multiplier. Positive keys are parties, negative keys are solo CIDs.
func (s *NxServer) killXP(a *actor, h landHit, peers *xpShares) int {
	// Solo tower XP belongs to the exit transaction, including on floors
	// with optional reinforcements. Hits still train and kills still heal.
	if a.climb != nil {
		return 0
	}
	base := progress.FieldXP(a.level, h.level, h.elite)
	if len(h.hits) < 2 || base == 0 {
		return base
	}
	onMap := map[int64]int64{a.cid: 0}
	for _, seat := range s.dir.SeenOnMap(a.cid, a.mapKey) {
		onMap[seat.CID] = 0
	}
	s.parties.mu.Lock()
	for id := range onMap {
		onMap[id] = s.parties.who[id]
	}
	s.parties.mu.Unlock()
	return splitXP(base, a.cid, h.hits, onMap, peers)
}

// Round down once for the whole pool. Award the killer at least 80% of
// their normal kill, then divide the remainder by team and within team.
// Stable key order distributes indivisible points without losing XP.
func splitXP(base int, killer int64, hits attackers, parties map[int64]int64, peers *xpShares) int {
	groups := map[int64][]int64{}
	jobs := map[int]bool{}
	count := 0
	for id, hit := range hits {
		pid, present := parties[id]
		if !present {
			continue
		}
		jobs[hit.job] = true
		count++
		if pid != 0 {
			groups[pid] = nil
		} else if id != killer {
			groups[-id] = []int64{id}
		}
	}
	if count < 2 || base <= 0 {
		return base
	}
	for id, pid := range parties {
		if _, ok := groups[pid]; ok && id != killer {
			groups[pid] = append(groups[pid], id)
		}
	}
	keys := make([]int64, 0, len(groups))
	for key, ids := range groups {
		if len(ids) > 0 {
			keys = append(keys, key)
		}
	}
	if len(keys) == 0 {
		return base
	}
	slices.Sort(keys)
	power := count
	if len(jobs) > 1 {
		power += len(jobs)
	}
	// Saturate before conversion to int for very large public gatherings.
	// Beyond this point even the smallest individual share reaches level 200.
	limit := float64(progress.Total(200)) * float64(len(keys)+1) * float64(len(parties))
	pool := int(min(limit, float64(base)*math.Pow(1.1, float64(power))))
	last := max((base*4+4)/5, pool/(len(keys)+1))
	remaining := pool - last
	if *peers == nil {
		*peers = xpShares{}
	}
	for i, key := range keys {
		ids := groups[key]
		slices.Sort(ids)
		share := remaining / len(keys)
		if i < remaining%len(keys) {
			share++
		}
		for j, id := range ids {
			xp := share / len(ids)
			if j < share%len(ids) {
				xp++
			}
			(*peers)[id] += xp
		}
	}
	return last
}

// Both XP and proofs are durable before this best-effort notification.
func (s *NxServer) refreshContributors(side killSide) {
	refresh := func(c *nxConn, a *actor) {
		proof := side.proofs[a.cid] &^ a.advances
		a.advances |= proof
		changed := proof != 0
		if c.roadID == 0 && side.xp[a.cid] > 0 {
			if t, err := s.dir.Training(a.cid); err == nil {
				if a.applyTraining(t) {
					c.savePlace()
					c.noteLocked()
				}
				changed = true
			}
		}
		if changed && c.roadID == 0 {
			c.writeSnapshot()
		}
	}
	for cid := range side.xp {
		s.withPlayer(cid, refresh)
	}
	for cid := range side.proofs {
		if _, seen := side.xp[cid]; !seen {
			s.withPlayer(cid, refresh)
		}
	}
}
