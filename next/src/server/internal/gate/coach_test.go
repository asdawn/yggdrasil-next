package gate

import (
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/wire"
	"testing"
)

func TestCoachAndPublicDelphi(t *testing.T) {
	_, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	for id := 13; id <= len(coachMaps)+len(trainingStops); id++ {
		to, ok := coachStop(uint32(id))
		if !ok || !campAt(to.toMap, to.toX, to.toY) || !n.s.walkable(to.toMap, to.toX, to.toY) || !night.OpenHunt(zoneAt(to.toMap, to.toX, to.toY)) {
			t.Fatalf("training stop %d: %+v", id, to)
		}
	}
	for _, city := range coachMaps[:3] {
		if !n.s.walkable(city, 48, 24) {
			var open [][2]int
			for y := 20; y < 36; y++ {
				for x := 42; x <= 55; x++ {
					if n.s.walkable(city, x, y) {
						open = append(open, [2]int{x, y})
					}
				}
			}
			t.Fatal("coach inaccessible", city, open)
		}
		for _, to := range coachMaps {
			if to != city && coachFare(city, to) <= 0 {
				t.Fatal(city, to)
			}
		}
	}
	if _, _, err := db.GrantCoin(a.cid, 1000); err != nil {
		t.Fatal(err)
	}
	n.loadPurse(a.cid)
	balance := a.coins
	a.mapKey, a.zoneKey, a.x, a.y = "royalia", "royalia.center", 48, 24
	r := itemRequest{dstSlot: 10, q16: a.walletRev, q22: coachFare("royalia", "tower")}
	refuse := func(bad itemRequest) {
		n.rideCoach(bad)
		leapFrame(t, n, wire.MsgReject)
		n.loadPurse(a.cid)
		if a.coins != balance {
			t.Fatal("unexpected debit")
		}
	}
	bad := r
	bad.q22--
	refuse(bad)
	bad = r
	bad.q16--
	refuse(bad)
	a.x = 40
	refuse(r)
	a.x = 48
	n.rideCoach(r)
	leapFrame(t, n, wire.MsgEnd)
	balance -= r.q22
	refuse(r)
	if a.zoneKey != "tower.ruins" || !night.OpenHunt(a.zoneKey) || !campAt(a.mapKey, a.x, a.y) || campAt("tower", 20, 27) {
		t.Fatal("unsafe stop or hunt closed", a.zoneKey)
	}
	count, elites := 0, 0
	for _, m := range n.s.mobs {
		if m.Zone != a.zoneKey {
			continue
		}
		if campAt(a.mapKey, m.X, m.Y) {
			t.Fatal("monster in camp")
		}
		count++
		if m.Elite {
			elites++
		}
	}
	if count != 30 || elites != 4 {
		t.Fatal(count, elites)
	}
}
