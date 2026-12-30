package gate

import (
	"reliquia/server/internal/contract"
	"reliquia/server/internal/directory"
	"reliquia/server/internal/wire"
)

const seatLifetime = 60 * contract.TickHz

// Called under presenceMu. Let the old controller finish any move, camp
// return or room entry before checking the seat and reading the saved place.
func (n *nxConn) claimPlayer(cid, rev int64, take bool) (directory.Outcome, string, error) {
	s := n.s
	var old *nxConn
	if take {
		if id := s.dir.ActiveConn(n.aid, cid); id != 0 && id != n.conn {
			s.mu.Lock()
			old = s.conns[id]
			s.mu.Unlock()
			if old != nil {
				old.mu.Lock()
				defer old.mu.Unlock()
			}
		}
	}
	// Never strand a reserved character on a client unable to resume its room.
	s.roadMu.Lock()
	compatible := true
	for _, r := range s.roads {
		if r.seated(int(cid)) {
			compatible = n.offered&contract.BitCombat != 0 && n.hasRoute() && (!r.well || n.offered&contract.BitWell != 0) && (!r.vault || n.journalEnabled() && n.offered&contract.BitChapter != 0)
			break
		}
	}
	s.roadMu.Unlock()
	if !compatible {
		return directory.Outcome{Code: contract.CodeCaps}, "", nil
	}
	// Keep the current player in control if the replacement would load
	// an older kill count and replay personal rewards.
	if old != nil && old.act != nil && old.act.cid == cid && !old.retryHuntProgress() {
		return directory.Outcome{Code: contract.CodeBusy}, "", nil
	}
	out, err := s.dir.SelectWithCaps(n.aid, cid, rev, take, n.conn, n.offered&contract.SupportedCaps)
	if err != nil || !out.OK || old == nil || old.conn != out.Replaced || old.act == nil || old.act.cid != cid {
		return out, "", err
	}
	old.detachRoadLocked()
	old.stopTickLocked()
	s.fieldHolds.store(old.act, s.cap.Tick())
	old.act = nil
	old.publishMap()
	previous := old.lastPublicMap
	old.lastPublicMap = ""
	return out, previous, nil
}

// Serialize character selection and connection teardown, including the case
// where the old socket has not observed the disconnect yet.
func (n *nxConn) selectPlayer(body []byte) bool {
	s := n.s
	s.presenceMu.Lock()
	defer s.presenceMu.Unlock()
	cid, rev, take := selectReq(body)
	out, previous, err := n.claimPlayer(cid, rev, take)
	if err != nil {
		return false
	}
	if !out.OK {
		n.send(wire.MsgReject, rejectBody(0, nil, out.Code, 0, 0))
		return true
	}
	n.send(wire.MsgPresence, presenceBody(0, out))
	cancelled := s.parties.rejoin(cid, out.Person.Name)
	n.beginPlay(out)
	// A takeover may restore a different map, or select without a combat
	// actor. Only the replacement may remove the previous public row.
	n.mu.Lock()
	visible := n.act != nil
	if visible && previous != "" {
		n.lastPublicMap = previous
	}
	n.mu.Unlock()
	if visible {
		s.fan(n)
	} else {
		s.dir.Note(cid, 0, 0, 0, 0, out.Person.Name, "", 0, 0, 0, directory.Outfit{})
		if previous != "" {
			s.fanSeat(n, directory.Seat{CID: cid, EID: directory.PeerEID(out.Scene)}, previous)
		}
	}
	s.pushParty(cid, cancelled...)
	return true
}

func (n *nxConn) leavePlayer(body []byte) bool {
	s := n.s
	s.presenceMu.Lock()
	defer s.presenceMu.Unlock()
	cid := qAt(body, 3)
	out, err := s.dir.Leave(n.aid, cid, n.conn)
	if err != nil {
		return false
	}
	if !out.OK {
		n.send(wire.MsgReject, rejectBody(0, nil, out.Code, 0, 0))
		return true
	}
	notes := s.parties.leave(cid)
	s.pushNotes(notes)
	// Directory.Leave has already removed this character. Send its own
	// departure before clearing the actor and acknowledging the roster.
	if len(notes) > 0 {
		n.mu.Lock()
		if n.act != nil && n.act.cid == cid {
			n.writeParty(notes, false)
		}
		n.mu.Unlock()
	}
	n.endPlay(false)
	n.send(wire.MsgPresence, presenceBody(0, out))
	return true
}

func (n *nxConn) disconnected() {
	s := n.s
	s.presenceMu.Lock()
	defer s.presenceMu.Unlock()
	s.untrack(n)
	s.dir.DropConn(n.conn)
	n.endPlay(true)
}

func (r *roadRoom) seated(cid int) bool {
	if _, ok := r.held[cid]; ok {
		return true
	}
	for _, id := range r.members {
		if id == cid {
			return true
		}
	}
	return false
}

// Only a network loss holds a seat. Explicit withdrawals and assembly
// cancellations still leave immediately. Settled victories are already durable.
func (n *nxConn) detachRoadLocked() {
	if n.roadID == 0 {
		return
	}
	s := n.s
	s.roadMu.Lock()
	r := s.roads[n.roadID]
	if r != nil && n.hasRoute() && !n.roadRecorded && (!r.ended || r.victory != nil) && r.session.Suspend(int(n.act.cid)) {
		if r.held == nil {
			r.held = make(map[int]uint64)
		}
		r.held[int(n.act.cid)] = s.roadClock + seatLifetime
		delete(r.members, n)
		n.roadID, n.roadOcc, n.roadRecorded = 0, "", false
		s.roadMu.Unlock()
		return
	}
	s.roadMu.Unlock()
	n.leaveRoadLocked(false)
}

func (r *roadRoom) expire(now uint64) {
	for cid, until := range r.held {
		if now >= until {
			r.session.Leave(cid)
			delete(r.held, cid)
		}
	}
}

// The server chooses the seat using only the authenticated character.
// Resume is called under the new connection lock, before its first world tick.
func (n *nxConn) resumeRoadLocked() {
	s := n.s
	cid := int(n.act.cid)
	s.roadMu.Lock()
	for id, r := range s.roads {
		if until, ok := r.held[cid]; ok && s.roadClock < until {
			delete(r.held, cid)
			r.members[n] = cid
			n.roadID, n.roadOcc, n.roadRecorded = id, r.occ, false
			ended := r.ended
			state := r.session.Snapshot()
			s.roadMu.Unlock()
			// A frozen terminal frame won't be broadcast again.
			if ended {
				n.writeRoadLocked(id, state, nil)
			}
			return
		}
	}
	s.roadMu.Unlock()
}
