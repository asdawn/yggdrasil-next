package road

import (
	"reflect"
	"testing"
)

func TestChargeField(t *testing.T) {
	for _, tc := range []struct {
		y   int
		hit bool
	}{{40, true}, {41, true}, {42, false}} {
		if _, hit := SweepDisc(Point{}, Point{1000, 0}, Point{35, tc.y}, 41); hit != tc.hit {
			t.Fatal(tc)
		}
	}
	if _, ok := SweepDisc(Point{}, Point{}, Point{1, 0}, 1); !ok {
		t.Fatal("stationary tangent")
	}
	s := NewField(Config{})
	s.Objects = []Obstacle{{4, "cart", Point{600, 335}, 30, 2}, {3, "wall", Point{400, 335}, 30, 1}, {2, "wall", Point{400, 335}, 30, 1}}
	s.Players[0].At = Point{580, 335}
	s.Players = append(s.Players, Actor{ID: 2, At: Point{580, 335}, HP: 3})
	for i := 0; i < Aim; i++ {
		StepField(&s, nil)
	}
	if s.Target != 1 {
		t.Fatal("tie")
	}
	var events []Event
	for i := 0; i < Lock+Dash; i++ {
		events = append(events, StepField(&s, []Input{{ID: 1, DY: -1}})...)
	}
	if len(events) != 1 || events[0].ID != 2 || s.Cart != 2 || s.Players[1].HP != 3 {
		t.Fatal(events, s)
	}
	// Sweep several consecutive segments through a player; charge damage is once.
	s = NewField(Config{})
	s.Phase = "dash"
	s.Left = Dash
	s.Beast = Point{590, 252}
	s.Origin = s.Beast
	s.End = Point{710, 252}
	for i := 0; i < Dash; i++ {
		StepField(&s, nil)
	}
	if s.Players[0].HP != 2 {
		t.Fatal(s.Players)
	}
	s = NewField(Config{})
	s.Players[0].At = Point{955, 185}
	for i := 0; i < 39; i++ {
		StepField(&s, []Input{{ID: 1, Interact: true}})
	}
	if s.Breaks != 0 {
		t.Fatal("early")
	}
	StepField(&s, []Input{{ID: 1, Interact: true}})
	if s.Breaks != 1 || s.Phase != "lock" {
		t.Fatal(s)
	}
}
func TestCoverBlocksShot(t *testing.T) {
	s := NewField(Config{})
	s.Players[0].Charge = Full
	s.Players[0].At = Point{1160, 335}
	ev := StepField(&s, nil)
	if len(ev) != 1 || ev[0].Kind != "blocked" || s.Bull != BossHP {
		t.Fatal(ev, s)
	}
}

func TestFieldPlayable(t *testing.T) {
	for _, quick := range []bool{false, true} {
		play := func() (State, []Event) {
			s := NewField(Config{Quick: quick})
			var log []Event
			for i := 0; i < 600 && !s.Done; i++ {
				p := s.Players[0]
				in := Input{ID: 1, Held: p.Charge < Full}
				dest := 252
				if s.Breaks == 0 && (s.Phase == "lock" || s.Phase == "dash") || s.Breaks == 1 && (s.Phase == "aim" || s.Phase == "stun") {
					dest = 420
				}
				if s.Breaks >= 2 && (s.Phase == "lock" || s.Phase == "dash") {
					dest = 420
				}
				if p.At.Y < dest {
					in.DY = 1
				} else if p.At.Y > dest {
					in.DY = -1
				}
				log = append(log, StepField(&s, []Input{in})...)
			}
			return s, log
		}
		a, events := play()
		b, again := play()
		if !reflect.DeepEqual(a, b) || !reflect.DeepEqual(events, again) {
			t.Fatal("not deterministic")
		}
		if a.Bull != 0 || a.Breaks != 2 || a.Cart != 2 || a.Players[0].HP != 3 {
			t.Fatal(a, events)
		}
		t.Log(quick, a.Tick, events)
	}
	s := NewField(Config{})
	for i := 0; i < 400; i++ {
		StepField(&s, nil)
	}
	if !s.Done || s.Players[0].HP != 0 {
		t.Fatal("idle must lose")
	}
}
