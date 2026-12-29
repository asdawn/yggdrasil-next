package road

func (s *State) shoot(p *Actor, held bool, events *[]Event) {
	p.Recovery = max(0, p.Recovery-1)
	if p.Recovery != 0 {
		return
	}
	if held {
		p.Charge = min(Full, p.Charge+1)
		return
	}
	if p.Charge == 0 {
		return
	}
	damage := 4 + p.Charge/2
	if p.Relic == 5 && p.Charge >= 12 {
		damage += 7
	}
	if p.Insert == 1 && p.Charge >= 18 && p.Charge < Full {
		damage += 5 + 5*p.Grade
	}
	if p.Charge == Full {
		damage = p.Kit.Power
	}
	if s.Phase == "stun" {
		damage *= 2
	}
	p.Recovery = p.Kit.Interval
	p.Charge = 0
	s.deal(p, damage, events)
}

func (s *State) impact(o *Obstacle) Event {
	o.HP--
	s.Phase, s.Left = "return", 14
	switch o.Kind {
	case "gate":
		s.Breaks++
		s.Phase, s.Left = "stun", 36
	case "cart":
		s.Cart = o.HP
	case "wall":
		o.HP++ // permanent
	}
	return Event{o.Kind, o.ID, o.HP}
}

// Step preserves the original three-lane experiment as a parity fixture.
// At.Y and Target are lane indices in this mode only.
func Step(s *State, inputs []Input) (events []Event) {
	if s.Done {
		return
	}
	p := &s.Players[0]
	var in Input
	if len(inputs) > 0 {
		in = inputs[0]
	}
	if p.Recovery == 0 {
		y := max(0, min(2, p.At.Y+max(-1, min(1, in.DY))))
		if p.At.Y != y {
			p.At.Y, p.Charge = y, 0
			if s.Phase == "aim" {
				s.Target = y
			}
		}
	}
	s.Tick++
	s.shoot(p, in.Held, &events)
	if s.Done {
		return
	}
	s.Left--
	switch s.Phase {
	case "aim":
		s.Target = p.At.Y
		if s.Left == 0 {
			s.Phase, s.Left = "lock", Lock
			events = append(events, Event{"lock", 1, s.Target})
		}
	case "lock":
		if s.Left == 0 {
			s.Phase, s.Left = "dash", Dash
		}
	case "dash":
		if s.Left == Dash-5 {
			if p.At.Y == s.Target {
				p.HP--
				p.Charge = 0
				events = append(events, Event{"hit", 1, p.HP})
				s.Done = p.HP == 0
			} else {
				p.Dodges++
			}
		}
		if s.Left == 0 {
			o := &s.Objects[s.Target]
			if o.HP > 0 {
				events = append(events, s.impact(o))
			} else {
				s.Phase, s.Left = "return", 14
			}
		}
	default:
		if s.Left == 0 {
			s.Phase, s.Left, s.Target = "aim", Aim, p.At.Y
		}
	}
	return
}
