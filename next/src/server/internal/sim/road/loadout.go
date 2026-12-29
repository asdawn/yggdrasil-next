package road

// Kit numbers are local loadout choices. Job numbers retain the world
// protocol mapping (1 warrior, 2 mage, 3 archer). No permanent unlocks.
type Kit struct {
	ID, Job                int
	Name                   string
	Primary, Secondary     int
	Power, Interval, Reach int
	GuardWindow, Cooldown  int
}

func StartKit(id int) (Kit, bool) {
	switch id {
	case 1:
		return Kit{1, 3, "重弓", 303, 301, 38, 9, 1280, 0, 55}, true
	case 2:
		return Kit{2, 3, "快弓", 303, 301, 28, 3, 1280, 0, 40}, true
	case 3:
		return Kit{3, 1, "巨剑", 101, 104, 22, 14, 198, 8, 52}, true
	case 4:
		return Kit{4, 1, "盾剑", 101, 104, 16, 10, 178, 16, 40}, true
	case 5:
		return Kit{5, 2, "焰杖", 201, 202, 14, 14, 890, 0, 96}, true
	case 6:
		return Kit{6, 2, "雷杖", 201, 202, 10, 12, 790, 0, 60}, true
	}
	return Kit{}, false
}

func (s *State) CanAct(p *Actor) bool {
	return !s.Done && p.HP > 0 && p.Recovery == 0 && p.Work == 0
}
func (s *State) ResolveAct(p *Actor, in Input, events *[]Event) {
	k := p.Kit
	if k.Job == 3 {
		if !in.Held && p.Charge > 0 && !s.lineOpen(p, events) {
			p.Charge = 0
			return
		}
		s.shoot(p, in.Held, events)
		return
	}
	if !in.Held || p.Guard > 0 {
		return
	}
	if d2(p.At, s.Beast) > k.Reach*k.Reach {
		*events = append(*events, Event{"range", p.ID, k.Reach})
		return
	}
	if !s.lineOpen(p, events) {
		return
	}
	dmg := k.Power
	if k.Job == 2 {
		dmg += p.Power * 3
		if p.Insert == 1 {
			dmg += p.Power * (1 + p.Grade)
		}
		if p.Relic == 7 {
			dmg += 2 * p.Power
		}
		p.Power = min(3, p.Power+1)
	} else if p.Power > 0 {
		dmg += p.Power
		p.Power = 0
	}
	if s.Phase == "stun" {
		dmg *= 2
	}
	p.Recovery = k.Interval
	s.deal(p, dmg, events)
}

func (s *State) lineOpen(p *Actor, events *[]Event) bool {
	if obstacle, blocked := FirstContact(p.At, s.Beast, 0, s.Objects); blocked {
		*events = append(*events, Event{"blocked", obstacle.ID, 0})
		return false
	}
	return true
}

func (s *State) deal(p *Actor, damage int, events *[]Event) {
	if s.Well.Stage == "sluice" && s.Phase != "stun" {
		*events = append(*events, Event{"shell", p.ID, 0})
		return
	}
	// Scale against standing members only. Stagger already doubles attacks.
	// During that window a pair or trio also bypasses part of the armor.
	if len(s.Players) > 1 {
		alive := 0
		for _, a := range s.Players {
			if a.HP > 0 {
				alive++
			}
		}
		if alive > 1 {
			divisor := 2 * alive
			if s.Phase == "stun" {
				divisor = alive + 1
			}
			damage = max(1, (2*damage+divisor/2)/divisor)
		}
	}
	// The first pair of cones must resolve even against a burst volley.
	// Later cycles can still be interrupted by the killing blow.
	if s.EchoGuard {
		damage = min(damage, max(0, s.Bull-1))
	}
	p.Shots++
	p.Credit.Damage += min(damage, s.Bull)
	s.Bull = max(0, s.Bull-damage)
	*events = append(*events, Event{"shot", p.ID, damage})
	if s.Bull == 0 && s.Well.Stage != "sluice" {
		s.Done = true
	}
}
