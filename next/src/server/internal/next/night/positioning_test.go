package night

import "testing"

func TestDetourAndReturn(t *testing.T) {
	m := Encounter("grassland.farm", "patrol", 'M', 4, 0, false, 40, 32)
	wall := func(x, y int) bool { return x == 41 && y >= 30 && y <= 34 }
	for tick := 0; tick < 140 && m.Wind == 0; tick++ {
		m.Tick(tick, 44, 32, 0, false, wall)
		if wall(m.X, m.Y) {
			t.Fatal("wall crossed")
		}
	}
	if m.Wind == 0 || m.ObstacleHits == 0 {
		t.Fatal("no route", m)
	}
	for i := 0; i < 150; i++ {
		m.Disengage(wall)
	}
	if m.X != 40 || m.Y != 32 || m.Chasing || m.Wind != 0 {
		t.Fatal("no return", m)
	}
}
func TestKiteAndSlam(t *testing.T) {
	m := Encounter("x", "archer", 'R', 17, 0, false, 40, 32)
	m.Next = 500
	for tick := 0; tick < 90; tick++ {
		m.Tick(tick, 41, 32, 0, false, nil)
	}
	if m.X != 38 {
		t.Fatal("did not keep range", m)
	}
	b := Encounter("x", "boss", 'B', 28, 0, true, 40, 32)
	b.HP = b.Max / 2
	b.Tick(0, 42, 32, 0, false, nil)
	if !b.SlamHits(42, 33, nil) || b.SlamHits(43, 33, nil) {
		t.Fatal("cross")
	}
	for i := 1; b.Wind > 0; i++ {
		if b.Tick(i, 43, 33, 0, false, nil) > 0 {
			t.Fatal("hit outside")
		}
	}
	if b.After != 0 || b.Pause <= 0 {
		t.Fatal("missing recovery")
	}
}

func TestVacatePlayerCell(t *testing.T) {
	m := Encounter("x", "sentry", 'M', 4, 0, false, 40, 32)
	m.Acc = 1000
	m.Tick(1, 40, 32, 0, false, nil)
	if m.Wind != 0 || cheb(m.X, m.Y, 40, 32) != 1 {
		t.Fatal(m)
	}
}

func TestStandardMainHandReach(t *testing.T) {
	for _, job := range []int{1, 2, 3, 4, 5} {
		for _, tc := range []struct{ family, reach int }{{1, 1750}, {2, 6000}, {3, 5000}} {
			for _, lv := range []int{1, 100, 200} {
				tpl := Gear(tc.family, lv)
				if ticks, reach := BasicProfile(tpl); ticks != 20 || reach != tc.reach {
					t.Errorf("template %d: ticks %d reach %d", tpl, ticks, reach)
				}
				for dx := -7; dx <= 7; dx++ {
					for dy := -7; dy <= 7; dy++ {
						want := (dx*dx+dy*dy)*1000000 <= tc.reach*tc.reach
						if WeaponReach(job, tpl, dx, dy) != want {
							t.Fatalf("school %d template %d offset %d,%d want %t", job, tpl, dx, dy, want)
						}
						if WeaponReach(job, 0, dx, dy) != BasicReach(job, dx, dy) {
							t.Fatalf("unarmed school %d offset %d,%d", job, dx, dy)
						}
					}
				}
			}
		}
	}
}

func TestProfileSwap(t *testing.T) {
	var s Swing
	if !s.BeginWeapon(20, 24) || s.BeginWeapon(40, 17) || !s.BeginWeapon(44, 17) || s.NextAt() != 61 {
		t.Fatal(s)
	}
	if !WeaponReach(1, 1021005, 2, 0) || WeaponReach(1, 1001005, 2, 0) || WeaponReach(3, 1022005, 6, 0) || !WeaponReach(3, 1023005, 6, 2) {
		t.Fatal("reach")
	}
	if BasicDamage(100, 17) != 85 || BasicDamage(100, 24) != 120 {
		t.Fatal("cadence")
	}
}
