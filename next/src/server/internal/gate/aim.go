package gate

import "reliquia/server/internal/next/night"

// All mob references use the server's one-based spawn index, never the
// position in the client's filtered list. Zero is the legacy auto aim.
type spellAim struct {
	dir, x, y int
}

func cellDistanceSquared(ax, ay, x, y int) int {
	dx, dy := x-ax, y-ay
	return dx*dx + dy*dy
}

// Keep the initial ray for a line even if its target moves during windup.
// Other shapes and the legacy facing fallback still use eight directions.
func (aim spellAim) pick(sh night.Shape, x, y int, candidates []night.Cand) []night.Cand {
	if sh.Kind == night.KindLine && (aim.x != x || aim.y != y) {
		return sh.PickAlong(0, 0, aim.x-x, aim.y-y, candidates)
	}
	return sh.Pick(0, 0, aim.dir, candidates)
}

func (s *NxServer) aim(a *actor, target uint32, reach int) (spellAim, bool) {
	s.fieldMu.Lock()
	defer s.fieldMu.Unlock()
	point, eid := s.aimLocked(a, target, reach)
	return point, target == 0 || eid != 0
}

func (s *NxServer) aimLocked(a *actor, target uint32, reach int) (spellAim, uint32) {
	mobs := a.foes(s)
	i := s.pointTarget(a, mobs, target, reach)
	if i < 0 {
		return spellAim{x: a.x, y: a.y}, 0
	}
	m := &mobs[i]
	return spellAim{night.DirTo(a.x, a.y, m.X, m.Y), m.X, m.Y}, uint32(i + 1)
}

// Public spawns keep their zone and EID for the lifetime of the server.
// Event slots can move or be reused, and tower fights own a private list.
// Always visit in global slot order to preserve ties and auto targeting.
func (s *NxServer) visitZone(a *actor, mobs []night.MobActor, visit func(int, *night.MobActor)) {
	start := 0
	if a.climb == nil && len(mobs) >= s.eventStart {
		for _, i := range s.zoneMobs[a.zoneKey] {
			m := &mobs[i]
			if m.HP > 0 && m.Zone == a.zoneKey {
				visit(i, m)
			}
		}
		start = s.eventStart
	}
	for i := start; i < len(mobs); i++ {
		m := &mobs[i]
		if m.HP > 0 && m.Zone == a.zoneKey {
			visit(i, m)
		}
	}
}

// Both windup and impact check the current list under fieldMu. Do not
// redirect an explicit click when its spawn is gone, blocked or out of reach.
func (s *NxServer) pointTarget(a *actor, mobs []night.MobActor, target uint32, reach int) int {
	if target != 0 {
		if uint64(target) > uint64(len(mobs)) || !s.canHit(a, &mobs[target-1], reach) {
			return -1
		}
		return int(target - 1)
	}
	best, bestD := -1, 1<<30
	s.visitZone(a, mobs, func(i int, m *night.MobActor) {
		if d := cellDistanceSquared(a.x, a.y, m.X, m.Y); d < bestD && s.canHit(a, m, reach) {
			best, bestD = i, d
		}
	})
	return best
}

func (s *NxServer) canHit(a *actor, m *night.MobActor, reach int) bool {
	if m.HP <= 0 || m.Zone != a.zoneKey {
		return false
	}
	var ok bool
	if reach <= 0 {
		ok = night.WeaponReach(a.job, a.mainTemplate, m.X-a.x, m.Y-a.y)
	} else {
		ok = inReach(a.job, m.X-a.x, m.Y-a.y, reach)
	}
	if !ok {
		return false
	}
	return clearRay(a.x, a.y, m.X, m.Y, func(x, y int) bool { return a.canStand(s, x, y) })
}

func clearRay(x, y, tx, ty int, open func(int, int) bool) bool {
	return night.ClearRay(x, y, tx, ty, open)
}
