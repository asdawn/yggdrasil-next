package road

import "testing"

func TestForgeRules(t *testing.T) {
	c := Chapter{Bronze: 12}
	if c.Work(Temper) || c.Work(Fit) || c.Work(Unfit) || c.Work(99) {
		t.Fatal(c)
	}
	for i := byte(0); i < 3; i++ {
		if !c.Work(Forge+i) || c.Work(Forge+i) || c.Work(Temper+i) {
			t.Fatal(i, c)
		}
	}
	if c.Bronze != 3 || c.Forged != 7 || c.Revision != 3 {
		t.Fatal(c)
	}
	c.Steps = Scout
	if !c.Work(Temper) || c.Work(Temper) || !c.Work(Unfit) || !c.Work(Fit) || c.Socket != 1 || c.Bronze != 0 || c.Tempered != 1 {
		t.Fatal(c)
	}
}
func TestInsertLoadouts(t *testing.T) {
	for job := 1; job <= 3; job++ {
		for slot := byte(1); slot <= 3; slot++ {
			for relic := byte(0); relic <= 8; relic++ {
				for _, alt := range []bool{true, false} {
					var team Session
					if !team.JoinLoadout(1, job, alt, Progress{Chapter: Chapter{Forged: 7, Tempered: 7, Socket: slot}, Relic: relic}) {
						t.Fatal(job)
					}
					p := &team.state.Players[0]
					if p.Kit.Power <= 0 || p.Grade != 2 || p.Insert != slot || p.speed(false) < 1 {
						t.Fatal(p)
					}
					if slot == 2 && p.techDuration() != 70 {
						t.Fatal("timer")
					}
					if slot == 3 {
						p.HP = 1
						var ev []Event
						p.takeHit(&ev)
						if p.Ember || p.HP != 1 || len(ev) != 1 {
							t.Fatal("first ember")
						}
						team.Suspend(1)
						p.takeHit(&ev)
						if p.HP != 0 {
							t.Fatal("ember duplicated")
						}
					}
				}
			}
		}
	}
	for job := 1; job <= 3; job++ {
		var team Session
		team.JoinLoadout(1, job, false, Progress{Chapter: Chapter{Forged: 1, Socket: 1}})
		p := &team.state.Players[0]
		if p.speed(false) != 10 || p.parryPower() != 28 {
			t.Fatal(p)
		}
		p.Power, p.Charge = 2, 18
		var ev []Event
		team.state.ResolveAct(p, Input{Held: job != 3}, &ev)
		if len(ev) != 1 || ev[0].Value != []int{0, 24, 24, 23}[job] {
			t.Fatal(job, ev)
		}
	}
}
