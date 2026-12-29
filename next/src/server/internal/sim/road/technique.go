package road

const (
	TechniqueCooldown = 120
	CoverTicks        = 12
	CoverRadius       = 145
	ChillTicks        = 16
)

// F is a single press. A rejected cast spends neither resource nor cooldown.
// Resolve it before normal movement so a drawn bow can sidestep.
func (s *State) technique(p *Actor, in Input, events *[]Event) bool {
	emit := func(kind string, value int) { *events = append(*events, Event{kind, p.ID, value}) }
	if !s.CanAct(p) || p.TechCD > 0 || p.Guard > 0 {
		emit("tech_busy", p.TechCD)
		return false
	}
	switch p.Kit.Job {
	case 1:
		// Root the warrior. A wide intercept forgoes the riposte from Shift.
		p.Cover, p.CoverUsed = CoverTicks, false
		emit("cover", p.Cover)
	case 2:
		warning := s.Phase == "crush" || s.Phase == "lock" || s.Phase == "thread" || s.Phase == "front" || s.Phase == "echo"
		if !warning || p.Power < 2 || s.Tick < s.ChillUntil {
			emit("need_chill", 0)
			return false
		}
		if d2(p.At, s.Beast) > p.Kit.Reach*p.Kit.Reach {
			emit("range", p.Kit.Reach)
			return false
		}
		if !s.lineOpen(p, events) {
			return false
		}
		p.Power -= 2
		s.Left += ChillTicks
		// Multiple mages cannot chain delays on a single warning. Keep the
		// original direction so the party can still break the gate or seal.
		s.ChillUntil = s.Tick + s.Left
		emit("chill", ChillTicks)
	case 3:
		dx, dy := max(-1, min(1, in.DX)), max(-1, min(1, in.DY))
		if dx == 0 && dy == 0 {
			dy = 1
			if p.At.Y > 335 {
				dy = -1
			}
		}
		distance := 96
		if dx != 0 && dy != 0 {
			distance = 68
		}
		next := Point{p.At.X + distance*dx, p.At.Y + distance*dy}
		_, blocked := FirstContact(p.At, next, playerRadius, s.Objects)
		if blocked || next.X < 85 || next.X > 1195 || next.Y < 145 || next.Y > 525 {
			emit("no_path", 0)
			return false
		}
		if in.Held && p.Charge == 0 && s.Tick <= p.drawUntil {
			p.Charge = p.drawBeforeStep
		}
		if p.Charge > 0 && s.threatens(p.At) && !s.threatens(next) {
			p.Charge = Full
			emit("perfect", Full)
		} else {
			emit("vault", p.Charge)
		}
		p.At = next
	default:
		return false
	}
	p.TechCD = p.techDuration()
	return true
}

// Reward an actual escape from a locked hit area. Cover in front of the
// archer already stops a charge, and the part behind a moving bull is safe.
func (s *State) threatens(at Point) bool {
	switch s.Phase {
	case "lock", "dash":
		hit, ok := SweepDisc(s.Beast, s.End, at, bullRadius+playerRadius)
		stop, _ := FirstContact(s.Beast, s.End, bullRadius, s.Objects)
		return ok && hit < stop.Time
	case "crush":
		return d2(at, s.End) <= 80*80
	case "thread":
		_, ok := SweepDisc(s.Origin, s.End, at, 36)
		return ok
	case "front", "echo":
		return s.inFan(at, s.Phase == "echo")
	}
	return false
}

// In the well the shield protects every ally in the ring. Award at most
// one counter per cast, regardless of the number of hits or party members.
func (s *State) covered(p *Actor, events *[]Event) bool {
	for i := range s.Players {
		w := &s.Players[i]
		if w.HP <= 0 || w.Cover <= 0 || d2(w.At, p.At) > CoverRadius*CoverRadius {
			continue
		}
		if !w.CoverUsed {
			w.CoverUsed = true
			w.Credit.Counters++
		}
		*events = append(*events, Event{"protect", p.ID, w.ID})
		return true
	}
	return false
}
