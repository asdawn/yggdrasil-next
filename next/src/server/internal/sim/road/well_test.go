package road

import "testing"

func TestEchoOpensShortcut(t *testing.T) {
	s := EnterWell()
	s.End = Point{1100, 474}
	s.Players = []Actor{{ID: 1, At: Point{820, 335}, HP: 3}}
	var events []Event
	s.EchoImpact(false, &events)
	if s.Well.Open || s.Players[0].HP != 2 {
		t.Fatal("front", s)
	}
	s.Players[0].At = Point{520, 335}
	s.EchoImpact(true, &events)
	if !s.Well.Open || s.Players[0].HP != 1 {
		t.Fatal("rear", s)
	}
	s = EnterWell()
	s.End = Point{1100, 335}
	s.EchoImpact(true, &events)
	if s.Well.Open {
		t.Fatal("miss opened seal")
	}
	s.End = Point{1100, 474}
	s.Done = true
	s.EchoImpact(true, &events)
	if s.Well.Open {
		t.Fatal("posthumous echo")
	}
}

func TestWellTetherAndRescue(t *testing.T) {
	var room Session
	room.EnterWell()
	room.Join(1, 1, false)
	for i := 0; i < 50; i++ {
		room.Tick()
	}
	s := room.Snapshot()
	p := &s.Players[0]
	if p.Tether != 40 {
		t.Fatal("missed thread", p)
	}
	p.At = s.Objects[1].At
	StepWell(&s, nil)
	if p.Tether != 0 || p.HP != 3 {
		t.Fatal("brazier", p)
	}
	s.Bull = WellHP * 7 / 10
	StepWell(&s, nil)
	p.At = s.Objects[3].At
	for i := 0; i < 20; i++ {
		StepWell(&s, []Input{{ID: 1, Interact: true}})
	}
	if s.Well.Rescue != 1 || p.Work != 0 {
		t.Fatal("rescue", s)
	}
	s.Bull = 1
	StepWell(&s, nil)
	s.Left = 1
	s.EchoGuard = false // A later front can still be interrupted by a kill.
	p.At = Point{762, 335}
	p.Recovery = 0
	StepWell(&s, []Input{{ID: 1, Held: true}})
	if !s.Done || p.HP != 3 {
		t.Fatal("dead boss hit", s)
	}
}

func TestWellEveryKit(t *testing.T) {
	for id := 1; id <= 6; id++ {
		var room Session
		room.EnterWell()
		k, _ := StartKit(id)
		room.Join(1, k.Job, id%2 == 0)
		for i := 0; i < 700; i++ {
			x := room.Snapshot()
			if x.Done {
				break
			}
			p := x.Players[0]
			in := Input{Held: k.Job != 3 || p.Charge < Full}
			if x.Phase == "drag" && p.At.Y < 407 {
				in = Input{DY: 1}
			}
			if x.Phase == "front" || x.Phase == "echo" {
				in.Held = false
			}
			room.Enqueue(1, uint32(i+1), x.Tick, in)
			room.Tick()
		}
		x := room.Snapshot()
		if !x.Done || x.Bull != 0 || !x.Well.Open || x.Well.Rescue != 2 {
			t.Fatalf("%d: %+v", id, x)
		}
		t.Log(id, x.Tick, x.Players[0].HP)
	}
}

func TestWellPartyExit(t *testing.T) {
	for _, rescue := range []bool{false, true} {
		var room Session
		room.EnterWell()
		for i := 1; i <= 3; i++ {
			if !room.Join(i, i, false) {
				t.Fatal("join", i)
			}
		}
		for tick := 0; tick < 500; tick++ {
			v := room.Snapshot()
			if v.Done {
				break
			}
			for _, p := range v.Players {
				in := Input{Held: p.Kit.Job != 3 || p.Charge < Full}
				if v.Phase == "drag" && v.Well.Rescue == Awaiting && rescue {
					in = Input{Interact: p.ID == 2}
				}
				room.Enqueue(p.ID, uint32(tick+1), tick, in)
			}
			room.Tick()
		}
		v := room.Snapshot()
		if !v.Done || v.Bull != 0 || v.Well.Open || (v.Well.Rescue == Saved) != rescue || v.Well.Rescue == Awaiting {
			t.Fatal(rescue, v)
		}
		for i := 1; i <= 3; i++ {
			room.Leave(i)
		}
		if len(room.Snapshot().Players) != 0 {
			t.Fatal("trapped")
		}
	}
}
