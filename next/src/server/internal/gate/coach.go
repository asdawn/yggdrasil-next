package gate

import (
	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

// Stable, one-based destination IDs. Only public maps have a stop.
var coachMaps = []string{"royalia", "sylvan", "arcana", "grassland", "greenmarch", "shadowmoor", "cave", "frostvalley", "elfwood", "tower", "sands", "wasteland"}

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
	reject := func(code int) { n.write(wire.MsgReject, rejectBody(0, nil, code, 0, 0)) }
	if !dataspec.Town(a.mapKey) || a.hp <= 0 || a.layer != 0 || n.roadID != 0 || a.climb != nil || a.maze.ID != 0 || cheb(a.x, a.y, 48, 24) > 3 || r.dstSlot == 0 || int(r.dstSlot) > len(coachMaps) {
		reject(contract.CodeRange)
		return
	}
	to := gateLink{coachMaps[r.dstSlot-1], 8, 32}
	if dataspec.Town(to.toMap) {
		to.toX, to.toY = 48, 28
	}
	price := coachFare(a.mapKey, to.toMap)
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
