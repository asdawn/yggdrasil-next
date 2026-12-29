package road

const bullRadius = 25
const playerRadius = 16

func NewField(cfg Config) State {
	s := New(cfg)
	s.Origin = Point{145, 335}
	s.Beast = s.Origin
	s.Players[0].At = Point{650, 252}
	if s.Players[0].Kit.Job == 1 {
		s.Players[0].At = Point{305, 308}
	}
	for i := range s.Objects {
		o := &s.Objects[i]
		o.At = Point{1035, 185 + 150*i}
		o.Radius = 39
	}
	s.Objects = append(s.Objects, Obstacle{4, "wall", Point{425, 155}, 26, 1}, Obstacle{5, "wall", Point{425, 515}, 26, 1})
	s.track()
	return s
}

func (s *State) track() {
	best := int(^uint(0) >> 1)
	for _, p := range s.Players {
		if p.HP <= 0 {
			continue
		}
		d := d2(s.Origin, p.At)
		if d < best || d == best && p.ID < s.Target {
			s.Target, best = p.ID, d
			s.End = LockRay(s.Origin, p.At)
		}
	}
}

// Clearing a gate requires an uninterrupted channel with the equipped tool.
func (s *State) Interact(p *Actor, events *[]Event) {
	for i := range s.Objects {
		o := &s.Objects[i]
		if o.Kind != "gate" || o.HP == 0 || d2(p.At, o.At) > 95*95 {
			continue
		}
		p.Work++
		if p.Work == p.workTicks() {
			p.Work, o.HP = 0, 0
			p.Credit.Objectives++
			s.Breaks++
			*events = append(*events, Event{"clear", o.ID, 0})
		}
		return
	}
	p.Work = 0
}
func (s *State) move(p *Actor, in Input, events *[]Event) {
	dx, dy := max(-1, min(1, in.DX)), max(-1, min(1, in.DY))
	speed := p.speed(dx != 0 && dy != 0)
	if !in.Held || p.Charge > 0 || p.Work > 0 || p.Recovery > 0 {
		p.drawBeforeStep = 0
	}
	if p.Guard > 0 {
		p.Guard--
		if p.Guard == 0 {
			*events = append(*events, Event{"guard_miss", p.ID, 0})
		}
	}
	p.Cooldown = max(0, p.Cooldown-1)
	p.TechCD = max(0, p.TechCD-1)
	p.Cover = max(0, p.Cover-1)
	if in.Tech {
		if s.technique(p, in, events) || (p.Recovery == 0 && p.Guard == 0) {
			return
		}
	}
	if p.Cover > 0 {
		return
	}
	if in.Special && s.secondary(p, events) {
		return
	}
	if p.Guard > 0 {
		return
	}
	if p.Recovery > 0 && p.Kit.Job != 3 {
		p.Recovery--
		return
	}
	if p.Recovery > 0 {
		p.Work = 0
		s.shoot(p, false, events)
		return
	}
	// Let the player release a direction shortly after vaulting without
	// losing the stored draw. Space-up still fires on the next tick.
	if p.Kit.Job == 3 && p.TechCD >= p.techDuration()-4 && p.Charge > 0 {
		dx, dy = 0, 0
	}
	if dx != 0 || dy != 0 {
		if p.Kit.Job == 3 && p.TechCD == 0 && in.Held && p.Charge > 0 {
			// Cache only for an F press that follows a direction within 150 ms.
			// An ordinary walking release still cannot fire the lost draw.
			p.drawUntil, p.drawBeforeStep = s.Tick+3, p.Charge
		}
		p.Work, p.Charge = 0, 0
		next := Point{max(85, min(1195, p.At.X+dx*speed)), max(145, min(525, p.At.Y+dy*speed))}
		if _, blocked := FirstContact(p.At, next, playerRadius, s.Objects); !blocked {
			p.At = next
		}
		return
	}
	if in.Interact {
		p.Charge = 0
		if s.Well.Stage != "" {
			s.rescue(p, events)
		} else {
			s.Interact(p, events)
		}
		return
	}
	p.Work = 0
	s.ResolveAct(p, in, events)
}

func (s *State) TraceCharge(events *[]Event) {
	a, b := s.Beast, lerp(s.Origin, s.End, Dash-s.Left, Dash)
	stop, blocked := FirstContact(a, b, bullRadius, s.Objects)
	// A guard protects players behind the contact point, never those in front.
	guard := -1
	for i, p := range s.Players {
		if p.HP <= 0 || (p.Guard <= 0 && p.Cover <= 0) {
			continue
		}
		radius := bullRadius + playerRadius + 12
		if p.Cover > 0 {
			radius = CoverRadius + bullRadius
		}
		if t, hit := SweepDisc(a, b, p.At, radius); hit && t < stop.Time {
			stop.Time = t
			guard = i
		}
	}
	alive := false
	for i := range s.Players {
		p := &s.Players[i]
		if p.HP <= 0 {
			continue
		}
		touch, hit := SweepDisc(a, b, p.At, bullRadius+playerRadius)
		if !p.Hit && hit && touch < stop.Time {
			p.Hit = true
			p.takeHit(events)
			p.Charge, p.Work, p.drawBeforeStep = 0, 0, 0
			*events = append(*events, Event{"hit", p.ID, p.HP})
		}
		alive = alive || p.HP > 0
	}
	s.Beast = b
	if !alive {
		s.Done = true
		return
	}
	if guard >= 0 {
		p := &s.Players[guard]
		s.Beast = lerp(a, b, stop.Time, unit)
		if p.Cover > 0 {
			s.Phase, s.Left = "stun", 12
			p.Cover = 0
			p.Credit.Counters++
			*events = append(*events, Event{"protect", p.ID, p.ID})
			return
		}
		s.Phase, s.Left = "stun", 24
		p.Guard = 0
		p.Power = p.parryPower()
		p.Credit.Counters++
		*events = append(*events, Event{"parry", p.ID, 0})
		return
	}
	if !blocked && s.Left > 0 {
		return
	}
	for i := range s.Players {
		p := &s.Players[i]
		if !p.Hit && p.ID == s.Target && p.HP > 0 {
			p.Dodges++
		}
	}
	s.Phase, s.Left = "return", 14
	if blocked {
		s.Beast = lerp(a, b, stop.Time, unit)
		for i := range s.Objects {
			if s.Objects[i].ID == stop.ID {
				*events = append(*events, s.impact(&s.Objects[i]))
				break
			}
		}
	}
}

func StepField(s *State, inputs []Input) (events []Event) {
	if s.Done {
		return
	}
	s.Tick++
	for i := range s.Players {
		p := &s.Players[i]
		if p.HP <= 0 {
			continue
		}
		var in Input
		for _, v := range inputs {
			if v.ID == p.ID {
				in = v
				break
			}
		}
		s.move(p, in, &events)
		if s.Done {
			return
		}
	}
	s.Left--
	switch s.Phase {
	case "aim":
		s.track()
		if s.Left == 0 {
			s.Phase, s.Left = "lock", Lock
			events = append(events, Event{"lock", s.Target, 0})
		}
	case "lock":
		if s.Left == 0 {
			s.Phase, s.Left = "dash", Dash
		}
	case "dash":
		s.TraceCharge(&events)
	case "stun", "return":
		if s.Left == 0 {
			s.Phase, s.Left = "aim", Aim
			s.Beast = s.Origin
			for i := range s.Players {
				s.Players[i].Hit = false
			}
			s.track()
		}
	}
	return
}
