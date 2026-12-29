package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/wire"
)

// Negative means no snapshot. Zero means a snapshot with no countdown.
func checkTowerClock(t *testing.T, n *nxConn, want int) {
	t.Helper()
	got := -1
	for len(n.out) > 0 {
		f, _, err := wire.Decode(<-n.out)
		if err != nil {
			t.Fatal(err)
		}
		if f.ID != wire.MsgScene {
			continue
		}
		if got >= 0 {
			t.Fatal("duplicate tower snapshot")
		}
		fs, err := wire.Parse(f.Body)
		if err != nil {
			t.Fatal(err)
		}
		m := wire.FieldMap(fs)
		got = 0
		if raw, found := m[44]; found {
			v, ok := wire.U16(raw)
			if !ok || v == 0 {
				t.Fatal("invalid timer field")
			}
			got = int(v)
		}
		if r := n.act.climb; r != nil {
			if count, ok := u8(m[30]); !ok || int(count) != r.remaining() {
				t.Fatal("stale enemy count", count, r.remaining())
			}
		}
	}
	if got != want {
		t.Fatalf("remaining %d, want %d", got, want)
	}
}

func readyTowerClock(t *testing.T, n *nxConn, floor int) *towerRun {
	t.Helper()
	a := n.act
	a.mapKey = "tower"
	a.changeFloor(floor)
	updateLimits(a)
	a.hp = a.maxHP
	n.writeSnapshot()
	checkTowerClock(t, n, 0)
	p := a.climb.goal()
	a.x, a.y = p[0], p[1]
	if code := n.towerAction(10); code != 0 {
		t.Fatal(code)
	}
	return a.climb
}

func TestTowerPulseClock(t *testing.T) {
	_, _, players := mazeFixture(t)
	n := players[0]
	a := n.act
	for floor := 1; floor <= 10; floor++ {
		if floor == 8 {
			continue
		}
		r := readyTowerClock(t, n, floor)
		if floor < 5 {
			checkTowerClock(t, n, 0)
			continue
		}
		checkTowerClock(t, n, 120)
		// Keep monster attacks separate from the environmental pulse.
		r.mobs = nil
		hp := a.hp
		a.y = 10
		for i := 0; i < 59; i++ {
			n.step()
		}
		checkTowerClock(t, n, -1)
		n.step()
		checkTowerClock(t, n, 60)
		for i := 0; i < 60; i++ {
			n.step()
		}
		checkTowerClock(t, n, 160)
		if a.hp != hp || r.age != 120 {
			t.Fatal("entrance hit", floor, hp, a.hp)
		}
		r.age = 219
		a.path = []moveStep{{x: 24, y: 11, cost: stepMilli}}
		n.step()
		checkTowerClock(t, n, 60)
		if a.y != 11 {
			t.Fatal("movement not committed")
		}
		for i := 0; i < 59; i++ {
			n.step()
		}
		checkTowerClock(t, n, -1)
		want := a.fieldDamage(max(1, a.maxHP/20), 0)
		n.step()
		checkTowerClock(t, n, 160)
		if r.age != 280 || hp-a.hp != want {
			t.Fatal("wrong pulse", floor, hp-a.hp, want)
		}
		for i, p := range r.floor().Points {
			a.x, a.y = p[0], p[1]
			if n.towerAction(10) != 0 {
				t.Fatal("seal", i)
			}
			if i+1 == len(r.floor().Points) {
				checkTowerClock(t, n, 0)
			} else {
				checkTowerClock(t, n, 160)
			}
		}
		hp = a.hp
		r.age = 439
		n.step()
		checkTowerClock(t, n, -1)
		if a.hp != hp {
			t.Fatal("closed mechanism hit")
		}
		if n.towerAction(11) != 0 {
			t.Fatal("leave")
		}
		checkTowerClock(t, n, 0)
	}
}

func TestTowerHornClock(t *testing.T) {
	_, _, players := mazeFixture(t)
	n := players[0]
	a := n.act
	r := readyTowerClock(t, n, 8)
	checkTowerClock(t, n, 220)
	hp := a.hp
	pulse := func(age, y, count, clock int) {
		t.Helper()
		r.age, a.y = age-1, y
		n.step()
		checkTowerClock(t, n, clock)
		if r.remaining() != count || hp != a.hp {
			t.Fatal("horn changed HP or wrong enemy count", age, r.remaining(), count, hp, a.hp)
		}
	}
	pulse(160, 11, 3, 60)
	pulse(220, 10, 3, 220)
	pulse(440, 11, 4, 220)
	pulse(660, 11, 5, 220)
	pulse(880, 11, 5, 220)
	for i := 6; i <= 14; i++ {
		r.mobs[i-6].HP = 0
		clock := 220
		if i == 14 {
			clock = 0
		}
		pulse((i-1)*220, 11, 5, clock)
	}
	r.mobs[9].HP = 0
	pulse(14*220, 11, 4, -1)
	r = readyTowerClock(t, n, 8)
	checkTowerClock(t, n, 220)
	r.age = 219
	for _, p := range r.floor().Points {
		a.x, a.y = p[0], p[1]
		if n.towerAction(10) != 0 {
			t.Fatal("close horn")
		}
		expect := 1
		if r.seal == len(r.floor().Points) {
			expect = 0
		}
		checkTowerClock(t, n, expect)
	}
	pulse(220, 11, 3, -1)
}

func TestTowerClockWaveAndDefeat(t *testing.T) {
	_, _, players := mazeFixture(t)
	n := players[0]
	a := n.act
	r := readyTowerClock(t, n, 10)
	checkTowerClock(t, n, 120)
	for i := range r.mobs {
		r.mobs[i].HP = 0
	}
	count := len(r.mobs)
	r.age = 159
	n.step()
	checkTowerClock(t, n, 120)
	if len(r.mobs) <= count {
		t.Fatal("scheduled wave did not spawn")
	}
	a.hp, a.y, r.age = 1, 11, 279
	n.step()
	checkTowerClock(t, n, 0)
	if a.climb != nil || a.returns != 1 || a.hp != a.maxHP {
		t.Fatal("defeat did not stop timer")
	}
}

func TestTowerClockSelect(t *testing.T) {
	s, _, players := mazeFixture(t)
	n := players[0]
	r := readyTowerClock(t, n, 6)
	checkTowerClock(t, n, 120)
	r.age = 97
	n.offered &^= contract.BitFieldUI
	n.writeSnapshot()
	checkTowerClock(t, n, 0)
	n.offered |= contract.BitFieldUI
	selectAgain := func(c *nxConn, take byte) {
		t.Helper()
		var req wire.Builder
		req.Q(2, 0)
		req.Q(4, n.act.cid)
		req.U8(6, take)
		body, err := req.Bytes()
		if err != nil || !c.selectPlayer(body) {
			t.Fatal("select failed", err)
		}
	}
	selectAgain(n, 0)
	checkTowerClock(t, n, 23)
	next := &nxConn{s: s, aid: n.aid, conn: 3, offered: n.offered, out: make(chan []byte, 256)}
	s.track(next)
	selectAgain(next, 1)
	next.mu.Lock()
	defer next.mu.Unlock()
	next.stopTickLocked()
	if next.act == nil || next.act.mapKey != "tower" || next.act.climb != nil || n.act != nil {
		t.Fatal("takeover did not reset to camp")
	}
	checkTowerClock(t, next, 0)
}
