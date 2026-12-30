package gate

import (
	"math"

	"reliquia/server/internal/dataspec"
)

// The cell remains authoritative for combat, persistence and exits. Subcell
// offsets are signed 1/128 cells, X in the low byte and Y in the high byte.
type moveStep struct {
	level      byte
	x, y, cost int
	offset     uint16
}

// Unlike the login scene or per-frame batch, this key changes only when
// destinations from the previous map, floor or life are no longer valid.
func (a *actor) moveOrigin() uint32 { return max(1, a.moveRevision) }

func (a *actor) resetFieldMotion() {
	a.resetLifeMotion()
	a.lastGround = nil
}

// A forced return on the same map cancels movement but keeps the client's
// ground page. Compare it again immediately, including a change to zero rows.
func (a *actor) resetLifeMotion() {
	a.huntAdvice.streak = 0
	a.restReady = 0
	a.moveRevision = a.moveOrigin() + 1
	a.pin = starPin{}
	a.parryUntil = 0
	a.path = nil
	a.acc = 0
	a.stepTicks, a.stepOffset = 0, 0
	a.peerRefresh = true
	a.stopFieldCast()
	a.lastMobZone, a.groundCheck = "", 0
	a.barrier, a.charge, a.lastSkill = 0, 0, 0
	a.sheath = sheathShield{}
	a.focus.Reset()
}

// Discard attacks that cannot follow the character into another instance.
// Preserve the same committed action deadline as a field reconnect.
func (a *actor) stopFieldCast() {
	a.casting = false
	a.busyUntil, _ = a.committedRecovery()
	a.segs = nil
	a.embers = nil
}

// A zone spans a horizontal field slot for the full map height. Check one
// cell per slot once, instead of building a zone name for every cell on
// every attempted segment. Oversized grids retain the per-cell check.
type routeGrid struct {
	*dataspec.TerrainGrid
	key     string
	covered bool
}

func movementGrid(g *dataspec.TerrainGrid, key string) routeGrid {
	r := routeGrid{TerrainGrid: g, key: key}
	if g == nil || g.W < 1 || g.H < 1 {
		return r
	}
	for x := g.W - 1; x >= 0; x -= dataspec.FieldWidth {
		if zoneAt(key, x, g.H-1) == "" {
			return r
		}
	}
	r.covered = true
	return r
}

func (g routeGrid) inZone(x, y int) bool {
	return g.covered || zoneAt(g.key, x, y) != ""
}

func (g routeGrid) straight(x, y, tx, ty int, path []moveStep) ([]moveStep, bool) {
	return sampleLine(x, y, tx, ty, 0, path, func(_, _, a, b int) bool {
		return !g.BlockedAt(a, b) && g.inZone(a, b)
	})
}

// Check both ways around a diagonal corner, including the far edges of
// the two side cells. A cliff, a closed corner or a missing deck blocks it.
func sampleLine(x, y, tx, ty int, level byte, path []moveStep, edge func(int, int, int, int) bool) ([]moveStep, bool) {
	n := cheb(x, y, tx, ty)
	if n == 0 {
		return path, true
	}
	dx, dy := float64(tx-x)/float64(n), float64(ty-y)/float64(n)
	cost := int(math.Round(math.Hypot(dx, dy) * cellMilli))
	px, py := x, y
	start := len(path)
	for i := 1; i <= n; i++ {
		fx, fy := float64(x)+dx*float64(i), float64(y)+dy*float64(i)
		cx, cy := int(math.Round(fx)), int(math.Round(fy))
		if cx != px && cy != py {
			if !edge(px, py, cx, py) || !edge(px, py, px, cy) || !edge(cx, py, cx, cy) || !edge(px, cy, cx, cy) {
				return path[:start], false
			}
		} else if !edge(px, py, cx, cy) {
			return path[:start], false
		}
		ox, oy := int8(math.Round((fx-float64(cx))*128)), int8(math.Round((fy-float64(cy))*128))
		path = append(path, moveStep{level, cx, cy, cost, uint16(uint8(ox)) | uint16(uint8(oy))<<8})
		px, py = cx, cy
	}
	return path, true
}

func route(g *dataspec.TerrainGrid, x, y, tx, ty int, key string) ([]moveStep, bool) {
	if g.BlockedAt(tx, ty) || zoneAt(key, tx, ty) == "" {
		return nil, false
	}
	view := movementGrid(g, key)
	path, ok := view.straight(x, y, tx, ty, nil)
	if ok {
		return path, true
	}
	// A grid detour guarantees connectivity. Pull it taut by keeping only
	// the farthest reachable waypoint at each bend.
	grid, ok := view.detour(x, y, tx, ty)
	if !ok {
		return nil, false
	}
	for len(grid) > 0 {
		for j := len(grid) - 1; j >= 0; j-- {
			dest := grid[j]
			path, ok = view.straight(x, y, dest[0], dest[1], path)
			if ok {
				x, y = dest[0], dest[1]
				grid = grid[j+1:]
				break
			}
		}
		if !ok {
			return nil, false
		}
	}
	return path, true
}
