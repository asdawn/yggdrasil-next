package gate

import (
	"runtime"
	"testing"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/wire"
)

func TestTakeoverInFlightPlace(t *testing.T) {
	for _, tc := range []string{"camp", "travel", "well"} {
		t.Run(tc, func(t *testing.T) {
			s, db, players := mazeFixture(t)
			old := players[0]
			a := old.act
			a.level, a.hp = 1, 50
			old.writeSnapshot()
			if err := db.SavePlace(a.cid, a.mapKey, a.x, a.y, a.board, a.hp); err != nil {
				t.Fatal(err)
			}
			next := &nxConn{s: s, aid: old.aid, conn: 3, offered: old.offered, out: make(chan []byte, 256)}
			if tc == "well" {
				next.offered &^= contract.BitWell
			}
			s.track(next)
			var req wire.Builder
			req.Q(2, 0)
			req.Q(4, a.cid)
			req.U8(6, 1)
			body, err := req.Bytes()
			if err != nil {
				t.Fatal(err)
			}

			// Takeover begins while the previous controller still has a hit or
			// a map transition to finish. Both normally run under its mutex.
			old.mu.Lock()
			done := make(chan bool, 1)
			go func() { done <- next.selectPlayer(body) }()
			deadline := time.Now().Add(2 * time.Second)
			for s.presenceMu.TryLock() {
				s.presenceMu.Unlock()
				if time.Now().After(deadline) {
					old.mu.Unlock()
					t.Fatal("takeover did not start")
				}
				runtime.Gosched()
			}
			if id := s.dir.ActiveConn(old.aid, a.cid); id != old.conn {
				t.Errorf("transferred control before previous action finished: %d", id)
			}
			want := gateLink{"grassland", 8, 32}
			switch tc {
			case "camp":
				old.hurt(5000)
			case "well":
				old.travel(want)
				old.enterRoad(false, true, false)
			case "travel":
				want = gateLink{"royalia", 48, 52}
				old.travel(want)
			}
			old.mu.Unlock()

			if !<-done {
				t.Fatal("handoff failed")
			}
			next.mu.Lock()
			defer next.mu.Unlock()
			next.stopTickLocked()
			if tc == "well" {
				if old.act != a || old.roadID == 0 || next.act != nil || s.dir.ActiveConn(old.aid, a.cid) != old.conn {
					t.Fatal("incompatible client took an active well seat")
				}
				return
			}
			if old.act != nil || next.act == nil {
				t.Fatal("wrong controller")
			}
			p, err := db.Person(a.cid)
			if err != nil {
				t.Fatal(err)
			}
			durable := gateLink{p.MapKey, p.X, p.Y}
			fresh := gateLink{next.act.mapKey, next.act.x, next.act.y}
			t.Logf("persisted %v, selected %v", durable, fresh)
			if durable != want || fresh != want || next.act.hp != a.hp {
				t.Fatal("stale handoff", want, a.hp, next.act.hp)
			}
		})
	}
}
