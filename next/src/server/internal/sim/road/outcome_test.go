package road

import "testing"

func TestOutcomeUnlocks(t *testing.T) {
	for _, tc := range []struct {
		won          bool
		cart, breaks int
		want         byte
	}{
		{false, 2, 2, 0}, {true, 0, 0, 0}, {true, 1, 0, Campfire}, {true, 0, 1, Shortcut}, {true, 2, 2, Campfire | Shortcut},
	} {
		s := State{Done: true, Cart: tc.cart, Breaks: tc.breaks}
		if !tc.won {
			s.Bull = 10
		}
		got := Summarize(s)
		if got.UnlockRoute() != tc.want || got.Won != tc.won {
			t.Fatal(tc, got)
		}
	}
}

func TestRoadTools(t *testing.T) {
	for gear, want := range []struct{ move, work int }{{12, 40}, {10, 20}, {15, 60}} {
		var s Session
		if !s.JoinEquipped(42, 3, false, byte(gear)) {
			t.Fatal("join", gear)
		}
		s.Enqueue(42, 1, 0, Input{DX: 1})
		s.Tick()
		if s.Snapshot().Players[0].At.X != 650+want.move {
			t.Fatal("movement", gear)
		}
		field := s.Snapshot()
		p := &field.Players[0]
		p.At = Point{955, 185}
		for i := 1; i <= want.work; i++ {
			StepField(&field, []Input{{ID: 42, Interact: true}})
			if (field.Breaks == 1) != (i == want.work) {
				t.Fatal("clear", gear, i)
			}
		}
	}
}
