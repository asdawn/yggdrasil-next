package gate

import (
	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

// Stable, one-based destination IDs. Only public maps have a stop.
var coachMaps = []string{"royalia", "sylvan", "arcana", "grassland", "greenmarch", "shadowmoor", "cave", "frostvalley", "elfwood", "tower", "sands", "wasteland"}

// Additional training stops use the west camp of each public sector.
// First sectors already have IDs 4..12, retained for existing clients.
var trainingStops = []gateLink{
	{"grassland", 1*dataspec.FieldWidth + 8, 32},   // grassland.ravine
	{"grassland", 2*dataspec.FieldWidth + 8, 32},   // grassland.quarry
	{"cave", 1*dataspec.FieldWidth + 8, 32},        // cave.gallery
	{"cave", 2*dataspec.FieldWidth + 8, 32},        // cave.horn
	{"frostvalley", 1*dataspec.FieldWidth + 8, 32}, // frostvalley.drift
	{"frostvalley", 2*dataspec.FieldWidth + 8, 32}, // frostvalley.grotto
	{"elfwood", 1*dataspec.FieldWidth + 8, 32},     // elfwood.grove
	{"elfwood", 2*dataspec.FieldWidth + 8, 32},     // elfwood.blight
	{"sands", 1*dataspec.FieldWidth + 8, 32},       // sands.coral
	{"sands", 2*dataspec.FieldWidth + 8, 32},       // sands.rift
	{"sands", 3*dataspec.FieldWidth + 8, 32},       // sands.temple
	{"wasteland", 1*dataspec.FieldWidth + 8, 32},   // wasteland.lava
	{"wasteland", 2*dataspec.FieldWidth + 8, 32},   // wasteland.prison
	{"wasteland", 3*dataspec.FieldWidth + 8, 32},   // wasteland.citadel
	{"wasteland", 4*dataspec.FieldWidth + 8, 32},   // wasteland.throne
}

func coachStop(id uint32) (gateLink, bool) {
	if id == 0 || int(id) > len(coachMaps)+len(trainingStops) {
		return gateLink{}, false
	}
	if int(id) > len(coachMaps) {
		return trainingStops[int(id)-len(coachMaps)-1], true
	}
	to := gateLink{coachMaps[id-1], 8, 32}
	if dataspec.Town(to.toMap) {
		to.toX, to.toY = 48, 28
	}
	return to, true
}

func coachFare(from, to string) int64 {
	distance := map[string]int64{from: 0}
	queue := []string{from}
	for len(queue) > 0 {
		k := queue[0]
		queue = queue[1:]
		if k == to {
			return distance[k] * 40
		}
		for _, edge := range crossings {
			next := edge.dest.toMap
			if _, seen := distance[next]; edge.from == k && !seen {
				distance[next] = distance[k] + 1
				queue = append(queue, next)
			}
		}
	}
	return 0
}

func (n *nxConn) rideCoach(r itemRequest) {
	a := n.act
	to, ok := coachStop(r.dstSlot)
	reject := func(code int) { n.write(wire.MsgReject, rejectBody(0, nil, code, 0, 0)) }
	if !dataspec.Town(a.mapKey) || a.hp <= 0 || a.layer != 0 || n.roadID != 0 || a.climb != nil || a.maze.ID != 0 || cheb(a.x, a.y, 48, 24) > 3 || !ok {
		reject(contract.CodeRange)
		return
	}
	price := coachFare(a.mapKey, to.toMap) + int64(to.toX/dataspec.FieldWidth)*40
	if price == 0 || price != r.q22 || !campAt(to.toMap, to.toX, to.toY) || !n.s.walkable(to.toMap, to.toX, to.toY) {
		reject(contract.CodeRange)
		return
	}
	if a.walletRev != r.q16 {
		reject(contract.CodeRevision)
		return
	}
	p := nxstore.FieldPlace{MapKey: to.toMap, X: to.toX, Y: to.toY, Board: a.board, HP: a.hp}
	if err := n.s.dir.RideCoach(n.aid, a.cid, n.conn, r.q16, price, p); err != nil {
		reject(shopCode(err))
		return
	}
	a.coins -= price
	a.walletRev++
	n.retryHuntProgress()
	n.relocate(to)
}
