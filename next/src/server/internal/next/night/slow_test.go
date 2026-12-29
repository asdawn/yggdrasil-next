package night

import "testing"

func TestFieldSlowTravel(t *testing.T) {
	for _, skill := range []int{LeapStrike, IceFall} {
		for _, elite := range []bool{false, true} {
			m := spawn("grassland.farm", "猎物", 'M', 10, 0, elite, 24, 32, [2]int{24, 32})
			m.SlowField(30, skill, false)
			gain, duration := 80, 30
			if skill == IceFall {
				gain, duration = 70, 40
			}
			for i := 0; i <= duration; i++ {
				m.Tick(30+i, 29, 32, 0, false, nil)
				want := min(i+1, duration) * gain
				if i == duration {
					want += 100
				}
				if (m.X-24)*1000+m.Acc != want || m.Y != 32 || m.Wind != 0 {
					t.Fatal("movement budget", skill, elite, i, want, m)
				}
			}
		}
	}
}

func TestFieldSlowOverlap(t *testing.T) {
	m := spawn("grassland.farm", "猎物", 'W', 10, 0, true, 24, 32, [2]int{24, 32})
	m.SlowField(10, IceFall, false)
	m.SlowField(15, IceFall, false)
	m.SlowField(10, IceFall, false)
	m.SlowField(29, LeapStrike, false)
	m.SlowField(20, LeapStrike, false)
	m.CancelAttack()
	for _, tc := range []struct{ tick, want int }{{29, 105}, {54, 105}, {55, 120}, {58, 120}, {59, 150}} {
		if got := m.walkGain(tc.tick, 150); got != tc.want {
			t.Fatal("strongest active slow", tc, got)
		}
	}
	m.Acc, m.Pause = 450, 3
	m.BindFrost(46)
	for now := 46; now <= 58; now++ {
		m.Tick(now, 28, 32, 0, false, nil)
	}
	if m.X != 24 || m.Acc != 570 || m.Pause != 0 {
		t.Fatal("frost and slow deadlines", m)
	}
}

func TestFieldSlowAttackAndReset(t *testing.T) {
	m := spawn("grassland.farm", "猎物", 'M', 10, 0, false, 24, 32, [2]int{24, 32})
	control := m
	m.SlowField(40, IceFall, false)
	m.SlowField(40, LeapStrike, false)
	damage := 0
	for now := 40; now < 80; now++ {
		want := control.Tick(now, 25, 32, 0, false, nil)
		got := m.Tick(now, 25, 32, 0, false, nil)
		if got != want || control.Wind != m.Wind || control.Next != m.Next {
			t.Fatal("slow changed an attack", now, got, want)
		}
		damage += got
	}
	if damage == 0 {
		t.Fatal("fixture never attacked")
	}
	m.SlowField(80, IceFall, true)
	m.X, m.Acc = 26, 900
	m.Disengage(nil)
	if m.X != 25 || m.Acc != 0 || m.iceUntil != 0 || m.leapUntil != 0 || m.slowResist {
		t.Fatal("slow return", m)
	}
	m.SlowField(81, LeapStrike, true)
	m.Hurt(82, m.HP)
	m.SlowField(83, IceFall, false)
	if m.iceUntil != 0 || m.leapUntil != 0 || m.slowResist {
		t.Fatal("dead slot", m)
	}
}

func TestFieldSlowScriptImmunity(t *testing.T) {
	for _, m := range []MobActor{Encounter("grassland.farm", "守卫", 'R', 10, 0, true, 24, 32), {HP: 100, Zone: "tower.camp"}} {
		m.SlowField(1, LeapStrike, true)
		m.SlowField(2, IceFall, false)
		if m.walkGain(3, 90) != 90 {
			t.Fatal(m)
		}
	}
}
