package gate

import (
	"math"
	"slices"
	"strconv"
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
	h := landHit{source: m.Name, eid: uint32(index + 1), level: m.Level, elite: m.Elite, mx: m.X, my: m.Y}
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
	onMap := map[int64]int64{}
	// At most one job per attacker can contribute to the multiplier.
	// Only a pool large enough to reach the saturation guard in splitXP
	// can depend on the count of unrelated bystanders.
	if float64(base)*math.Pow(1.1, 2*float64(len(h.hits))) >= float64(progress.Total(200)) {
		onMap[a.cid] = 0
		for _, seat := range s.dir.SeenOnMap(a.cid, a.mapKey) {
			onMap[seat.CID] = 0
		}
		s.parties.mu.Lock()
		for id := range onMap {
			onMap[id] = s.parties.who[id]
		}
		s.parties.mu.Unlock()
	} else {
		s.parties.hitParties(onMap, a.cid, h.hits)
		s.dir.FilterPartyOnMap(a.cid, a.mapKey, onMap)
	}
	return splitXP(base, a.cid, h.hits, onMap, peers)
}

// Collect whole parties even when a teammate did not attack. Filter by
// map separately, without holding both the party and directory locks.
func (c *cityParties) hitParties(roster map[int64]int64, killer int64, hits attackers) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id := range hits {
		if _, seen := roster[id]; seen {
			continue
		}
		pid := c.who[id]
		roster[id] = pid
		if slot := c.parties[pid]; slot != nil {
			for _, raw := range slot.p.Members {
				if cid, err := strconv.ParseInt(raw, 10, 64); err == nil && c.who[cid] == pid {
					roster[cid] = pid
				}
			}
		}
	}
	roster[killer] = c.who[killer]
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

// All three rewards are durable. Publish one complete snapshot per character
// so that a first wallet update doesn't show the previous XP or boss seals.
func (s *NxServer) refreshContributors(side killSide) {
	refresh := func(c *nxConn, a *actor) {
		proof := side.proofs[a.cid] &^ a.advances
		a.advances |= proof
		changed := proof != 0
		if g := side.coinFor(a.cid); g != nil && c.roadID == 0 && g.rev > a.walletRev {
			a.coins, a.walletRev = g.coins, g.rev
			changed = true
		}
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
	// Preserve wallet delivery order. The other two sets may also include
	// contributors outside the killer's party or a disconnected player.
	for _, g := range side.coins {
		s.withPlayer(g.cid, refresh)
	}
	for cid := range side.xp {
		if side.coinFor(cid) == nil {
			s.withPlayer(cid, refresh)
		}
	}
	for cid := range side.proofs {
		if _, seen := side.xp[cid]; !seen && side.coinFor(cid) == nil {
			s.withPlayer(cid, refresh)
		}
	}
}
