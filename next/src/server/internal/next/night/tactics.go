package night

// Stable codes in the optional field projection. The old training wolf
// keeps its basic bite. Only the playable zones opt into these patterns.
const (
	Flank = 1 + iota
	Stones
	Forage
	Scales
	Dive
	Web
	Silk
	Pillar
	Meteor
	Hydra
)

const VenomImpact = 12

func tactic(name string) int {
	switch name {
	case "野狼", "头狼":
		return Flank
	case "投石人":
		return Stones
	case "田鼠":
		return Forage
	case "矿蜥":
		return Scales
	case "穴蝠":
		return Dive
	case "幼蛛":
		return Web
	case "织蛛":
		return Silk
	case "亡灵巫师":
		return Meteor
	case "穴卫":
		return Pillar
	}
	return 0
}

func (m *MobActor) pattern(b brain) brain {
	if m.WorldBoss {
		// Keep the existing impact footprint and at least 1.3 s to react.
		// Shorten recovery at half health instead of adding more HP.
		// Ease the first two bosses for characters still using small
		// supplies; keep the level-200 impact at 190%.
		b.windup, b.gap, b.pct = 32, 48, 120+7*m.Level/20
		if m.HP*2 <= m.Max {
			b.windup, b.gap = 26, 34
		}
		return b
	}
	switch m.Tactic {
	case Flank:
		b.windup = 18
	case Forage:
		b.windup = 20
	case Scales:
		b.windup = 26
	case Dive:
		b.reach, b.windup, b.gap = 5000, 24, 46
	case Web:
		b.reach, b.windup, b.gap = 4000, 24, 75
	case Silk:
		b.windup = 32
	case Hydra:
		b.windup, b.gap = 32, 62
		if m.HP*2 <= m.Max {
			b.windup, b.gap = 22, 36
		}
	case Meteor:
		b.reach, b.windup, b.gap, b.pct = 7000, 34, 90, 130
	case Pillar:
		b.reach, b.windup = 2500, 32
	}
	return b
}

// Rear pressure requires a live wolf on the opposite side, not merely
// another member of the same pack somewhere in the zone.
func (m *MobActor) Flanked(x, y int, pack []MobActor) bool {
	for i := range pack {
		ally := &pack[i]
		if ally.HP > 0 && ally.Tactic == Flank && ally.Zone == m.Zone && cheb(ally.X, ally.Y, x, y) <= 2 &&
			(ally.X-x)*(m.X-x)+(ally.Y-y)*(m.Y-y) < 0 {
			return true
		}
	}
	return false
}

// These adjustments apply to both targeted hits and area skill segments.
func (m *MobActor) Incoming(x, y, damage int) int {
	if damage <= 0 {
		return 0
	}
	switch m.Tactic {
	case Scales:
		if m.After > 0 {
			return damage * 2
		}
		if (x-m.X)*m.FaceX+(y-m.Y)*m.FaceY < 0 {
			return max(1, damage/4)
		}
	case Pillar:
		if cheb(m.X, m.Y, m.HomeX, m.HomeY) <= 3 {
			return max(1, damage/4)
		}
	case Flank:
		if m.After > 2 && m.Elite {
			return damage * 2
		}
	case Dive, Forage:
		if m.After > 0 {
			return damage * 2
		}
	}
	return damage
}

func (m *MobActor) Webbed(x, y int) bool {
	return m.HP > 0 && m.Tactic == Web && m.After > 0 && cheb(m.AimX, m.AimY, x, y) <= 1
}

// Two hits, one second apart. Everyone on the marked cross can be hit,
// even if the original target stepped away.
func (m *MobActor) Rockfall(x, y, armor int) int {
	if m.HP <= 0 || m.Tactic != Stones || (m.After != 40 && m.After != 20) || abs(m.AimX-x)+abs(m.AimY-y) > 1 {
		return 0
	}
	return Strike(m.Atk, 8000, armor, m.Level, B, false, false, false)
}

func (m *MobActor) impact(b brain, x, y, armor int, blocked func(int, int) bool) int {
	hit := milliHit(x-m.X, y-m.Y, b.reach)
	switch m.Tactic {
	case Flank:
		hit = hit && x == m.AimX && y == m.AimY
		if !hit && m.Elite {
			m.Pause, m.After = 24, 24
		} else if !hit && m.HP*2 <= m.Max {
			m.After = 30
			m.AimX, m.AimY = m.HomeX, m.HomeY
		}
	case Stones:
		m.After = 40
		return 0
	case Forage:
		if hit {
			// Stolen grain is a combat resource. Never debit the bag.
			m.After = 60
			m.AimX, m.AimY = m.HomeX, m.HomeY
		}
	case Scales:
		if !hit {
			m.Pause, m.After = 30, 30
		}
	case Dive:
		// Walk every crossed cell. No teleporting through a closed passage.
		for m.X != m.AimX || m.Y != m.AimY {
			dx, dy := stepToward(m.X, m.Y, m.AimX, m.AimY)
			nx, ny := m.X+dx, m.Y+dy
			if m.publicCamp(nx, ny) || (blocked != nil && blocked(nx, ny)) {
				break
			}
			m.X, m.Y = nx, ny
		}
		m.Pause, m.After = 24, 24
		hit = x == m.X && y == m.Y
	case Web:
		m.After = 60
		hit = m.Webbed(x, y)
	case Silk:
		hit = hit && cheb(m.X, m.Y, x, y) > 2
		if !hit {
			m.Pause = 20
		}
	case Hydra:
		// The field applies the locked 3x3 impact to all occupants once.
		m.After = VenomImpact
		return 0
	case Meteor:
		hit = x == m.AimX && y == m.AimY
		m.After = 10
	case Pillar:
		hit = cheb(m.X, m.Y, x, y) <= 2
		if m.Elite && cheb(m.X, m.Y, m.HomeX, m.HomeY) <= 3 {
			m.After, m.Pause = 25, 25
		}
	}
	if !hit {
		return 0
	}
	return Strike(m.Atk, b.pct*100, armor, m.Level, B, false, false, false)
}

// Only an active delay changes the movement target. Staying at a wolf's
// original aim and chasing the rat back to its nest have different costs.
func (m *MobActor) pursuit(x, y int) (int, int) {
	if m.Tactic == Forage && m.After > 0 {
		return m.HomeX, m.HomeY
	}
	if m.Tactic == Stones && m.After > 0 && cheb(m.X, m.Y, x, y) < 4 {
		return m.X + signOf(m.X-x), m.Y + signOf(m.Y-y)
	}
	if m.Tactic == Flank && m.After > 0 {
		return m.AimX, m.AimY
	}
	if m.Tactic == Flank && m.Slot > 0 && cheb(m.X, m.Y, x, y) > 1 {
		switch m.Slot % 3 {
		case 1:
			return x + 1, y
		case 2:
			return x - 1, y
		default:
			return x, y + 1
		}
	}
	return x, y
}

// One wolf pins a cell with a bite. Its nearest packmates circle that cell
// for the duration of the warning. The leash and ordinary movement budget
// still apply. A lone wolf never gets the bonus from an old plan.
func (m *MobActor) PlanFlank(x, y int, pack []MobActor, blocked func(int, int) bool) {
	if m.Tactic != Flank || m.Wind > 0 || m.HP <= 0 || m.After > 2 || !milliHit(x-m.X, y-m.Y, m.sight()) {
		return
	}
	for i := range pack {
		lead := &pack[i]
		if lead.Tactic != Flank || lead.HP <= 0 || lead.Zone != m.Zone || lead.Wind <= 0 ||
			lead.AimX != x || lead.AimY != y || cheb(lead.X, lead.Y, x, y) > 1 {
			continue
		}
		dx, dy := x-lead.X, y-lead.Y
		if dx == 0 && dy == 0 || dx*(m.X-x)+dy*(m.Y-y) > 0 {
			return
		}
		// Approach around the player rather than walking through their cell.
		if signOf(x-m.X) == dx && signOf(y-m.Y) == dy {
			if m.Slot%2 == 0 {
				dx, dy = -dy, dx
			} else {
				dx, dy = dy, -dx
			}
		}
		gx, gy := x+dx, y+dy
		if m.publicCamp(gx, gy) || blocked != nil && blocked(gx, gy) {
			return
		}
		m.After, m.AimX, m.AimY = 2, gx, gy
		return
	}
}

// An elite slam inside the pillar aura primes one square ring. The core
// and the outside are both safe. Killing the guard cancels the pulse.
func (m *MobActor) PillarWave(x, y, armor int) int {
	if m.HP <= 0 || !m.Elite || m.Tactic != Pillar || m.After != 1 {
		return 0
	}
	r := cheb(x, y, m.HomeX, m.HomeY)
	if r < 2 || r > 3 {
		return 0
	}
	return Strike(m.Atk, 8000, armor, m.Level, B, false, false, false)
}
