package gate

import "reliquia/server/internal/next/night"

// A leap targets ground near the selected enemy. Keep that point from
// windup to release, including when a living target dodges the impact.
const (
	leapSkill     = night.LeapStrike
	windSkill     = 304
	shadowSkill   = 503
	heroStepSkill = 9002

	leapAvailable   byte = 1 << 0
	windAvailable   byte = 1 << 1
	shadowAvailable byte = 1 << 4
)

func (a *actor) stepSkills() byte {
	var bits byte
	if a.job == 1 {
		bits |= leapAvailable
	}
	if a.job == 3 {
		bits |= windAvailable
	}
	if a.job == 5 && a.knows(shadowSkill) {
		bits |= shadowAvailable
	}
	return bits
}

func (a *actor) movingCast() bool {
	return a.castSkill == leapSkill || a.castStep
}

// Line steps strike from the start cell before the caster lands.
// An enemy click with the same skill remains a stationary attack.
func lineStep(skill int) bool {
	return skill == shadowSkill || skill == heroStepSkill
}

func groundStep(skill uint32, kind byte) bool {
	return kind == 4 && (skill == windSkill || skill == heroReturnSkill || lineStep(int(skill)))
}

// Check the same living enemies as an attack, including reused event
// slots and private tower waves. The caller holds fieldMu throughout.
func (s *NxServer) landingOpen(a *actor, x, y int) bool {
	open := true
	s.visitZone(a, a.foes(s), func(_ int, m *night.MobActor) {
		if !open {
			return
		}
		if m.X == x && m.Y == y {
			open = false
			return
		}
		if mark, ok := areaMarker(m); ok && mark.covers(x, y) {
			open = false
		}
	})
	return open
}

// Do not use a detour or trigger a transfer. The same strict diagonal
// sweep used by walking applies throughout, including the two flanks.
func (a *actor) leapRoute(s *NxServer, x, y int) bool {
	if a.hp <= 0 || a.layer != 0 || x == a.x && y == a.y {
		return false
	}
	open := func(x, y int) bool {
		if !a.canStand(s, x, y) {
			return false
		}
		if a.climb != nil {
			// The entrance platform avoids floor pulses only. Monsters
			// still fight there once the private floor has started.
			return a.climb.ready
		}
		if zoneAt(a.mapKey, x, y) != a.zoneKey || campAt(a.mapKey, x, y) || a.mapKey == "sands" && x == noaX && y == noaY {
			return false
		}
		_, gate := walkExit(a.mapKey, x, y)
		return !gate
	}
	if !open(a.x, a.y) {
		return false
	}
	var sweep [8]moveStep
	_, ok := sampleLine(a.x, a.y, x, y, 0, sweep[:0], func(_, _, cx, cy int) bool { return open(cx, cy) })
	return ok
}

// Prefer the near flank over the first cell a pursuing monster is
// expected to enter. Once sent in CAST, no fallback is allowed.
func leapLanding(ax, ay int, target *night.MobActor, row night.Skill, legal func(x, y int) bool) (spellAim, bool) {
	tx, ty := target.X, target.Y
	if !night.InReach(tx-ax, ty-ay, row.Reach) {
		return spellAim{}, false
	}
	nx, ny := tx, ty
	if max(tx-ax, ax-tx) >= max(ty-ay, ay-ty) {
		nx += min(1, max(-1, ax-tx))
	} else {
		ny += min(1, max(-1, ay-ty))
	}
	var dest spellAim
	best := 1 << 30
	for y := ty - 1; y <= ty+1; y++ {
		for x := tx - 1; x <= tx+1; x++ {
			if x == tx && y == ty || x == ax && y == ay || !night.InReach(x-ax, y-ay, row.Reach) || !night.InReach(x-tx, y-ty, row.R1) {
				continue
			}
			score := cellDistanceSquared(ax, ay, x, y)
			if x == nx && y == ny || !night.InReach(x-nx, y-ny, row.R1) {
				score += 100 // any unaffected cell wins within four cells
			}
			if score < best && legal(x, y) {
				best = score
				dest = spellAim{night.DirTo(ax, ay, x, y), x, y}
			}
		}
	}
	return dest, best < 1<<30
}

func (s *NxServer) planLeap(a *actor, target uint32, row night.Skill) (spellAim, uint32, bool) {
	s.fieldMu.Lock()
	defer s.fieldMu.Unlock()
	_, eid := s.aimLocked(a, target, row.Reach)
	if eid == 0 {
		return spellAim{}, 0, false
	}
	mobs := a.foes(s)
	m := &mobs[eid-1]
	dest, ok := leapLanding(a.x, a.y, m, row, func(x, y int) bool {
		return a.leapRoute(s, x, y) && s.landingOpen(a, x, y) &&
			clearRay(x, y, m.X, m.Y, func(cx, cy int) bool { return a.canStand(s, cx, cy) })
	})
	return dest, eid, ok
}

func (s *NxServer) planGroundStep(a *actor, p actionPoint, reach int) (spellAim, bool) {
	x, xok := cellOf(p.xq)
	y, yok := cellOf(p.yq)
	if !xok || !yok || p.origin != 0 && p.origin != a.moveOrigin() {
		return spellAim{}, false
	}
	s.fieldMu.Lock()
	defer s.fieldMu.Unlock()
	return spellAim{night.DirTo(a.x, a.y, x, y), x, y}, s.stepOpenLocked(a, x, y, reach)
}

func (s *NxServer) stepOpenLocked(a *actor, x, y, reach int) bool {
	return night.InReach(x-a.x, y-a.y, reach) && a.leapRoute(s, x, y) && s.landingOpen(a, x, y)
}

// Caller holds both the actor and field locks until the landing.
func (s *NxServer) canLandLocked(a *actor) bool {
	if a.castSkill == leapSkill {
		mobs := a.foes(s)
		if a.castTarget == 0 || uint64(a.castTarget) > uint64(len(mobs)) {
			return false
		}
		m := &mobs[a.castTarget-1]
		if m.HP <= 0 || m.Zone != a.zoneKey {
			return false
		}
	}
	x, y := a.castAim.x, a.castAim.y
	if a.returningToPin() && (!a.activePin(int(s.cap.Tick())) || !s.pinSiteOpen(a, x, y)) {
		return false
	}
	return s.stepOpenLocked(a, x, y, a.castReach)
}

// Keep combat resources, effects and cooldowns across this movement.
func (a *actor) landStep() {
	a.moveRevision = a.moveOrigin() + 1
	a.pin = starPin{}
	if a.castStep && a.castSkill == heroStepSkill && a.canPin() {
		a.pin = starPin{x: a.x, y: a.y, until: a.castE + starPinTicks, origin: a.moveOrigin()}
	}
	a.x, a.y = a.castAim.x, a.castAim.y
	a.stepTicks, a.stepOffset = 0, 0
	a.path, a.acc = nil, 0
}
