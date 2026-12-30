package gate

import (
	"bytes"
	"math/rand/v2"
	"testing"
	"testing/synctest"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/sim"
)

func TestGroundPollFollowsReturnedLoot(t *testing.T) {
	s := &NxServer{cap: new(sim.Capital), parties: newCityParties(), conns: map[uint64]*nxConn{}}
	n := dropClient(s, 24, 32, contract.SupportedCaps)
	e := &mazeEvent{MazeEvent: nxstore.MazeEvent{ID: 35, Plan: "12", Site: nxstore.DigSite{Map: "grassland", X: 24, Y: 32}}}
	it := s.spawnGround(groundItem{Owner: 1, MapKey: e.key(2), X: 4, Y: 6, Tpl: 1001001}, 0)
	poll := func(want ...byte) {
		t.Helper()
		n.refreshGroundLocked(groundPoll)
		expectGroundPages(t, n, want...)
	}
	poll()
	s.retire(e, 0)
	if _, ok := s.groundRev[e.key(2)]; ok {
		t.Fatal("retained a retired floor")
	}
	poll(1)
	poll()
	held, code := s.takeGround(it.ID, it.Rev+1, 1, 0, "grassland", 24, 32, 0)
	if code != 0 {
		t.Fatal("pickup", code)
	}
	s.spawnGround(groundItem{Owner: 1, MapKey: "sands", Tpl: 1001001}, 0)
	poll(0)
	s.spawnGround(held, held.Land)
	poll(1)
	if row := n.act.lastGround.rows[0]; row.ID != it.ID || row.Rev != it.Rev+1 {
		t.Fatal("lost returned drop after rollback", row)
	}
	n.act.x = 40
	poll(0)
	n.act.x = 24
	poll(1)
	s.spawnGround(groundItem{Owner: 2, Party: 77, MapKey: "grassland", X: 24, Y: 32, Tpl: 1001002}, -ownerOnlyTicks)
	poll()
	s.parties.who[1] = 77
	poll(2)
	delete(s.parties.who, 1)
	poll(1)
}

// Compare actual frames, including silence, with an unconditional rescan.
// A hidden drop or a row beyond the current page can become eligible on
// a skipped polling boundary even when the character does not move.
func TestGroundPollMatchesFullScan(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &NxServer{cap: sim.Start(), parties: newCityParties(), conns: map[uint64]*nxConn{}}
		defer s.cap.Stop()
		synctest.Wait()
		n := dropClient(s, 24, 32, contract.SupportedCaps)
		ref := &nxConn{act: &actor{cid: n.act.cid}, s: s, offered: n.offered, out: make(chan []byte, 1)}
		rng := rand.New(rand.NewPCG(19841, 933))
		keys := [...]string{"grassland", "wasteland", "sands"}
		add := func(now int64) {
			it := groundItem{Owner: int64(1 + rng.IntN(3)), Party: 7, MapKey: keys[rng.IntN(len(keys))], X: 24 + rng.IntN(8), Y: 32 + rng.IntN(4), Tpl: 1001001 + rng.IntN(9)}
			if rng.IntN(4) == 0 {
				it.Tpl, it.Coin = 0, 37
			}
			s.spawnGround(it, now-int64(rng.IntN(groundLifeTick)))
		}
		for range 900 {
			add(0)
		}
		for i := range 1024 {
			time.Sleep(time.Duration(1+rng.IntN(6)) * time.Second / contract.TickHz)
			synctest.Wait()
			now := int64(s.cap.Tick())
			s.sweepGround()
			if i%11 == 0 {
				for range 5 {
					add(now)
				}
			}
			if i%17 == 0 && len(s.ground) > 0 {
				it := s.ground[rng.IntN(len(s.ground))]
				held, code := s.takeGround(it.ID, it.Rev, it.Owner, 0, it.MapKey, it.X, it.Y, int(now))
				if code != 0 {
					t.Fatal(i, code)
				}
				if i%2 == 0 {
					s.spawnGround(held, held.Land)
				}
			}
			if i%41 == 0 {
				n.act.x = 24 + rng.IntN(15)
			}
			if i%73 == 0 {
				n.act.mapKey = keys[rng.IntN(len(keys))]
				n.act.scene++
			}
			if i%31 == 0 {
				s.parties.who[n.act.cid] ^= 7
			}
			if i%123 == 0 {
				n.act.climb = &towerRun{}
			} else {
				n.act.climb = nil
			}
			ref.act.x, ref.act.y, ref.act.scene, ref.act.mapKey, ref.act.climb = n.act.x, n.act.y, n.act.scene, n.act.mapKey, n.act.climb
			n.refreshGroundLocked(groundPoll)
			ref.sendGroundLocked()
			if len(n.out) != len(ref.out) {
				t.Fatalf("poll %d tick %d sent %d frames, expected %d", i, now, len(n.out), len(ref.out))
			}
			if len(n.out) > 0 && !bytes.Equal(<-n.out, <-ref.out) {
				t.Fatalf("poll %d tick %d changed a frame", i, now)
			}
		}
	})
}
