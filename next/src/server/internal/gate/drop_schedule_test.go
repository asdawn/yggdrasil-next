package gate

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/sim"
	"reliquia/server/internal/wire"
)

func TestGroundListProjection(t *testing.T) {
	s := &NxServer{cap: new(sim.Capital), parties: newCityParties(), conns: map[uint64]*nxConn{}}
	n := dropClient(s, 24, 32, contract.SupportedCaps)
	a := n.act
	s.spawnGround(groundItem{MapKey: a.mapKey, Owner: a.cid, Tpl: 1001001, X: a.x, Y: a.y}, 0)
	expectPage := func(count byte) map[byte]wire.Field {
		t.Helper()
		n.sendGroundLocked()
		page := leapFrame(t, n, wire.MsgGroundList)
		if got, ok := u8(page[3]); !ok || got != count {
			t.Fatal("count", got, count)
		}
		n.sendGroundLocked()
		if len(n.out) != 0 {
			t.Fatal("unchanged page sent again")
		}
		return page
	}
	expectPage(1)
	it := &s.ground[0]
	it.Grade = 2
	if grade, ok := u8(expectPage(1)[32]); !ok || grade != 2 {
		t.Fatal("grade", grade)
	}
	it.Plus = 9
	if plus, ok := u8(expectPage(1)[48]); !ok || plus != 9 {
		t.Fatal("plus", plus)
	}
	a.scene++
	if scene, ok := wire.U32(expectPage(1)[1]); !ok || scene != a.scene {
		t.Fatal("scene", scene)
	}
	it.X++
	if row, _ := wire.Str(expectPage(1)[4]); row != "1,1,1001001,25,32" {
		t.Fatal("position", row)
	}
	it.Rev++
	if row, _ := wire.Str(expectPage(1)[4]); row != "1,2,1001001,25,32" {
		t.Fatal("rev", row)
	}
	a.climb = &towerRun{}
	expectPage(0)
	a.climb = nil
	expectPage(1)
	it.Until = 0
	expectPage(0)
}

func TestGroundListOverflow(t *testing.T) {
	s := &NxServer{cap: new(sim.Capital), parties: newCityParties(), conns: map[uint64]*nxConn{}}
	n := dropClient(s, 24, 32, contract.SupportedCaps)
	coin := groundItem{MapKey: "grassland", Owner: n.act.cid, X: 24, Y: 32, Coin: 100}
	for range 256 {
		s.spawnGround(coin, 0)
	}
	s.spawnGround(groundItem{MapKey: "grassland", Owner: n.act.cid, X: 25, Y: 32, Tpl: 2100001}, 0)
	// An item past the scratch buffer must still displace the last coin,
	// even when every coin is closer. A subsequent amount change matters.
	for i, amount := range []string{"1,1,0,24,32,100", "1,1,0,24,32,101"} {
		s.ground[0].Coin = int64(100 + i)
		n.sendGroundLocked()
		page := leapFrame(t, n, wire.MsgGroundList)
		first, _ := wire.Str(page[4])
		last, _ := wire.Str(page[15])
		if count, _ := u8(page[3]); count != 12 || first != amount || last != "257,1,2100001,25,32" {
			t.Fatal(count, first, last)
		}
		n.sendGroundLocked()
		if len(n.out) != 0 {
			t.Fatal("unchanged overflow sent again")
		}
	}
}

func TestGroundListMultipleOverflows(t *testing.T) {
	s := &NxServer{cap: new(sim.Capital), parties: newCityParties(), conns: map[uint64]*nxConn{}}
	n := dropClient(s, 24, 32, contract.SupportedCaps)
	drop := groundItem{MapKey: "grassland", Owner: n.act.cid, X: 24, Y: 32}
	coins := drop
	coins.Coin = 50
	for range groundPageRows {
		s.spawnGround(coins, 0)
	}
	// The first two full buffers contain exactly twelve in reach.
	// A late thirteenth switches both sorting and kind reservation.
	far := drop
	far.X, far.Tpl = 27, 1001001
	for range 2 * len(groundOverflow{}) {
		s.spawnGround(far, 0)
	}
	drop.X, drop.Tpl = 25, 2100001
	shared := s.spawnGround(drop, -partyFreeTicks)
	check := func(want ...groundItem) {
		t.Helper()
		n.sendGroundLocked()
		leapFrame(t, n, wire.MsgGroundList)
		page := n.act.lastGround
		if page == nil || page.count != groundPageRows {
			t.Fatal("expected a full page", page)
		}
		count := groundPageRows - len(want)
		for i, row := range page.rows[:count] {
			if row.ID != int64(i+1) || row.Coin != coins.Coin {
				t.Fatal("changed coin order", i, row)
			}
		}
		for i, item := range want {
			if row := page.rows[count+i]; row.ID != item.ID || row.Grade != item.Grade {
				t.Fatal("missing representative", i, row, item)
			}
		}
		n.sendGroundLocked()
		if len(n.out) != 0 {
			t.Fatal("unchanged page repeated")
		}
	}
	check(shared)
	for range 2 * len(groundOverflow{}) {
		s.spawnGround(coins, 0)
	}
	private := s.spawnGround(drop, 0)
	check(private)
	drop.Grade = 2
	other := s.spawnGround(drop, 0)
	check(private, other)
}

func BenchmarkGroundRefresh(b *testing.B) {
	for name, count := range map[string]int{"full": groundPageRows, "crowded": 4 * groundPageRows} {
		b.Run(name, func(b *testing.B) {
			s := &NxServer{cap: new(sim.Capital), parties: newCityParties(), conns: map[uint64]*nxConn{}}
			n := dropClient(s, 24, 32, contract.SupportedCaps)
			for i := 0; i < count; i++ {
				s.spawnGround(groundItem{MapKey: "grassland", Owner: n.act.cid, Tpl: 1001001 + i%9, X: 24 + i%3, Y: 32 + i%2}, -int64(i*11))
			}
			n.sendGroundLocked()
			if len(n.out) != 1 {
				b.Fatal("missing initial page")
			}
			<-n.out
			b.ReportAllocs()
			for b.Loop() {
				n.sendGroundLocked()
			}
			if len(n.out) != 0 {
				b.Fatal("unchanged page sent again")
			}
		})
	}
}

func TestGroundListDeadline(t *testing.T) {
	s := &NxServer{cap: new(sim.Capital), parties: newCityParties(), conns: map[uint64]*nxConn{}}
	n := dropClient(s, 24, 32, contract.BitFieldUI)
	n.step()
	if n.act.groundCheck != 4 || len(n.out) != 0 {
		t.Fatal("wrong initial poll")
	}
	s.spawnGround(groundItem{MapKey: "grassland", X: 24, Y: 32, Tpl: 1001001, Owner: n.act.cid}, 0)
	n.step()
	if len(n.out) != 0 {
		t.Fatal("duplicate poll in one tick")
	}
	// An explicit refresh, such as a successful pickup, bypasses the timer.
	n.sendGroundLocked()
	if len(n.out) != 1 {
		t.Fatal("explicit refresh blocked")
	}
	<-n.out
	n.act.resetFieldMotion()
	if n.act.groundCheck != 0 || n.act.lastGround != nil {
		t.Fatal("previous map delayed the new list")
	}
}

// The per-connection ticker can miss scheduling boundaries. Run the real
// 20 Hz world clock and deliberately skip each multiple of four.
func TestGroundListSkippedTicks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &NxServer{cap: sim.Start(), parties: newCityParties(), conns: map[uint64]*nxConn{}}
		defer s.cap.Stop()
		synctest.Wait()
		owner := dropClient(s, 24, 32, contract.BitFieldUI)
		peer := dropClient(s, 24, 32, contract.BitFieldUI)
		other := dropClient(s, 24, 32, contract.BitFieldUI)
		legacy := dropClient(s, 24, 32, contract.BitItems)
		item := groundItem{MapKey: "grassland", X: 24, Y: 32, Tpl: 1001001}
		item.protect(&huntClaim{owner: owner.act.cid, party: []int64{peer.act.cid}})
		s.spawnGround(item, 0)
		type notice struct {
			tick     uint64
			priority byte
		}
		seen := map[*nxConn][]notice{}
		for tick := uint64(1); tick <= 1201; tick += 4 {
			time.Sleep(time.Duration(tick-s.cap.Tick()) * time.Second / contract.TickHz)
			synctest.Wait()
			if s.cap.Tick() != tick {
				t.Fatal("clock", tick, s.cap.Tick())
			}
			for _, c := range s.conns {
				c.step()
				c.step()
				for len(c.out) > 0 {
					row := leapFrame(t, c, wire.MsgGroundList)
					count, ok := u8(row[3])
					priority, has := u8(row[16])
					if !ok || count > 1 || has != (count == 1) {
						t.Fatal("bad list", count, priority)
					}
					seen[c] = append(seen[c], notice{tick, priority})
				}
			}
		}
		t.Logf("owner %v, party %v, other %v", seen[owner], seen[peer], seen[other])
		for c, want := range map[*nxConn][]notice{
			owner:  {{1, 1}, {201, 3}, {1201, 0}},
			peer:   {{101, 2}, {201, 3}, {1201, 0}},
			other:  {{201, 3}, {1201, 0}},
			legacy: nil,
		} {
			if !slices.Equal(seen[c], want) {
				t.Errorf("cid %d got %v, expected %v", c.act.cid, seen[c], want)
			}
		}
	})
}
