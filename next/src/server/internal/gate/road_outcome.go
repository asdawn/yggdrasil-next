package gate

import (
	"errors"
	"sync"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/sim/road"
	"reliquia/server/internal/wire"
)

func (n *nxConn) hasRoute() bool {
	const required = contract.BitRoad | contract.BitRoadResult
	return n.offered&required == required
}

func (n *nxConn) loadRoadLocked() error {
	if !n.hasRoute() {
		return nil
	}
	p, err := n.s.dir.LoadRoadOutcome(n.act.cid)
	if err != nil {
		return err
	}
	n.act.road = p
	n.s.extendPath(p.SharedUntil)
	n.sendJournal(road.Credit{}, false)
	if p.Flags != 0 {
		n.sendRoadProgress(0)
	}
	return nil
}

func (n *nxConn) sendRoadProgress(status byte) {
	p := n.act.road
	if n.offered&contract.BitWell == 0 {
		p.Flags &= road.Campfire | road.Shortcut
	}
	var b wire.Builder
	b.U32(1, n.act.scene)
	b.U32(2, n.roadID)
	b.U8(3, p.Flags)
	b.U8(4, p.Tool)
	b.U8(5, p.ActiveTool())
	b.U8(6, status)
	body, _ := b.Bytes()
	n.write(wire.MsgRoadResult, body)
}

// One immutable roster per victory. Repeated requests to leave after
// a storage failure retry the same group, even if someone left meanwhile.
type settlement struct {
	mu       sync.Mutex
	occ      string
	state    road.State
	receipts map[int]road.Progress
}

func (v *settlement) commit(s *NxServer) map[int]road.Progress {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.receipts == nil {
		p, err := s.dir.CommitExpedition(v.occ, v.state)
		if err != nil {
			return nil
		}
		v.receipts = p
		for _, r := range p {
			s.extendPath(r.SharedUntil)
		}
	}
	return v.receipts
}

func (n *nxConn) settleRoad(state road.State) bool {
	if !n.hasRoute() || n.roadRecorded || !state.Done || state.Bull != 0 {
		return true
	}
	s := n.s
	s.roadMu.Lock()
	room := s.roads[n.roadID]
	s.roadMu.Unlock()
	if room == nil || room.victory == nil {
		return false
	}
	p, ok := room.victory.commit(s)[int(n.act.cid)]
	if !ok {
		return false
	}
	training, err := s.dir.Training(n.act.cid)
	if err != nil {
		return false
	}
	if n.act.applyTraining(training) {
		n.savePlace()
		n.noteLocked()
	}
	n.act.road = p
	n.act.bagRev = p.BagRev
	n.roadRecorded = true
	return true
}

func (n *nxConn) handleRoadTool(body []byte) {
	n.mu.Lock()
	defer n.mu.Unlock()
	a := n.act
	reject := func(code int) { n.write(wire.MsgReject, rejectBody(0, nil, code, 0, 0)) }
	if a == nil || !n.hasRoute() {
		reject(contract.CodePhase)
		return
	}
	fs, err := wire.Parse(body)
	m := wire.FieldMap(fs)
	scene, ok1 := wire.U32(m[1])
	room, ok2 := wire.U32(m[2])
	action, ok3 := u8(m[3])
	if err != nil || len(fs) != 3 || !ok1 || !ok2 || !ok3 || action > 3 {
		reject(contract.CodeFormat)
		return
	}
	if scene != a.scene || room != n.roadID {
		reject(contract.CodeScene)
		return
	}
	if room != 0 && !n.roadRecorded || room == 0 && !campAt(a.mapKey, a.x, a.y) {
		reject(contract.CodePhase)
		return
	}
	p, err := n.s.dir.RoadTool(n.aid, a.cid, n.conn, action)
	if errors.Is(err, nxstore.ErrRoadConflict) {
		reject(contract.CodeClaimed)
		return
	}
	if errors.Is(err, nxstore.ErrMissing) {
		reject(contract.CodeUnmet)
		return
	}
	if err != nil {
		n.sendRoadProgress(2)
		return
	}
	a.road = p
	n.sendRoadProgress(0)
}

func (n *nxConn) useRoadRoute(verb byte) {
	a := n.act
	reject := func(code int) { n.write(wire.MsgReject, rejectBody(a.seq, nil, code, 0, 0)) }
	if !n.hasRoute() || a.mapKey != "grassland" || !campAt(a.mapKey, a.x, a.y) {
		reject(contract.CodeRange)
		return
	}
	if verb == 4 && (a.road.Flags&road.Shortcut != 0 || n.s.sharedUntil.Load() > time.Now().Unix()) {
		n.travel(gateLink{"royalia", 48, 52})
		return
	}
	if verb == 5 && a.road.Flags&road.Campfire != 0 {
		a.hp, a.mp = a.maxHP, a.maxMP
		n.savePlace()
		n.noteLocked()
		n.writeSnapshot()
		return
	}
	reject(contract.CodeUnmet)
}

func (n *nxConn) claimWellBook() (bool, int) {
	a := n.act
	if a.road.Flags&road.WellCleared == 0 || !a.hunt.Book3 || a.hunt.Book4 {
		return false, 0
	}
	tpl, ok := n.s.pack.BookTemplate(a.job, 4)
	if !ok {
		return false, contract.CodeUnmet
	}
	rev, stored, err := n.s.dir.ClaimWellBook(n.aid, a.cid, n.conn, tpl)
	if err != nil {
		if errors.Is(err, nxstore.ErrSpace) {
			return false, contract.CodeFull
		}
		return false, contract.CodeUnmet
	}
	a.bagRev = rev
	a.hunt.Fourth()
	return stored, 0
}
