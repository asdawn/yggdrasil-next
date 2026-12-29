package road

import (
	"reflect"
	"testing"
)

func TestSessionOrder(t *testing.T) {
	var a, b Session
	for _, id := range []int{9, 3, 5} {
		if !a.Join(id, id%3+1, false) {
			t.Fatal(id)
		}
	}
	for _, id := range []int{5, 3, 9} {
		b.Join(id, id%3+1, false)
	}
	if a.Join(3, 1, true) || a.Join(7, 1, false) {
		t.Fatal("duplicate or overfull")
	}
	for _, s := range []*Session{&a, &b} {
		if !s.Enqueue(3, 1, 0, Input{ID: 9, Special: true}) || s.Enqueue(3, 1, 0, Input{}) || s.Enqueue(3, 2, 1, Input{}) || s.Enqueue(4, 1, 0, Input{}) {
			t.Fatal("sequence/identity")
		}
		s.Tick()
	}
	x, y := a.Snapshot(), b.Snapshot()
	if !reflect.DeepEqual(x, y) || x.Tick != 1 || x.Players[0].ID != 3 || x.Players[0].Guard != 8 {
		t.Fatal(x, y)
	}
	x.Players[0].HP = 0
	x.Objects[0].HP = 0
	if !reflect.DeepEqual(a.Snapshot(), y) {
		t.Fatal("mutable snapshot")
	}
	for i := 0; i < 25; i++ {
		a.Tick()
	}
	if a.Enqueue(3, 2, 0, Input{Special: true}) || a.Snapshot().Players[0].Guard != 0 {
		t.Fatal("stale input or repeated guard")
	}
	a.Leave(3)
	if a.Enqueue(3, 3, 26, Input{}) || len(a.Snapshot().Players) != 2 || a.Join(3, 1, true) {
		t.Fatal("leaked input or reset by rejoining")
	}
}

func TestSessionTimeoutCancelsDraw(t *testing.T) {
	var s Session
	if s.Join(1, 4, false) || !s.Join(1, 3, true) {
		t.Fatal("class validation")
	}
	s.Enqueue(1, 1, 0, Input{Held: true})
	for i := 0; i < 20; i++ {
		s.Tick()
	}
	x := s.Snapshot()
	if x.Players[0].Kit.ID != 2 || x.Players[0].Charge != 0 || x.Players[0].Shots != 0 {
		t.Fatal("expired hold fired", x)
	}
	s.Enqueue(1, 2, 20, Input{Held: true})
	s.Tick()
	s.Enqueue(1, 3, 21, Input{})
	s.Tick()
	if s.Snapshot().Players[0].Shots != 1 {
		t.Fatal("normal release")
	}
}

func TestAssemblyDeadline(t *testing.T) {
	for _, well := range []bool{false, true} {
		start := func() *Session {
			s := new(Session)
			if well {
				s.EnterWell()
			}
			if !s.Join(1, 1, false) {
				t.Fatal("first")
			}
			s.Assemble(3)
			return s
		}
		room := start()
		v := room.Snapshot()
		for i := 0; i < AssemblyTicks-1; i++ {
			if room.Enqueue(1, uint32(i+1), i, Input{Held: true}) {
				t.Fatal("preloaded attack")
			}
			room.Tick()
		}
		if got := room.Snapshot(); got.Done || got.Left != v.Left || got.Bull != v.Bull || got.Waiting != 3 {
			t.Fatal(got)
		}
		if !room.Join(2, 2, false) || !room.Join(3, 3, false) {
			t.Fatal("late in window")
		}
		room.Tick()
		if room.Enqueue(1, 1, AssemblyTicks-1, Input{Held: true}) || !room.Enqueue(1, 1, AssemblyTicks, Input{Held: true}) {
			t.Fatal("stale assembly input")
		}
		if got := room.Snapshot(); got.Waiting != 0 || got.Done || got.Bull != v.Bull || got.Left != v.Left-1 {
			t.Fatal(got)
		}
		room = start()
		for i := 0; i < AssemblyTicks; i++ {
			room.Tick()
		}
		if got := room.Snapshot(); !got.Done || room.Join(2, 2, false) || Summarize(got).Won {
			t.Fatal("deadline", got)
		}
		room = start()
		room.Join(2, 2, false)
		room.Leave(2)
		room.Tick()
		if !room.Snapshot().Done || room.Join(3, 3, false) {
			t.Fatal("partial group")
		}
	}
}
