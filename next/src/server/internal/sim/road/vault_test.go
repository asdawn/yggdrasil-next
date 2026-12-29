package road

import "testing"

func TestSluiceToQueen(t *testing.T) {
	for layout := uint32(0); layout < 2; layout++ {
		for job := 1; job <= 3; job++ {
			for _, alt := range []bool{false, true} {
				var room Session
				room.EnterVault(layout)
				if !room.Join(8, job, alt) {
					t.Fatal("join")
				}
				s := &room.state
				for i := 0; i < 700 && s.Well.Stage == "sluice" && !s.Done; i++ {
					p := s.Players[0]
					target := s.Objects[0].At
					if s.Vault.Plates == 1 {
						target = s.Objects[1].At
					}
					if s.Phase != "bait" {
						target = Point{735, 335}
					}
					d := func(x int) int {
						if x > 7 {
							return 1
						}
						if x < -7 {
							return -1
						}
						return 0
					}
					input := Input{ID: 8, DX: d(target.X - p.At.X), DY: d(target.Y - p.At.Y)}
					if s.Phase == "stun" && s.Vault.Plates == 3 {
						input.Held = job != 3 || p.Charge < 24
					}
					if !room.Enqueue(8, uint32(i+1), s.Tick, input) {
						t.Fatal("input")
					}
					room.Tick()
				}
				if s.Done || s.Bull != WellHP || s.Well.Stage != "open" || s.Players[0].HP != 3 || s.Vault.Plates != 3 || s.Players[0].Credit.Objectives != 2 {
					t.Fatal(layout, job, alt, s)
				}
			}
		}
	}
}

func TestSluiceHazards(t *testing.T) {
	var r Session
	r.EnterVault(0)
	r.Join(9, 2, false)
	s := &r.state
	p := &s.Players[0]
	s.deal(p, 999, &[]Event{})
	if s.Bull != CrabHP || p.Credit.Damage > 0 {
		t.Fatal("armor")
	}
	s.Left = 1
	r.Tick()
	end := s.End
	StepWell(s, []Input{{ID: 9, DY: 1}})
	if s.End != end || s.Phase != "crush" {
		t.Fatal("tracking past lock")
	}
	s.Left = 1
	r.Tick()
	if p.HP != 2 || s.Vault.Plates != 0 || s.Phase != "bait" {
		t.Fatal("missed plate")
	}
	s.Vault.Plates = 1
	s.openSluice(&[]Event{})
	s.Vault.Elapsed = 120
	p.At.Y = 190
	s.tide(&[]Event{})
	if p.HP != 2 {
		t.Fatal("dry bank")
	}
	p.At.Y = 410
	s.tide(&[]Event{})
	if p.HP != 1 {
		t.Fatal("wet bank")
	}
	s.Vault.Plates = 3
	s.tide(&[]Event{})
	if p.HP != 1 {
		t.Fatal("both valves")
	}
}

func TestSluiceGroup(t *testing.T) {
	var r Session
	r.EnterVault(1)
	r.Join(8, 1, true)
	r.Assemble(3)
	for range 10 {
		r.Tick()
	}
	if r.state.Vault.Elapsed != 0 || !r.Join(2, 2, false) || !r.Join(6, 3, true) {
		t.Fatal("assembly")
	}
	r.Tick()
	if r.state.Target != 2 || r.state.Vault.Elapsed != 1 {
		t.Fatal("first target")
	}
	for range 84 {
		r.Tick()
	}
	if r.state.Target != 6 {
		t.Fatal("rotation")
	}
}
