package road

const CrabHP = 120

// Only the alternate West Well route uses these fields. Stage changes
// keep the original room, seats, controller sequences and encounter clock.
type Vault struct {
	Layout, Plates, Turn, Elapsed int
}

func (s *Session) EnterVault(clears uint32) {
	if s.keys != nil {
		return
	}
	s.EnterWell()
	v := &s.state
	v.Vault.Layout = int(clears%2) + 1
	v.Well.Stage = "sluice"
	v.Bull, v.Phase, v.Left = CrabHP, "bait", 60
	x := 790
	if v.Vault.Layout == 2 {
		x = 430
	}
	v.Objects = []Obstacle{
		{1, "plate", Point{x, 205}, 52, 0}, {2, "plate", Point{x, 465}, 52, 0},
		{3, "sluice", Point{175, 335}, 45, 1}, {4, "wall", Point{315, 155}, 29, 1}, {5, "wall", Point{315, 515}, 29, 1},
	}
}

// Rotate through living players. The marked position is frozen during
// crush. Everyone can bait the attack and a shield does not spoil a plate.
func (s *State) aimClaw() {
	for i := range s.Players {
		p := &s.Players[(s.Vault.Turn+i)%len(s.Players)]
		if p.HP > 0 {
			s.Target, s.End = p.ID, p.At
			return
		}
	}
}

func (s *State) stepCrab(events *[]Event) {
	s.Left--
	switch s.Phase {
	case "bait":
		s.aimClaw()
		if s.Left == 0 {
			s.Phase, s.Left = "crush", 24
		}
	case "crush":
		if s.Left != 0 {
			return
		}
		for i := range s.Players {
			p := &s.Players[i]
			if p.HP > 0 && d2(p.At, s.End) <= 80*80 {
				s.wellHurt(p, events)
			}
		}
		if !s.wellAlive() {
			return
		}
		s.Phase, s.Left = "bait", 55
		s.Vault.Turn++
		for i := 0; i < 2; i++ {
			if d2(s.End, s.Objects[i].At) > 52*52 {
				continue
			}
			if s.Vault.Plates&(1<<i) == 0 {
				for j := range s.Players {
					p := &s.Players[j]
					if p.ID == s.Target {
						p.Credit.Objectives++
					}
				}
				s.Vault.Plates |= 1 << i
				*events = append(*events, Event{"plate", i + 1, s.Vault.Plates})
			}
			// A spent plate still cracks the shell. Players who missed a
			// damage window cannot get stuck after lighting both plates.
			s.Phase, s.Left = "stun", 66
			break
		}
	case "stun":
		if s.Left == 0 {
			s.Phase, s.Left = "bait", 55
		}
	}
}

func (s *State) openSluice(events *[]Event) {
	next := EnterWell()
	s.Objects, s.Well, s.Origin, s.Beast = next.Objects, next.Well, next.Origin, next.Beast
	s.Bull, s.Phase, s.Left, s.ChillUntil = WellHP, "weave", 35, 0
	for i := range s.Players {
		p := &s.Players[i]
		p.Work, p.Charge, p.Recovery, p.Guard, p.Cover, p.drawBeforeStep = 0, 0, 0, 0, 0, 0
		p.At = Point{980, 335}
		if p.Kit.Job == 1 {
			p.At.X = 770
		}
		if s.Vault.Plates == 3 && p.HP > 0 {
			p.HP = min(3, p.HP+1)
		}
	}
	s.spread()
	s.track()
	*events = append(*events, Event{"sluice", 0, s.Vault.Plates})
}

// Leaving a valve shut floods that bank at regular intervals. The same
// clock drives the countdown and impact. Players can use the dry bank.
func (s *State) tide(events *[]Event) {
	if s.Vault.Layout == 0 || s.Vault.Plates == 3 || s.Vault.Elapsed%120 != 0 {
		return
	}
	for i := range s.Players {
		p := &s.Players[i]
		if p.HP > 0 && (s.Vault.Plates&1 == 0 && p.At.Y <= 260 || s.Vault.Plates&2 == 0 && p.At.Y >= 410) {
			s.wellHurt(p, events)
		}
	}
}
