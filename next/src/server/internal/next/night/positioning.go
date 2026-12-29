package night

// CancelAttack drops the current target without losing the engagement.
func (m *MobActor) CancelAttack() {
	m.Wind, m.After, m.RingX, m.RingY = 0, 0, 0, 0
}

// Returning enemies walk back at their normal speed, without healing or
// teleporting. Idle maps incur no path searches.
func (m *MobActor) Disengage(blocked func(int, int) bool) {
	m.CancelAttack()
	m.clearMovementEffects()
	m.life = nil
	if m.Chasing {
		m.Chasing = false
		m.Returning = true
		m.Detour = false
	}
	if m.Returning {
		m.stepAt(0, 0, 0, blocked)
	}
}

func (m *MobActor) allowed(x, y int, blocked func(int, int) bool) bool {
	return !m.publicCamp(x, y) && milliHit(x-m.HomeX, y-m.HomeY, m.leash()) && (blocked == nil || !blocked(x, y))
}

// Search only after a blocked step. Use four-way neighbours and never cut
// across the camp, a wall, or the leash. If the target is far, take a
// reachable cell closer to the goal, with the shortest route breaking ties.
func (m *MobActor) around(gx, gy int, blocked func(int, int) bool) (int, int, bool) {
	type point struct{ x, y int }
	type hop struct{ at, first point }
	var queue [225]hop
	start := point{m.X, m.Y}
	queue[0].at = start
	tail := 1
	var seen [15][15]bool
	seen[7][7] = true
	best := abs(gx-m.X) + abs(gy-m.Y)
	next := start
	for i := 0; i < tail; i++ {
		p := queue[i]
		for _, d := range [...]point{{1, 0}, {0, 1}, {-1, 0}, {0, -1}} {
			x, y := p.at.x+d.x, p.at.y+d.y
			u, v := x-m.X+7, y-m.Y+7
			if u < 0 || v < 0 || u >= 15 || v >= 15 || seen[u][v] {
				continue
			}
			seen[u][v] = true
			if !m.allowed(x, y, blocked) {
				continue
			}
			first := p.first
			if i == 0 {
				first = point{x, y}
			}
			queue[tail] = hop{point{x, y}, first}
			tail++
			dist := abs(gx-x) + abs(gy-y)
			if dist < best {
				best, next = dist, first
			}
			if best == 0 {
				return next.x, next.y, true
			}
		}
	}
	return next.x, next.y, next != start
}

// Reserve different adjacent cells for ordinary melee attackers.
func (m *MobActor) PlanRing(x, y int, pack []MobActor, blocked func(int, int) bool) {
	m.RingX, m.RingY = 0, 0
	if m.Tactic != 0 || m.Kind == 'R' || m.Kind == 'B' || m.Wind > 0 || !milliHit(x-m.X, y-m.Y, m.sight()) {
		return
	}
	dirs := [...][2]int{{1, 0}, {0, 1}, {-1, 0}, {0, -1}, {1, 1}, {-1, 1}, {-1, -1}, {1, -1}}
	count := 4
	if m.Kind != 'S' {
		count = 8
	}
	for i := 0; i < count; i++ {
		d := dirs[(m.Slot+i)%count]
		gx, gy := x+d[0], y+d[1]
		if !m.allowed(gx, gy, blocked) || !clearShot(gx, gy, x, y, blocked) {
			continue
		}
		free := true
		for j := range pack {
			o := &pack[j]
			if o != m && o.Zone == m.Zone && o.HP > 0 && ((o.X == gx && o.Y == gy) || (o.RingX == gx && o.RingY == gy)) {
				free = false
				break
			}
		}
		if free {
			m.RingX, m.RingY = gx, gy
			return
		}
	}
}

func (m MobActor) Slam() bool { return m.Elite && m.Kind == 'B' && m.Tactic == 0 }
func (m MobActor) SlamHits(x, y int, blocked func(int, int) bool) bool {
	d := abs(x-m.AimX) + abs(y-m.AimY)
	return (d == 0 || m.After > 0 && d == 1) && clearShot(m.X, m.Y, x, y, blocked)
}
func (m MobActor) SlamDamage(armor int) int {
	return Strike(m.Atk, m.pattern(brains()[m.Kind]).pct*100, armor, m.Level, B, false, false, false)
}
func clearShot(x, y, tx, ty int, blocked func(int, int) bool) bool {
	if blocked == nil {
		return true
	}
	return ClearRay(x, y, tx, ty, func(a, b int) bool { return !blocked(a, b) })
}

// Supercover line. A ray passing exactly through a corner may not pass
// between two touching walls.
func ClearRay(x, y, tx, ty int, open func(int, int) bool) bool {
	dx, dy := tx-x, ty-y
	sx, sy := 1, 1
	if dx < 0 {
		dx, sx = -dx, -1
	}
	if dy < 0 {
		dy, sy = -dy, -1
	}
	for ix, iy := 0, 0; ix < dx || iy < dy; {
		d := (1+2*ix)*dy - (1+2*iy)*dx
		if d == 0 && !open(x+sx, y) && !open(x, y+sy) {
			return false
		}
		if d <= 0 {
			ix++
			x += sx
		}
		if d >= 0 {
			iy++
			y += sy
		}
		if !open(x, y) {
			return false
		}
	}
	return true
}
