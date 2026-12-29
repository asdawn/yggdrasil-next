package night

import "testing"

func TestFrostDeadline(t *testing.T) {
	for _, elite := range []bool{false, true} {
		m := spawn("grassland.farm", "猎物", 'M', 1, 0, elite, 24, 32, [2]int{24, 32})
		m.Acc, m.Pause = 900, 3
		m.BindFrost(100)
		m.BindFrost(102)
		m.BindFrost(100)
		until := 126
		if elite {
			until = 114
		}
		if m.frostUntil != until {
			t.Fatal("latest deadline", elite, m.frostUntil)
		}
		for tick := 102; tick < until; tick++ {
			m.Tick(tick, 28, 32, 0, false, nil)
			if m.X != 24 || m.Y != 32 || m.Acc != 900 {
				t.Fatal("walked or banked movement", elite, tick, m)
			}
		}
		m.Tick(until, 28, 32, 0, false, nil)
		if m.X != 25 || m.Y != 32 {
			t.Fatal("patrol pause outlasted frost", elite, m)
		}
	}
}

func TestFrostLeavesAttacksAndClearsOnReset(t *testing.T) {
	m := spawn("grassland.farm", "猎物", 'M', 10, 0, false, 24, 32, [2]int{24, 32})
	m.BindFrost(40)
	m.Tick(40, 25, 32, 0, false, nil)
	wind := m.Wind
	if wind <= 0 || wind >= 24 {
		t.Fatal("attack did not start", m)
	}
	dmg := 0
	for tick := 41; tick <= 40+wind; tick++ {
		dmg += m.Tick(tick, 25, 32, 0, false, nil)
	}
	if dmg <= 0 || m.frostUntil != 64 {
		t.Fatal("attack did not land", dmg, m)
	}
	m.Disengage(nil)
	if m.frostUntil != 0 {
		t.Fatal("disengage kept frost")
	}
	m.BindFrost(60)
	m.Hurt(61, m.HP)
	m.BindFrost(62)
	if m.frostUntil != 0 {
		t.Fatal("dead slot kept frost")
	}
}

func TestFrostImmune(t *testing.T) {
	for _, m := range []MobActor{
		Encounter("grassland.farm", "狱卒", 'M', 3, 0, false, 24, 32),
		Encounter("grassland.farm", "守卫", 'M', 10, 0, true, 24, 32),
		{Zone: "sands.temple", WorldBoss: true, Elite: true, HP: 20},
		{Zone: "tower.camp", HP: 20},
	} {
		m.BindFrost(20)
		if m.frostUntil != 0 {
			t.Fatal("script or boss held", m)
		}
	}
}
