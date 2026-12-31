package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
)

func TestCampRestRateAndInterruptions(t *testing.T) {
	_, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.x, a.hp, a.maxHP, a.mp, a.maxMP = 8, 10, 501, 0, 120
	a.pots.HPUntil, a.pots.MPUntil = 200, 210
	n.savePlace()
	for _, tick := range []int{1, 99, 100, 119} {
		if n.stepRest(tick, false) {
			t.Fatalf("early pulse at %d", tick)
		}
	}
	if !n.stepRest(120, false) || n.stepRest(120, false) || n.stepRest(139, false) || a.hp != 35 || a.mp != 3 {
		t.Fatalf("first hp/mp %d/%d", a.hp, a.mp)
	}
	if !n.stepRest(140, false) || !n.stepRest(400, false) || a.hp != 85 || a.mp != 9 {
		t.Fatalf("missed ticks paid back %d/%d", a.hp, a.mp)
	}
	if hp, _, _, _, err := db.Trail(a.cid); err != nil || hp != a.hp || a.pots.HPUntil != 200 || a.pots.MPUntil != 210 {
		t.Fatal(hp, a.pots, err)
	}
	if n.stepRest(420, true) || n.stepRest(440, false) || n.stepRest(539, false) || !n.stepRest(540, false) {
		t.Fatal("walking failed to restart rest")
	}
	n.hurt(2)
	if a.restReady != 0 || n.stepRest(600, false) {
		t.Fatal("kept rest across a hit")
	}
	a.resetFieldMotion()
	if a.restReady != 0 || n.stepRest(720, false) {
		t.Fatal("kept rest across a transfer")
	}
	a.hp, a.mp = a.maxHP-1, a.maxMP-1
	if !n.stepRest(820, false) || a.hp != a.maxHP || a.mp != a.maxMP || a.restReady != 0 || n.stepRest(840, false) {
		t.Fatal("overheal or timer runs at full")
	}
	a.mp = 0
	if n.stepRest(860, false) || !n.stepRest(960, false) || a.mp != max(1, a.maxMP*3/100) {
		t.Fatal("mana-only rest", a.mp)
	}
}

func TestCampRestEligibility(t *testing.T) {
	_, _, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.maxMP = 120
	for _, tc := range []struct {
		key string
		x   int
		ok  bool
	}{
		{"royalia", 48, true}, {"sylvan", 48, true}, {"arcana", 48, true},
		{"grassland", 13, true}, {"grassland", 14, false}, {"grassland", dataspec.EastCamp, true},
		{"grassland", dataspec.FieldWidth + 8, true}, {"grassland", 24, false}, {"tower", 48, true}, {"tower", 23, false},
	} {
		a.x, a.mapKey, a.zoneKey = tc.x, tc.key, zoneAt(tc.key, tc.x, 32)
		a.mp, a.restReady = 0, 100
		if n.stepRest(100, false) != tc.ok || (!tc.ok && a.restReady != 0) {
			t.Fatalf("zone %s x %d ready %d", a.zoneKey, a.x, a.restReady)
		}
	}
	a.x, a.mapKey, a.zoneKey = 8, "grassland", "grassland.farm"
	for name, block := range map[string]func(*actor){
		"dead":     func(a *actor) { a.hp = 0 },
		"climb":    func(a *actor) { a.climb = &towerRun{} },
		"maze":     func(a *actor) { a.maze.ID = 1 },
		"casting":  func(a *actor) { a.casting = true },
		"pending":  func(a *actor) { a.segs = []pendSeg{{}} },
		"burning":  func(a *actor) { a.embers = []ember{{}} },
		"recovery": func(a *actor) { a.busyUntil = 105 },
		"road":     func(a *actor) { n.roadID = 1 },
		"legacy":   func(a *actor) { n.offered &^= contract.BitCombat },
		"stale":    func(a *actor) { n.conn = 99 },
	} {
		player := *a
		n.act = &player
		player.mp, player.restReady = 0, 100
		block(n.act)
		if n.stepRest(100, false) || player.mp != 0 || player.restReady != 0 {
			t.Error(name)
		}
		n.roadID, n.offered, n.conn = 0, contract.SupportedCaps, 1
	}
}

func TestCampRestDoesNotSpendOrRefreshDoses(t *testing.T) {
	_, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.x, a.level = 8, 1
	for range 2 {
		if _, err := db.GiveDrop(a.cid, potHP, 1, 0, 0); err != nil {
			t.Fatal(err)
		}
	}
	n.writeSnapshot()
	a.hp, a.mp, a.restReady = 1, a.maxMP, 100
	rows, err := db.Holdings(a.cid)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range rows {
		if h.Tpl != potHP {
			continue
		}
		drinkHeld(t, n, h, 1, h.Rev)
		if a.hp != 133 || a.pots.HPUntil != 100 {
			t.Fatal("first dose", a.hp, a.pots)
		}
		for now := 100; now <= 280; now += 20 {
			n.stepRest(now, false)
		}
		if a.hp != a.maxHP || a.pots.HPUntil != 100 {
			t.Fatal("rest changed dose cooldown", a.hp, a.pots)
		}
		a.pots.HPUntil = 0
		last, ok := n.holding(h.IID)
		if !ok || last.Qty != 1 {
			t.Fatal("rest spent a dose")
		}
		drinkHeld(t, n, last, 1, last.Rev)
		if cur, ok := n.holding(h.IID); !ok || cur.Rev != last.Rev || a.pots.HPUntil != 0 {
			t.Fatal("full health spent a dose")
		}
		return
	}
	t.Fatal("missing life potions")
}

func TestCampRestFailedSave(t *testing.T) {
	_, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.x, a.hp, a.mp, a.maxMP, a.restReady = 8, 1, 0, 120, 100
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if n.stepRest(100, false) || a.hp != 1 || a.mp != 0 || a.restReady != 120 {
		t.Fatalf("partial rest hp=%d mp=%d deadline=%d", a.hp, a.mp, a.restReady)
	}
}
