package road

import (
	"cmp"
	"slices"
)

// Session is owned by the world, never by a socket. Each actor contributes
// at most one input to the next tick. Snapshots never advance the field.
type Session struct {
	cancelled   bool
	assembledAt int
	state       State
	keys        map[int]controls
}

type controls struct {
	press Point
	last  uint32
	at    int
	input Input
	left  bool
}

func (s *Session) Join(id, job int, alternate bool) bool {
	return s.JoinEquipped(id, job, alternate, 0)
}

func (s *Session) JoinEquipped(id, job int, alternate bool, tool byte) bool {
	return s.JoinLoadout(id, job, alternate, Progress{Tool: tool, Equipped: true})
}
func (s *Session) JoinLoadout(id, job int, alternate bool, progress Progress) bool {
	tool, slot := progress.ActiveTool(), progress.Relic
	if slot > 8 || tool > Boots || id <= 0 || job < 1 || job > 3 || len(s.keys) >= 3 || s.state.Done || s.cancelled {
		return false
	}
	if s.state.Waiting == 0 && (s.state.Tick >= Aim || (s.state.Well.Stage != "" && (s.state.Tick >= 20 || (s.state.Well.Stage != "open" && s.state.Well.Stage != "sluice")))) {
		return false
	}
	if _, seen := s.keys[id]; seen {
		return false
	}
	kit := [...]int{0, 3, 5, 1}[job]
	if alternate {
		kit++
	}
	start := NewField(Config{Kit: kit})
	if s.keys == nil {
		s.keys = make(map[int]controls)
		if s.state.Well.Stage == "" {
			s.state = start
			s.state.Players = nil
		}
	}
	p := start.Players[0]
	p.ID = id
	p.Tool = tool
	p.bind(slot)
	p.socket(progress.Chapter)
	p.RescueKnife = progress.Sites&8 != 0
	if s.state.Well.Stage != "" {
		p.At = Point{980, 335}
		if job == 1 {
			p.At = Point{770, 335}
		}
	}
	s.keys[id] = controls{at: s.state.Tick}
	s.state.Players = append(s.state.Players, p)
	slices.SortFunc(s.state.Players, func(a, b Actor) int { return cmp.Compare(a.ID, b.ID) })
	s.state.track()
	if len(s.state.Players) == s.state.Waiting {
		s.assembledAt = s.state.Tick
		s.state.spread()
		s.state.Waiting = 0
	}
	return true
}

// Inputs carry the last observed server tick, not a client-selected future
// tick. Coalesce movement but preserve one press even if key-up arrives too.
func (s *Session) Enqueue(id int, seq uint32, seen int, in Input) bool {
	c, ok := s.keys[id]
	if !ok || c.left || s.state.Waiting != 0 || s.state.Done || seq <= c.last || (s.assembledAt > 0 && seen <= s.assembledAt) || seen < 0 || seen > s.state.Tick || s.state.Tick-seen > 20 {
		return false
	}
	in.ID = id
	if in.Tech && !c.input.Tech {
		c.press = Point{in.DX, in.DY}
	}
	in.Tech = in.Tech || c.input.Tech
	in.Special = !in.Tech && (in.Special || c.input.Special)
	c.input, c.last, c.at = in, seq, s.state.Tick
	s.keys[id] = c
	return true
}

func (s *Session) Tick() []Event {
	if s.state.Done || len(s.state.Players) == 0 {
		return nil
	}
	if s.state.Waiting != 0 {
		s.state.Tick++
		s.state.Done = s.cancelled || s.state.Tick >= AssemblyTicks
		return nil
	}
	var inputs [3]Input
	for i := range s.state.Players {
		p := &s.state.Players[i]
		c := s.keys[p.ID]
		if s.state.Tick-c.at >= 10 {
			// Losing the controller isn't the same thing as releasing an arrow.
			p.Charge, p.Work, p.drawBeforeStep = 0, 0, 0
			c.input = Input{}
		}
		inputs[i] = c.input
		if c.input.Tech {
			// A same-tick release clears movement for subsequent ticks.
			inputs[i].DX, inputs[i].DY = c.press.X, c.press.Y
		}
		c.input.Special, c.input.Tech = false, false
		s.keys[p.ID] = c
	}
	if s.state.Well.Stage != "" {
		return StepWell(&s.state, inputs[:len(s.state.Players)])
	}
	return StepField(&s.state, inputs[:len(s.state.Players)])
}

func (s *Session) Snapshot() State {
	v := s.state
	v.Players = slices.Clone(v.Players)
	v.Objects = slices.Clone(v.Objects)
	return v
}

func (s *Session) Leave(id int) {
	if _, ok := s.keys[id]; !ok {
		return
	}
	if s.state.Waiting != 0 {
		s.cancelled = true
	}
	s.keys[id] = controls{left: true}
	s.state.Players = slices.DeleteFunc(s.state.Players, func(p Actor) bool { return p.ID == id })
}

const AssemblyTicks = 20 * 20

// Assemble is called once after seating the first player. Only the world
// clock advances this window. The encounter keeps its full opening warning.
func (s *Session) Assemble(total int) {
	if s.state.Tick == 0 && len(s.state.Players) == 1 && total >= 2 && total <= 3 {
		s.state.Waiting = total
	}
}

// Suspend preserves position, hit points, cooldowns and effects. A queued
// release or a channel must never finish on behalf of a disconnected client.
func (s *Session) Suspend(id int) bool {
	c, ok := s.keys[id]
	if !ok || c.left || s.state.Waiting != 0 {
		return false
	}
	s.keys[id] = controls{at: s.state.Tick}
	for i := range s.state.Players {
		p := &s.state.Players[i]
		if p.ID == id {
			p.Charge, p.Work, p.drawBeforeStep = 0, 0, 0
			return true
		}
	}
	return false
}

// Place the assembled party once. The nearest player starts on the wagon
// line, so an unattended opening charge can't solve the gate by itself.
func (s *State) spread() {
	seats := s.Players
	if len(seats) < 2 {
		return
	}
	order := slices.Clone(seats)
	slices.SortStableFunc(order, func(a, b Actor) int { return cmp.Compare(a.Kit.Job, b.Kit.Job) })
	for i, p := range order {
		for j := range seats {
			if seats[j].ID != p.ID {
				continue
			}
			if s.Well.Stage != "" {
				seats[j].At.Y = []int{335, 281, 389}[i]
			} else {
				seats[j].At.Y = []int{335, 251, 419}[i]
			}
		}
	}
	s.track()
}
