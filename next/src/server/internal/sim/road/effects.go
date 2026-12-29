package road

// A secondary action is one press, never an automatic retry. Only a
// successful action consumes its cooldown or stored resource.
func (s *State) secondary(p *Actor, events *[]Event) bool {
	if !s.CanAct(p) || p.Cooldown > 0 {
		*events = append(*events, Event{"busy", p.ID, p.Cooldown})
		return false
	}
	switch p.Kit.Job {
	case 1:
		p.Guard = p.Kit.GuardWindow
		*events = append(*events, Event{"guard", p.ID, p.Guard})
	case 2:
		if (s.Phase != "crush" && s.Phase != "lock" && s.Phase != "thread" && s.Phase != "front" && s.Phase != "echo") || p.Power < 1 {
			*events = append(*events, Event{"need_fire", p.ID, 0})
			return false
		}
		if d2(p.At, s.Beast) > p.Kit.Reach*p.Kit.Reach {
			*events = append(*events, Event{"range", p.ID, p.Kit.Reach})
			return false
		}
		if !s.lineOpen(p, events) {
			return false
		}
		p.Power = 0
		if p.Relic == 6 {
			p.Power = 1
		}
		if s.Well.Stage != "" {
			p.Guard = 16
		} else {
			s.Phase, s.Left = "return", 15
			p.Credit.Counters++
		}
		*events = append(*events, Event{"interrupt", p.ID, 0})
	case 3:
		need, dmg := 12, 12
		if p.Relic == 6 {
			need = 8
		}
		if p.Relic == 3 {
			dmg += 15
		}
		if (s.Phase != "crush" && s.Phase != "lock" && s.Phase != "thread" && s.Phase != "front") || p.Charge < need {
			*events = append(*events, Event{"need_draw", p.ID, 0})
			return false
		}
		if !s.lineOpen(p, events) {
			return false
		}
		// A piercing lure deliberately re-aims an already locked ray.
		// It does not restart the timer. The archer still has to dodge.
		s.End = LockRay(s.Origin, p.At)
		if s.Phase == "crush" {
			s.End = p.At
		}
		s.Target = p.ID
		p.Charge = 0
		s.deal(p, dmg, events)
		*events = append(*events, Event{"lure", p.ID, 0})
	}
	p.Cooldown = p.Kit.Cooldown
	return true
}
