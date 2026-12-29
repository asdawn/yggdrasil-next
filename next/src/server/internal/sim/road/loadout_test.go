package road

import "testing"

func TestThreeAnswers(t *testing.T) {
	for id := 1; id <= 6; id++ {
		s := NewField(Config{Kit: id})
		p := &s.Players[0]
		p.At.Y = 335
		s.track()
		s.Phase, s.Left = "lock", 5
		p.Power = 2
		p.Charge = 12
		if p.Kit.Job == 3 {
			p.At.Y = 252
		}
		in := Input{ID: 1, Special: true}
		StepField(&s, []Input{in})
		if p.Cooldown != p.Kit.Cooldown {
			t.Fatal(id, "cooldown")
		}
		for i := 0; i < 13; i++ {
			StepField(&s, nil)
		}
		if s.Cart != 2 {
			t.Fatal("cart", id)
		}
		switch p.Kit.Job {
		case 1:
			if p.HP != 3 || p.Power != 14 || s.Phase != "stun" {
				t.Fatal("parry", id, s)
			}
		case 2:
			if p.Power != 0 || s.Phase != "return" || s.Breaks != 0 {
				t.Fatal("interrupt", id, s)
			}
		case 3:
			if s.Breaks != 1 || s.Bull != 228 {
				t.Fatal("lure", id, s)
			}
		}
	}
}
func TestCounterTiming(t *testing.T) {
	for _, id := range []int{1, 5} {
		s := NewField(Config{Kit: id})
		StepField(&s, []Input{{ID: 1, Special: true}})
		if s.Players[0].Cooldown != 0 || s.Phase != "aim" {
			t.Fatal("early input consumed", id)
		}
	}
	s := NewField(Config{Kit: 3})
	StepField(&s, []Input{{ID: 1, Special: true}})
	for i := 0; i < 67; i++ {
		StepField(&s, nil)
	}
	if s.Players[0].HP != 2 {
		t.Fatal("early guard lasted forever")
	}
}
func TestClassClears(t *testing.T) {
	for id := 3; id <= 6; id++ {
		s := NewField(Config{Kit: id})
		for i := 0; i < 500 && !s.Done; i++ {
			p := s.Players[0]
			in := Input{ID: 1, Held: s.Phase != "lock"}
			if s.Phase == "lock" && s.Left == 5 {
				in.Special = true
			}
			if p.Kit.Job == 2 && s.Phase == "lock" && p.Cooldown > 0 {
				in.DY = 1
			}
			StepField(&s, []Input{in})
		}
		if s.Bull != 0 || s.Cart != 2 || s.Players[0].HP == 0 {
			t.Fatal(id, s)
		}
		t.Log("kit", id, "ticks", s.Tick, "hp", s.Players[0].HP)
	}
}

func TestEveryKitCanBaitWithoutAbilities(t *testing.T) {
	for id := 1; id <= 6; id++ {
		s := NewField(Config{Kit: id})
		for i := 0; i < Aim+Lock+Dash; i++ {
			in := Input{ID: 1}
			if s.Phase == "lock" {
				in.DY = 1
			}
			StepField(&s, []Input{in})
		}
		p := s.Players[0]
		if s.Breaks != 1 || s.Cart != 2 || p.HP != 3 || p.Shots != 0 || p.Cooldown != 0 {
			t.Fatalf("kit %d cannot bait by movement alone: %+v", id, s)
		}
	}
}

func TestCounterCostsAndFailure(t *testing.T) {
	for _, id := range []int{3, 4} {
		s := NewField(Config{Kit: id})
		p := &s.Players[0]
		StepField(&s, []Input{{ID: 1, Special: true}})
		for i := 1; i < p.Kit.GuardWindow; i++ {
			StepField(&s, nil)
		}
		if ev := StepField(&s, nil); len(ev) != 1 || ev[0].Kind != "guard_miss" || p.Power != 0 || p.Cooldown == 0 {
			t.Fatalf("early guard should visibly expire, kit %d: %v", id, ev)
		}
	}
	for _, id := range []int{5, 6} {
		s := NewField(Config{Kit: id})
		p := &s.Players[0]
		p.Power = 3
		s.Phase, s.Left = "lock", 10
		p.At = Point{1150, 200}
		ev := StepField(&s, []Input{{ID: 1, Special: true}})
		if len(ev) != 1 || ev[0].Kind != "range" || p.Power != 3 || p.Cooldown != 0 || s.Phase != "lock" {
			t.Fatalf("failed interrupt must preserve fire, kit %d: %v", id, ev)
		}
	}
	for _, id := range []int{1, 2} {
		s := NewField(Config{Kit: id})
		p := &s.Players[0]
		for i := 0; i < Aim+Lock+Dash; i++ {
			StepField(&s, []Input{{ID: 1, Held: true}})
		}
		if p.HP != 2 || p.Shots != 0 || p.Charge >= Full {
			t.Fatalf("greedy archer %d: %+v", id, p)
		}
	}
}
