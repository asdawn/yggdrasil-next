package road

import "testing"

func TestExpeditionCredit(t *testing.T) {
	s := NewField(Config{Kit: 3})
	p := &s.Players[0]
	var events []Event
	p.Guard, p.At = 3, Point{200, 335}
	s.Phase, s.Left, s.End = "dash", 7, Point{1100, 335}
	s.TraceCharge(&events)
	if p.Credit.Counters != 1 || p.Credit.Damage != 0 || !p.Credit.Earned() {
		t.Fatal("parry", p)
	}
	p.Credit = Credit{}
	p.At = s.Objects[0].At
	for range 39 {
		s.Interact(p, &events)
	}
	if p.Credit.Earned() {
		t.Fatal("unfinished work")
	}
	s.Interact(p, &events)
	if !p.Credit.Earned() {
		t.Fatal("gate")
	}
	var room Session
	room.EnterWell()
	room.JoinLoadout(9, 2, false, Progress{Sites: 8})
	v := room.Snapshot()
	v.wellStage("drag", &events)
	for range 12 {
		v.rescue(&v.Players[0], &events)
	}
	if v.Well.Rescue != Saved || !v.Players[0].Credit.Earned() {
		t.Fatal("knife rescue", v)
	}
	v.Done = true
	v.Bull = 0
	if SummarizeFor(v, 9).Finds() != 48 || SummarizeFor(v, 8).Finds() != 0 {
		t.Fatal("personal eligibility")
	}
	if (Credit{Damage: 11}).Earned() || !(Credit{Damage: 12}).Earned() {
		t.Fatal("threshold")
	}
}

func TestRelicChoices(t *testing.T) {
	names := map[string]bool{}
	for job := 1; job <= 3; job++ {
		for i, r := range Catalog(job) {
			if names[r.Name] || r.Name == "" || r.Trade == "" {
				t.Fatal(r)
			}
			names[r.Name] = true
			for _, alt := range []bool{false, true} {
				var room Session
				if !room.JoinLoadout(1, job, alt, Progress{Relic: byte(i + 1)}) {
					t.Fatal(job, i)
				}
				p := room.Snapshot().Players[0]
				k, _ := StartKit(p.Kit.ID)
				if p.Kit.Power != k.Power+r.Power || p.Kit.Interval != k.Interval+r.Interval ||
					p.Kit.Reach != k.Reach+r.Reach || p.Kit.GuardWindow != k.GuardWindow+r.Window ||
					p.Kit.Cooldown != k.Cooldown+r.Cooldown || p.speed(false) != 12+r.Speed ||
					p.Kit.Interval < 1 || p.Kit.Power < 1 || p.Kit.Cooldown < 1 || p.speed(false) < 1 {
					t.Fatal(p, r)
				}
			}
		}
	}
	if len(names) != 24 {
		t.Fatal(len(names))
	}
	var events []Event
	for job := 1; job <= 3; job++ {
		var room Session
		room.JoinLoadout(1, job, false, Progress{Relic: 6})
		s := room.Snapshot()
		p := &s.Players[0]
		p.Power, p.Charge = 2, 8
		s.Phase = "lock"
		if !s.secondary(p, &events) || job == 2 && p.Power != 1 || job == 3 && s.Target != 1 {
			t.Fatal(p)
		}
	}
}

func TestPartyPressure(t *testing.T) {
	for size := 2; size <= 3; size++ {
		for _, counter := range []bool{false, true} {
			var room Session
			room.Join(1, 1, false)
			room.Assemble(size)
			for j := 2; j <= size; j++ {
				room.Join(j, j, false)
			}
			sawDash := false
			for tick := 0; tick < 420; tick++ {
				v := room.Snapshot()
				if v.Done {
					break
				}
				sawDash = sawDash || v.Phase == "dash"
				for _, p := range v.Players {
					guard := counter && p.ID == 1 && v.Phase == "lock"
					room.Enqueue(p.ID, uint32(tick+1), v.Tick, Input{Held: !guard && (p.Kit.Job != 3 || p.Charge < Full), Special: guard && v.Left == 5})
				}
				room.Tick()
			}
			v := room.Snapshot()
			t.Logf("%d players guard=%t tick=%d cart=%d hp=%d", size, counter, v.Tick, v.Cart, v.Players[0].HP)
			if !v.Done || v.Bull != 0 || !sawDash || counter && (v.Cart != 2 || v.Players[0].Credit.Counters == 0) || !counter && v.Cart == 2 {
				t.Fatal(v)
			}
		}
	}
}

func TestFirstEchoCannotBeSkipped(t *testing.T) {
	var room Session
	room.EnterWell()
	room.Join(1, 1, false)
	v := room.Snapshot()
	var ev []Event
	v.wellStage("echo", &ev)
	v.Bull = 7
	v.deal(&v.Players[0], 40, &ev)
	if v.Done || v.Bull != 1 || v.Players[0].Credit.Damage != 6 {
		t.Fatal("early kill", v)
	}
	for range 80 {
		StepWell(&v, nil)
	}
	if v.EchoGuard || v.Phase != "stun" || v.Players[0].HP != 2 {
		t.Fatal(v)
	}
	v.deal(&v.Players[0], 12, &ev)
	if !v.Done || v.Players[0].Credit.Damage != 7 {
		t.Fatal(v)
	}
}
