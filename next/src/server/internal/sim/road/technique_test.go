package road

import "testing"

func TestCoverContactAndWell(t *testing.T) {
	s := NewField(Config{Kit: 3})
	p := &s.Players[0]
	p.At = Point{305, 435}
	s.Phase, s.Left, s.End = "dash", Dash, Point{1200, 335}
	StepField(&s, []Input{{ID: 1, Tech: true}})
	if s.Phase != "stun" || s.Left != 12 || p.Power != 0 || p.Credit.Counters != 1 || p.HP != 3 || p.Cover != 0 || s.Cart != 2 {
		t.Fatal("off-axis intercept must stop the bull without a riposte", s)
	}
	var team Session
	team.EnterWell()
	team.Join(1, 2, false)
	team.Join(2, 1, false)
	team.Join(3, 3, false)
	w := &team.state
	w.Phase, w.Left, w.End = "thread", 1, Point{1200, 335}
	w.Players[0].At = Point{915, 335}
	w.Players[0].Tether = 1
	w.Players[2].At = Point{916, 335}
	StepWell(w, []Input{{ID: 2, Tech: true}})
	if w.Players[0].HP != 3 || w.Players[0].Tether != 0 || w.Players[1].Credit.Counters != 1 || w.Players[2].Tether != 40 {
		t.Fatal("145 is protected, 146 is vulnerable regardless of actor order", w)
	}
	for range CoverTicks - 1 {
		StepWell(w, []Input{{ID: 2, DX: 1, Held: true}})
	}
	if w.Players[1].At.X != 770 || w.Players[1].Shots != 0 {
		t.Fatal("immobile")
	}
	StepWell(w, nil)
	w.EchoImpact(false, &[]Event{})
	if w.Players[0].HP != 2 || w.Players[1].HP != 2 {
		t.Fatal("shield did not expire")
	}
}

func TestChillWindow(t *testing.T) {
	var team Session
	team.Join(1, 2, false)
	team.Join(2, 2, true)
	s := &team.state
	a, b := &s.Players[0], &s.Players[1]
	a.Power, b.Power = 3, 2
	cast := []Input{{ID: 1, Tech: true}, {ID: 2, Tech: true}}
	StepField(s, cast)
	if a.Power != 3 || a.TechCD != 0 {
		t.Fatal("early cast spent fire")
	}
	s.Phase, s.Left = "lock", 1
	ray := s.End
	StepField(s, cast)
	if s.Left != 16 || a.Power != 1 || b.Power != 2 || b.TechCD != 0 || a.TechCD != 120 || s.End != ray {
		t.Fatal(s)
	}
	for range 16 {
		StepField(s, cast)
	}
	if s.Phase != "dash" || b.Power != 2 || a.TechCD != 104 {
		t.Fatal("chain freeze", s)
	}
	for _, phase := range []string{"thread", "front", "echo"} {
		var well Session
		well.EnterWell()
		well.Join(1, 2, false)
		w := &well.state
		w.Phase, w.Left = phase, 1
		p := &w.Players[0]
		p.Power = 1
		w.technique(p, Input{}, &[]Event{})
		if p.Power != 1 || p.TechCD != 0 {
			t.Fatal("not enough fire")
		}
		p.Power = 2
		w.technique(p, Input{}, &[]Event{})
		if w.Left != 17 || p.Power != 0 {
			t.Fatal(phase)
		}
	}
}

func TestVaultDirectionAndSight(t *testing.T) {
	var room Session
	room.Join(5, 3, false)
	s := &room.state
	p := &s.Players[0]
	p.Charge = 5
	s.Phase, s.Left = "lock", 12
	room.Enqueue(5, 1, 0, Input{Tech: true, Held: true, DY: -1})
	room.Enqueue(5, 2, 0, Input{Held: true})
	room.Tick()
	if p.At.Y != 156 || p.Charge != Full || p.TechCD != 120 {
		t.Fatal("reward locked-line escape", p)
	}
	room.Tick()
	if p.At.Y != 156 || p.Charge != Full || p.TechCD != 119 {
		t.Fatal("stuck key after release", p)
	}
	room.Suspend(5)
	if p.TechCD != 119 || p.Charge != 0 {
		t.Fatal("reconnect reset cooldown")
	}
	p.At = Point{375, 155}
	p.TechCD, p.Charge = 0, 6
	StepField(s, []Input{{ID: 5, Tech: true, DX: 1}})
	if p.At.X != 375 || p.TechCD != 0 || p.Charge != 6 {
		t.Fatal("through wall")
	}
	StepField(s, []Input{{ID: 5, Tech: true, DY: -1}})
	if p.At.Y != 155 || p.TechCD != 0 {
		t.Fatal("arena edge")
	}
	s.End = Point{1200, 335}
	p.At = Point{1130, 335}
	StepField(s, []Input{{ID: 5, Tech: true}})
	if p.Charge != 6 || p.At.Y != 431 {
		t.Fatal("cart already provided cover")
	}
}

func TestCooldownAndInterruptedInputs(t *testing.T) {
	var room Session
	room.Join(3, 1, true)
	room.Enqueue(3, 1, 0, Input{Tech: true})
	room.Suspend(3)
	room.Tick()
	if room.state.Players[0].TechCD != 0 {
		t.Fatal("stale input")
	}
	room.state.Left = 1000
	for i := 0; i <= 120; i++ {
		room.Enqueue(3, uint32(i+1), room.state.Tick, Input{Tech: true})
		room.Tick()
		if room.state.Players[0].TechCD != 120-i%120 {
			t.Fatal("repeat", i)
		}
	}
}

func TestVaultDirectionGrace(t *testing.T) {
	s := NewField(Config{Kit: 1})
	p := &s.Players[0]
	p.Charge = 9
	s.Phase, s.Left = "lock", 12
	StepField(&s, []Input{{ID: 1, Held: true, DY: 1}})
	if p.Charge != 0 {
		t.Fatal("normal movement keeps draw")
	}
	StepField(&s, []Input{{ID: 1, Held: true, Tech: true, DY: 1}})
	if p.Charge != Full {
		t.Fatal("lost pre-vault draw", p)
	}
	at := p.At
	StepField(&s, []Input{{ID: 1, Held: true, DY: 1}})
	if p.At != at || p.Charge != Full {
		t.Fatal("lost post-vault draw", p)
	}
	StepField(&s, []Input{{ID: 1, DY: 1}})
	if p.Charge != 0 || p.Shots != 1 || s.Bull != BossHP-p.Kit.Power {
		t.Fatal("release", p)
	}
}
