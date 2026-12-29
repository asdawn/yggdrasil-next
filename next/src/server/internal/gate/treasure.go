package gate

import (
	"errors"
	"math/rand/v2"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

const (
	chartOK = iota
	chartPlace
	chartStale
	chartStage
	chartDone
	chartNoSite
	chartFull
	chartUnavailable
)

// Start on the trail out of the western camp. The second clue leads away
// from the road, outside both rescue bands and the permanent journal sites.
func (s *NxServer) chartSites(key string) (nxstore.ChartSites, bool) {
	g := s.terrain(key)
	if g == nil {
		return nxstore.ChartSites{}, false
	}
	accessible := func(x, y int) bool {
		for _, d := range [][2]int{{0, 0}, {1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			if !s.walkable(key, x+d[0], y+d[1]) {
				return false
			}
		}
		_, ok := route(g, 8, 32, x, y, key)
		return ok
	}
	var points nxstore.ChartSites
	for _, i := range rand.Perm(11 * 5) {
		x, y := 14+i%11, 30+i/11
		if accessible(x, y) {
			points.StoneX, points.StoneY = x, y
			break
		}
	}
	if points.StoneX == 0 {
		return points, false
	}
	for _, i := range rand.Perm(5 * 18) {
		x, y := 9+i%5, 15+i/5
		if y > 23 {
			y += 17
		}
		if accessible(x, y) {
			points.ChestX, points.ChestY = x, y
			return points, true
		}
	}
	return points, false
}

func (s *NxServer) chartAction(a *actor, t nxstore.Treasure, action byte) (byte, nxstore.ChartSites, int) {
	if a.layer != 0 || a.climb != nil {
		return 0, t.ChartSites, chartPlace
	}
	if action != t.Stage+1 {
		return 0, t.ChartSites, chartStage
	}
	if action == nxstore.TreasureTake {
		city := rescueBoard(a)
		if city == 0 {
			return 0, t.ChartSites, chartPlace
		}
		if t.Done&(1<<(city-1)) != 0 {
			return 0, t.ChartSites, chartDone
		}
		p, ok := s.chartSites(rescueRoutes[city].field)
		if !ok {
			return 0, p, chartNoSite
		}
		return city, p, chartOK
	}
	x, y := t.Point()
	if t.City == 0 || int(t.City) >= len(rescueRoutes) || rescueRoutes[t.City].field != a.mapKey || cheb(a.x, a.y, x, y) > 2 {
		return 0, t.ChartSites, chartPlace
	}
	return t.City, t.ChartSites, chartOK
}

func (n *nxConn) handleTreasure(body []byte) {
	n.mu.Lock()
	defer n.mu.Unlock()
	reject := func(code int) { n.write(wire.MsgReject, rejectBody(0, nil, code, 0, 0)) }
	fs, e := wire.Parse(body)
	fields := wire.FieldMap(fs)
	scene, aok := wire.U32(fields[1])
	action, bok := u8(fields[2])
	rev, cok := wire.U32(fields[3])
	if e != nil || len(fs) != 3 || !aok || !bok || !cok || action > nxstore.TreasureDig {
		reject(contract.CodeFormat)
		return
	}
	a := n.act
	if a == nil || n.roadID != 0 || n.offered&contract.BitChapter == 0 || (a.hp <= 0 && action != nxstore.TreasureSync) {
		reject(contract.CodePhase)
		return
	}
	if scene != a.scene {
		reject(contract.CodeScene)
		return
	}
	t, err := n.s.dir.LoadTreasure(a.cid)
	if err != nil {
		reject(contract.CodeMissing)
		return
	}
	if action == nxstore.TreasureSync {
		n.sendTreasure(t, action, chartOK)
		return
	}
	if t.Rev != rev {
		n.sendTreasure(t, action, chartStale)
		return
	}
	city, sites, status := n.s.chartAction(a, t, action)
	if status != chartOK {
		n.sendTreasure(t, action, status)
		return
	}
	next, bag, err := n.s.dir.ApplyTreasure(n.aid, a.cid, n.conn, rev, action, city, sites)
	switch {
	case errors.Is(err, nxstore.ErrSpace):
		n.sendTreasure(t, action, chartFull)
	case errors.Is(err, nxstore.ErrRevision):
		n.sendTreasure(next, action, chartStale)
	case err != nil:
		n.sendTreasure(t, action, chartUnavailable)
	default:
		if action == nxstore.TreasureDig {
			a.bagRev = bag
			n.writeSnapshot()
		}
		n.sendTreasure(next, action, chartOK)
	}
}

func (n *nxConn) sendTreasure(t nxstore.Treasure, action byte, status int) {
	x, y := t.Point() // The burial coordinates stay on the server until the stone is read.
	var b wire.Builder
	for i, v := range [...]uint32{n.act.scene, t.Rev, uint32(t.City), uint32(t.Stage), uint32(x), uint32(y), uint32(t.Done), uint32(action), uint32(status)} {
		b.U32(byte(i+1), v)
	}
	body, _ := b.Bytes()
	n.write(wire.MsgTreasureView, body)
}
