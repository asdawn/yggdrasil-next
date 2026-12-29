package gate

import (
	"errors"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/sim/road"
	"reliquia/server/internal/wire"
)

func (s *NxServer) extendPath(until int64) {
	for old := s.sharedUntil.Load(); old < until; old = s.sharedUntil.Load() {
		if s.sharedUntil.CompareAndSwap(old, until) {
			return
		}
	}
}

func (n *nxConn) journalEnabled() bool {
	return n.hasRoute() && n.offered&contract.BitJournal != 0
}

func (n *nxConn) sendJournal(c road.Credit, won bool) {
	if !n.journalEnabled() {
		return
	}
	a := n.act
	p := a.road
	var b wire.Builder
	b.U32(1, a.scene)
	b.U8(2, p.Owned)
	b.U8(3, p.Relic)
	b.U8(4, p.Sites)
	b.U32(5, p.Pending)
	b.Q(6, a.bagRev)
	b.U32(8, uint32(max(0, min(600, p.SharedUntil-time.Now().Unix()))))
	if won {
		b.U32(9, uint32(c.Damage))
		b.U32(10, uint32(c.Counters))
		b.U32(11, uint32(c.Objectives))
	}
	for i, r := range road.Catalog(a.roadKit()) {
		if err := b.Str(byte(12+i), r.Name+"|"+r.Trade); err != nil {
			return
		}
	}
	body, err := b.Bytes()
	if err == nil {
		n.write(wire.MsgJournal, body)
		n.sendChapter(0, 0)
	}
}

// At most one notification per newly opened path. The authoritative use
// check is server-side and never confers a permanent shortcut flag.
func (n *nxConn) syncPath() {
	if !n.journalEnabled() {
		return
	}
	if until := n.s.sharedUntil.Load(); until > n.act.road.SharedUntil {
		n.act.road.SharedUntil = until
		n.sendJournal(road.Credit{}, false)
	}
}

var stops = [...]gateLink{
	{"grassland", 8, 32}, {"grassland", 200, 32}, {"grassland", 392, 32}, {"cave", 8, 32},
}

var sites = [...]gateLink{
	{"grassland", 24, 40}, {"grassland", 216, 22}, {"grassland", 408, 40}, {"cave", 24, 22},
}

func (n *nxConn) handleGear(body []byte) {
	travelled := false
	n.mu.Lock()
	defer func() {
		n.mu.Unlock()
		if travelled {
			n.s.fan(n)
		}
	}()
	a := n.act
	reject := func(code int) { n.write(wire.MsgReject, rejectBody(0, nil, code, 0, 0)) }
	if a == nil || n.roadID != 0 || !n.journalEnabled() || a.hp <= 0 {
		reject(contract.CodePhase)
		return
	}
	fs, err := wire.Parse(body)
	m := wire.FieldMap(fs)
	scene, ok1 := wire.U32(m[1])
	action, ok2 := u8(m[2])
	_, ok3 := wire.U32(m[3])
	_, ok4 := wire.U32(m[4])
	if err != nil || len(fs) != 4 || !ok1 || !ok2 || !ok3 || !ok4 || action > 14 && (action < road.AcceptLetter || action > road.Unfit || n.offered&contract.BitChapter == 0) {
		reject(contract.CodeFormat)
		return
	}
	if scene != a.scene {
		reject(contract.CodeScene)
		return
	}
	if action >= road.AcceptLetter {
		n.chapterAction(action, qAt(body, 3))
		return
	}
	isTravel := action > 10
	// A safe entrance in a private map is not a public carriage stop.
	// Only the instance exit can release its floor and return position.
	if isTravel && (a.climb != nil || a.maze.ID != 0) {
		reject(contract.CodePhase)
		if n.offered&contract.BitFieldUI != 0 {
			n.write(wire.MsgText, textBody(a.scene, 0, "驿站", "请先离开副本，回营后再搭车。"))
		}
		return
	}
	if action == 10 {
		found := false
		for i, site := range sites {
			if site.toMap == a.mapKey && cheb(a.x, a.y, site.toX, site.toY) <= 2 {
				action += byte(i)
				found = true
				break
			}
		}
		if !found {
			reject(contract.CodeRange)
			return
		}
	} else if !campAt(a.mapKey, a.x, a.y) {
		reject(contract.CodeRange)
		return
	}
	if isTravel {
		if a.road.Sites&(1<<(action-11)) == 0 {
			reject(contract.CodeUnmet)
			return
		}
		n.travel(stops[action-11])
		travelled = true
		return
	}
	p, err := n.s.dir.ExpeditionAction(n.aid, a.cid, n.conn, action, qAt(body, 3))
	if err != nil {
		switch {
		case errors.Is(err, nxstore.ErrSpace):
			reject(contract.CodeFull)
		case errors.Is(err, nxstore.ErrRoadConflict):
			reject(contract.CodeClaimed)
		default:
			reject(contract.CodeUnmet)
		}
		n.sendJournal(road.Credit{}, false)
		return
	}
	a.road = p
	a.bagRev = p.BagRev
	if action == 9 {
		n.writeSnapshot()
	}
	n.sendJournal(road.Credit{}, false)
}
