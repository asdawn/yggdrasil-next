package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/sim"
)

func TestWolfWarningRoute(t *testing.T) {
	s, _, people := mazeFixture(t)
	s.cap = new(sim.Capital)
	n, peer := people[0], people[1]
	a := n.act
	a.job, a.sex = 4, 2
	for _, tc := range []struct {
		name              string
		from, x, y, level int
		want              bool
	}{
		{"farm", 8, 48, 48, 1, true},
		{"ravine", 200, 216, 32, 4, true},
		{"east across boundary", 183, 216, 32, 1, true},
		{"pups", 8, 24, 32, 1, false},
		{"east road", 8, 183, 32, 4, false},
		{"graduated", 8, 48, 48, 5, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a.huntAdvice = huntAdvice{}
			a.x, a.y, a.level = tc.from, 32, tc.level
			a.zoneKey = zoneAt(a.mapKey, a.x, a.y)
			fieldMove(t, n, 2, tc.x, tc.y, a.moveOrigin())
			warned, first := -1, -1
			walked := 0
			for len(a.path) > 0 {
				step := a.path[0]
				a.acc = step.cost - s.moveRate(a)
				prev := a.huntAdvice.wolvesSent
				n.step()
				if a.x != step.x || a.y != step.y {
					t.Fatal("walk changed", a.x, a.y, step)
				}
				walked += step.cost
				want := 0
				if !prev && a.huntAdvice.wolvesSent {
					warned = walked
					want = 1
				}
				checkPrivateHint(t, n, want, "路标", "四只野狼。锁定一只打到底")
				checkPrivateHint(t, peer, 0, "", "")
				for _, i := range s.zoneMobs[a.zoneKey] {
					m := &s.mobs[i]
					if first < 0 && m.Name == "野狼" && m.CanFocus(a.x, a.y, nil) {
						first = walked
					}
				}
			}
			t.Log(tc.name, "warn", warned, "first", first, "lead ticks", (first-warned)/stepMilli)
			// The ravine camp is only seven running steps from first contact.
			if a.x != tc.x || a.y != tc.y || tc.want != (warned >= 0) || tc.want && first-warned < 3*contract.TickHz*stepMilli/2 {
				t.Fatal("warning or route", a.x, a.y, warned, first)
			}
			if tc.want {
				n.notifyHuntReturn(1, 0)
				checkCampHint(t, n, 0, "")
			}
		})
	}
}

func TestWolfWarningFilters(t *testing.T) {
	s, _, people := mazeFixture(t)
	n := people[0]
	a := n.act
	a.level = 1
	a.path = []moveStep{{x: 48, y: 48}}
	n.notifyWolfPack() // Same destination, another job.
	a.job = 4
	n.offered &^= contract.BitFieldUI
	n.notifyWolfPack()
	n.offered |= contract.BitFieldUI
	a.huntAdvice.returned = true
	n.notifyWolfPack()
	a.huntAdvice.returned = false
	a.maze.ID = 1
	n.notifyWolfPack()
	a.maze.ID = 0
	a.climb = &towerRun{}
	n.notifyWolfPack()
	a.climb = nil
	for _, i := range s.zoneMobs[a.zoneKey] {
		m := &s.mobs[i]
		if m.Name != "野狼" || m.X != 48 || m.Y != 48 {
			continue
		}
		hp := m.HP
		m.HP = 0
		n.notifyWolfPack()
		m.HP = hp
		m.Returning = true
		n.notifyWolfPack()
		m.Returning = false
		m.Chasing = true
		n.notifyWolfPack()
		m.Chasing = false
		if len(n.out) != 0 || a.huntAdvice.wolvesSent {
			t.Fatal("wrong pack or recipient")
		}
		n.writeSnapshot()
		n.notifyWolfPack()
		n.notifyWolfPack()
		checkPrivateHint(t, n, 1, "路标", "农田(24,32)打乳狼")
		return
	}
	t.Fatal("missing wolf")
}
