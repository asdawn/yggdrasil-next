package gate

import (
	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/next/night"
)

// Safe rest belongs to this visit, never to the held seat. Caller holds n.mu.
// A private instance can use a safe tile without being a public rest stop.
func (n *nxConn) stepRest(now int, moving bool) bool {
	a := n.act
	if moving || a.hp <= 0 || a.hp >= a.maxHP && a.mp >= a.maxMP ||
		a.casting || len(a.segs) > 0 || len(a.embers) > 0 || now < a.busyUntil ||
		a.climb != nil || a.maze.ID != 0 || n.roadID != 0 || n.offered&contract.BitCombat == 0 ||
		!(dataspec.Town(a.mapKey) || night.OpenHunt(a.zoneKey) && campAt(a.mapKey, a.x, a.y)) {
		a.restReady = 0
		return false
	}
	const hz = contract.TickHz
	if a.restReady == 0 {
		// First whole world second after five full seconds of standing still.
		a.restReady = (now+hz-1)/hz*hz + 5*hz
		return false
	}
	if now < a.restReady {
		return false
	}
	// The socket timer can miss ticks. Never repay a missed pulse or retry a
	// failed save every frame.
	a.restReady = now + hz
	if n.conn == 0 || n.s.dir.ActiveConn(n.aid, a.cid) != n.conn {
		a.restReady = 0
		return false
	}
	if a.hp < a.maxHP {
		hp := min(a.maxHP, a.hp+max(1, a.maxHP*5/100))
		if err := n.s.dir.SavePlace(a.cid, a.mapKey, a.x, a.y, a.board, hp, a.layer); err != nil {
			return false
		}
		a.hp = hp
		n.noteLocked()
	}
	if a.mp < a.maxMP {
		a.mp = min(a.maxMP, a.mp+max(1, a.maxMP*3/100))
	}
	if a.hp >= a.maxHP && a.mp >= a.maxMP {
		a.restReady = 0
	}
	return true
}
