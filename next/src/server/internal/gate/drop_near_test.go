package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/sim"
	"reliquia/server/internal/wire"
)

func dropClient(s *NxServer, x, y int, caps uint32) *nxConn {
	id := len(s.conns) + 1
	a := &actor{cid: int64(id), scene: uint32(id), mapKey: "grassland", x: x, y: y}
	c := &nxConn{act: a, s: s, offered: caps, conn: uint64(id), out: make(chan []byte, 256)}
	s.track(c)
	return c
}

func TestDropNoticeDistance(t *testing.T) {
	s := &NxServer{cap: new(sim.Capital), parties: newCityParties(), conns: map[uint64]*nxConn{}}
	near := dropClient(s, 34, 42, contract.SupportedCaps)
	far := dropClient(s, 35, 32, contract.SupportedCaps)
	legacy := dropClient(s, 216, 32, contract.SupportedCaps&^contract.BitFieldUI)
	owner := dropClient(s, 220, 32, contract.SupportedCaps)
	away := dropClient(s, 24, 32, contract.SupportedCaps)
	away.act.mapKey = "tower"
	tower := dropClient(s, 24, 32, contract.SupportedCaps)
	tower.act.climb = &towerRun{}
	private := dropClient(s, 24, 32, contract.SupportedCaps)
	private.roadID = 1
	it := s.spawnGround(groundItem{MapKey: "grassland", X: 24, Y: 32, Tpl: 1001001, Grade: 1, Owner: owner.act.cid}, 0)
	s.pushDrops([]groundItem{it})
	for c, want := range map[*nxConn]byte{near: 4, legacy: 4, owner: 1} {
		if len(c.out) != 1 {
			t.Fatal("missing drop", c.conn)
		}
		frame := leapFrame(t, c, wire.MsgDrop)
		if id, ok := qOf(frame, 7); !ok || id != it.ID {
			t.Fatal("wrong drop", id)
		}
		if pri, ok := u8(frame[15]); !ok || pri != want {
			t.Fatal("wrong rights", pri)
		}
	}
	for _, c := range []*nxConn{far, away, tower, private} {
		if len(c.out) != 0 {
			t.Errorf("irrelevant item sent to %d", c.conn)
		}
	}
	if len(far.out) != 0 {
		return
	}
	// Entering range before the protection expires cannot expose a row.
	far.act.x = 34
	far.sendGroundLocked()
	if len(far.out) != 0 {
		t.Fatal("early public item")
	}
	s.ground[0].Land = -partyFreeTicks
	s.ground[0].Until = groundLifeTick - partyFreeTicks
	far.sendGroundLocked()
	if len(far.out) != 1 {
		t.Fatal("no list on approach")
	}
	page := leapFrame(t, far, wire.MsgGroundList)
	if pri, _ := u8(page[16]); pri != 3 {
		t.Fatal("not public", pri)
	}
	far.act.x = 35
	far.sendGroundLocked()
	if len(far.out) != 1 {
		t.Fatal("missing clear")
	}
	if count, _ := u8(leapFrame(t, far, wire.MsgGroundList)[3]); count != 0 {
		t.Fatal("stale ground row")
	}
}

// A burst stress test. Count actual framed bytes queued, without a TCP
// writer draining the queues. The count does not estimate live drop rates.
func TestDropNoticeTraffic(t *testing.T) {
	s := &NxServer{cap: new(sim.Capital), parties: newCityParties(), conns: map[uint64]*nxConn{}}
	const groups, players, items = 16, 6, 16
	var drops []groundItem
	for i := 0; i < groups; i++ {
		x := 24 + 24*i
		for j := 0; j < players; j++ {
			dropClient(s, x+j, 32, contract.SupportedCaps)
		}
		for j := 0; j < items; j++ {
			drops = append(drops, s.spawnGround(groundItem{MapKey: "grassland", X: x, Y: 32, Tpl: 2100001, Owner: int64(i*players + 1)}, 0))
		}
	}
	for i := 0; i < len(drops); i += 4 {
		s.pushDrops(drops[i : i+4])
	}
	var total, size, peak int
	for _, c := range s.conns {
		peak = max(peak, len(c.out))
		total += len(c.out)
		for len(c.out) > 0 {
			size += len(<-c.out)
		}
	}
	t.Logf("clients %d, items %d, queued frames %d, bytes %d, peak %d", len(s.conns), len(drops), total, size, peak)
	if total != groups*items*players || peak != items {
		t.Fatal("unexpected distant notifications")
	}
}
