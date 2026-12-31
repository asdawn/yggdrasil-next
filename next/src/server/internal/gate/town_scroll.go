package gate

import (
	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

// Public field maps only. A scroll must never shortcut an instanced exit.
func scrollHome(key string) (gateLink, bool) {
	city := "royalia"
	switch key {
	case "shadowmoor":
		city = "arcana"
	case "greenmarch", "elfwood":
		city = "sylvan"
	case "grassland", "cave", "frostvalley", "sands", "wasteland", "tower":
	default:
		return gateLink{}, false
	}
	return gateLink{city, 48, 28}, true
}

func (n *nxConn) useTownScroll(r itemRequest) {
	a := n.act
	to, ok := scrollHome(a.mapKey)
	reject := func(code int) { n.write(wire.MsgReject, rejectBody(0, nil, code, 0, 0)) }
	// A zero destination preserves the original regional return for old clients.
	if r.dstSlot > 0 {
		if r.dstSlot >= uint32(len(rescueRoutes)) {
			reject(contract.CodeRange)
			return
		}
		to.toMap = rescueRoutes[r.dstSlot].town
	}
	if !ok || a.hp <= 0 || a.layer != 0 || n.roadID != 0 || a.climb != nil || a.maze.ID != 0 || !dataspec.Town(to.toMap) || !n.s.walkable(to.toMap, to.toX, to.toY) {
		reject(contract.CodeRange)
		return
	}
	h, ok := n.holding(r.iid)
	if !ok || h.Tpl != nxstore.TownScroll || h.Container != nxstore.BoxBag || h.Slot != int(r.srcSlot) || h.Rev != r.revision || h.Qty != int(r.qty) {
		reject(contract.CodeRevision)
		return
	}
	// Consume checks the item revision again and saves the destination and HP
	// in the same database transaction. No second movement write on success.
	rev, err := n.s.dir.Consume(n.aid, a.cid, n.conn, h.IID, h.Rev, nxstore.FieldPlace{MapKey: to.toMap, X: to.toX, Y: to.toY, Board: a.board, HP: a.hp})
	if err != nil {
		reject(shopCode(err))
		return
	}
	a.bagRev = rev
	n.retryHuntProgress()
	n.relocate(to)
	if !a.trailDirty && n.offered&contract.BitFieldUI != 0 {
		n.notifyHuntBoard()
	}
}
