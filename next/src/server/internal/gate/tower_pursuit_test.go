package gate

import (
	"testing"

	"reliquia/server/internal/next/night"
)

func TestTowerBridgeGuards(t *testing.T) {
	s, _, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.job, a.level = 3, 100
	first := 0
	for _, test := range []struct {
		side     string
		x, index int
	}{
		{"east", 37, 1}, {"west", 11, 0},
	} {
		t.Run(test.side, func(t *testing.T) {
			r := readyTowerClock(t, n, 1)
			checkTowerClock(t, n, 0)
			a.x, a.y = test.x, 29
			a.mainTemplate = 0
			m := &r.mobs[test.index]
			if m.Name != "桥卫" || cheb(m.X, m.Y, a.x, a.y) != 3 || !a.canStand(s, a.x, a.y) || !s.canHit(a, m, 0) {
				t.Fatalf("archer cannot attack from %d,%d", a.x, a.y)
			}
			hp := a.hp
			warned := false
			for tick := 1; tick <= 200; tick++ {
				n.stepTower()
				if !a.canStand(s, m.X, m.Y) {
					t.Fatal("guard crossed a wall")
				}
				if m.Wind > 0 {
					warned = true
				}
				if a.hp < hp {
					if !warned || cheb(m.X, m.Y, a.x, a.y) > 1 {
						t.Fatal("unwarned hit outside melee range")
					}
					if first != 0 && tick != first {
						t.Fatalf("unequal bridge pursuit, east %d ticks west %d", first, tick)
					}
					first = tick
					t.Logf("first impact tick %d at %d,%d", tick, m.X, m.Y)
					checkTowerClock(t, n, 0)
					return
				}
			}
			t.Fatalf("stationary archer at %d,%d remained unharmed for ten seconds, guard at %d,%d", a.x, a.y, m.X, m.Y)
		})
	}
}

func TestTowerWindArcher(t *testing.T) {
	s, _, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.job, a.level = 2, 200
	r := readyTowerClock(t, n, 7)
	checkTowerClock(t, n, 120)
	r.seal = len(r.floor().Points)
	m := &r.mobs[0]
	if m.Name != "风弓" || m.X != 14 || m.Y != 26 {
		t.Fatal(m)
	}
	a.x, a.y = 15, 25
	a.mainTemplate = 0
	g := r.floor().grid
	total := m.HP
	for tick := 0; tick <= 300; tick++ {
		m.Tick(tick, a.x, a.y, a.arm, false, g.BlockedAt)
		if !a.canStand(s, m.X, m.Y) || !s.canHit(a, m, 0) {
			t.Fatal("lost line of sight", tick, m.X, m.Y)
		}
		if tick%21 != 0 {
			continue
		}
		a.swing.Began -= 21
		hit := s.strikeOne(a, night.B, 0, true, 1)
		if hit.dmg <= 0 {
			t.Fatal("missed in-range shot", tick, m.X, m.Y)
		}
		if hit.killed {
			t.Logf("wind archer HP %d, kill tick %d, position %d,%d", total, tick, m.X, m.Y)
			return
		}
	}
	t.Fatal("unclearable wind archer", m.HP, m.X, m.Y)
}
