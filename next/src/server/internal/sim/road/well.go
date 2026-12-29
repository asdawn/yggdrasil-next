package road

import "reliquia/server/internal/next/night"

const WellHP = 360
const (
	Awaiting = iota
	Saved
	Lost
)

type WellState struct {
	Stage  string
	Rescue int
	Open   bool
}

func EnterWell() State {
	center := Point{610, 335}
	return State{
		Well: WellState{Stage: "open"}, Bull: WellHP, Origin: center, Beast: center,
		Phase: "weave", Left: 20,
		Objects: []Obstacle{
			{1, "seal", Point{480, 178}, 38, 1},
			{2, "fire", Point{795, 190}, 38, 0},
			{3, "fire", Point{795, 480}, 38, 0},
			{4, "cocoon", Point{1040, 335}, 35, 0},
			{5, "wall", Point{339, 435}, 30, 1},
		},
	}
}

// EnterWell selects the room before its first member joins.
func (s *Session) EnterWell() {
	if s.keys == nil {
		s.state = EnterWell()
	}
}

func (s *State) ApplyTether(events *[]Event) {
	if s.Done {
		return
	}
	for i := range s.Players {
		p := &s.Players[i]
		if p.HP <= 0 {
			continue
		}
		if _, hit := SweepDisc(s.Origin, s.End, p.At, 36); !hit {
			continue
		}
		if p.Guard > 0 {
			s.wellBlock(p, events)
			continue
		}
		if s.covered(p, events) {
			continue
		}
		p.Tether = 40
		*events = append(*events, Event{"tether", p.ID, 40})
	}
}

func (s *State) wellBlock(p *Actor, events *[]Event) {
	p.Guard = 0
	p.Credit.Counters++
	if p.Kit.Job == 1 {
		p.Power = p.parryPower()
	}
	*events = append(*events, Event{"parry", p.ID, 0})
}

func (s *State) wellHurt(p *Actor, events *[]Event) {
	if p.Guard > 0 {
		s.wellBlock(p, events)
		return
	}
	if s.covered(p, events) {
		return
	}
	p.takeHit(events)
	p.Work, p.Charge, p.drawBeforeStep = 0, 0, 0
	*events = append(*events, Event{"hit", p.ID, p.HP})
}

// A 90 degree cone, including the boundary. The reverse echo uses the
// original locked direction, even after the target moves or leaves.
func (s *State) inFan(at Point, reverse bool) bool {
	dx, dy := s.End.X-s.Origin.X, s.End.Y-s.Origin.Y
	x, y := at.X-s.Origin.X, at.Y-s.Origin.Y
	dot, cross := dx*x+dy*y, dx*y-dy*x
	if reverse {
		dot = -dot
	}
	return x*x+y*y <= 520*520 && dot >= 0 && dot >= cross && dot >= -cross
}

func (s *State) EchoImpact(reverse bool, events *[]Event) {
	if s.Done {
		return
	}
	for i := range s.Players {
		p := &s.Players[i]
		if p.HP > 0 && s.inFan(p.At, reverse) {
			s.wellHurt(p, events)
		}
	}
	if reverse && !s.Well.Open && s.inFan(s.Objects[0].At, true) {
		s.Well.Open = true
		s.Objects[0].HP = 0
		*events = append(*events, Event{"seal", 1, 0})
	}
}

func (s *State) rescue(p *Actor, events *[]Event) {
	if s.Well.Stage != "drag" || s.Well.Rescue != Awaiting || d2(p.At, s.Objects[3].At) > 86*86 {
		p.Work = 0
		return
	}
	p.Work++
	ticks := 20
	if p.RescueKnife {
		ticks = 12
	}
	if p.Work >= ticks {
		s.Well.Rescue = Saved
		p.Credit.Objectives++
		for i := range s.Players {
			s.Players[i].Work = 0
		}
		*events = append(*events, Event{"saved", p.ID, 1})
	}
}

func (s *State) wellStage(stage string, events *[]Event) {
	s.Well.Stage = stage
	for i := range s.Players {
		s.Players[i].Tether, s.Players[i].Work = 0, 0
	}
	switch stage {
	case "drag":
		s.Phase, s.Left = "drag", 200
	case "echo":
		if s.Well.Rescue == Awaiting {
			s.Well.Rescue = Lost
			*events = append(*events, Event{"lost", 4, 0})
		}
		s.EchoGuard = true
		s.Phase, s.Left = "front", 40
		s.track()
	}
}

func (s *State) wellAlive() bool {
	for _, p := range s.Players {
		if p.HP > 0 {
			return true
		}
	}
	s.Done = true
	return false
}

func StepWell(s *State, inputs []Input) (events []Event) {
	if s.Done || s.Well.Stage == "" {
		return
	}
	s.Tick++
	if s.Vault.Layout != 0 {
		s.Vault.Elapsed++
	}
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
		if s.Well.Stage == "sluice" && s.Bull == 0 {
			s.openSluice(&events)
			return
		}
		if s.Done {
			return
		}
	}
	if s.Well.Stage == "sluice" {
		s.stepCrab(&events)
		return
	}
	s.tide(&events)
	// Resolve timed damage only after every player's stance is known.
	for i := range s.Players {
		p := &s.Players[i]
		if p.HP > 0 && p.Tether > 0 {
			if d2(p.At, s.Objects[1].At) <= 48*48 || d2(p.At, s.Objects[2].At) <= 48*48 {
				p.Tether = 0
				events = append(events, Event{"burn", p.ID, 0})
			} else {
				p.Tether--
				if p.Tether == 0 {
					s.wellHurt(p, &events)
				}
			}
		}
	}
	if !s.wellAlive() {
		return
	}
	if stage := night.Phase(s.Well.Stage, s.Bull, WellHP); stage != s.Well.Stage {
		s.wellStage(stage, &events)
		return
	}
	s.Left--
	switch s.Phase {
	case "weave":
		s.track()
		if s.Left == 0 {
			s.Phase, s.Left = "thread", 30
		}
	case "thread":
		if s.Left == 0 {
			s.ApplyTether(&events)
			s.Phase, s.Left = "weave", 50
		}
	case "drag":
		if s.Well.Rescue == Awaiting {
			s.Objects[3].At.X = 640 + 2*s.Left
			if s.Left == 0 {
				s.Well.Rescue = Lost
				events = append(events, Event{"lost", 4, 0})
			}
		}
		if s.Left == 0 {
			s.Phase, s.Left = "weave", 20
		}
	case "front":
		if s.Left == 0 {
			s.EchoImpact(false, &events)
			s.Phase, s.Left = "echo", 40
		}
	case "echo":
		if s.Left == 0 {
			s.EchoImpact(true, &events)
			s.EchoGuard = false
			s.Phase, s.Left = "stun", 60
		}
	case "stun":
		if s.Left == 0 {
			s.Phase, s.Left = "front", 40
			s.track()
		}
	}
	s.wellAlive()
	return
}
