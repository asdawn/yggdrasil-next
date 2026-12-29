package gate

import (
	"reliquia/server/internal/contract"
	"reliquia/server/internal/wire"
	"testing"
)

func TestMapAudienceTransitions(t *testing.T) {
	s, _, p := mazeFixture(t)
	source, old := p[0], p[1]
	source.noteLocked()
	old.noteLocked()
	a := source.act
	next := dropClient(s, a.x, a.y, contract.SupportedCaps)
	next.act.mapKey = "cave"
	next.noteLocked()
	read := func(c *nxConn, kind byte) {
		t.Helper()
		fields := leapFrame(t, c, wire.MsgEntity)
		who, _ := qOf(fields, 16)
		if got, ok := u8(fields[8]); !ok || got != kind || who != a.cid {
			t.Fatal("entity", got, who)
		}
	}
	clear := func() {
		t.Helper()
		if len(source.out)+len(old.out)+len(next.out) != 0 {
			t.Fatal("unexpected broadcast", len(source.out), len(old.out), len(next.out))
		}
	}
	s.fan(source)
	read(old, 1)
	clear()
	a.mapKey = "cave"
	source.noteLocked()
	s.fan(source)
	read(old, 0)
	read(next, 1)
	clear()
	source.roadID = 3
	source.noteLocked()
	s.fan(source)
	read(next, 0)
	clear()
	// A maze can close between placements of drops from the same kill.
	// Keep both destinations in the delivery set and recheck individual rows.
	var drops []groundItem
	for _, n := range []*nxConn{old, next} {
		drops = append(drops, s.spawnGround(groundItem{MapKey: n.act.mapKey, Owner: n.act.cid, Tpl: 1001001, X: a.x, Y: a.y}, 0))
	}
	s.pushDrops(drops)
	for i, n := range []*nxConn{old, next} {
		if id, _ := qOf(leapFrame(t, n, wire.MsgDrop), 7); id != drops[i].ID {
			t.Fatal("cross-map drop", i, id)
		}
	}
	clear()
	source.roadID = 0
	source.noteLocked()
	s.fan(source)
	read(next, 1)
	clear()
	a.mapKey = "tower"
	a.changeFloor(1)
	source.noteLocked()
	s.fan(source)
	read(next, 0)
	clear()
	next.act.mapKey = "tower"
	next.noteLocked()
	s.fan(next)
	clear()
	a.changeFloor(0)
	source.noteLocked()
	s.fan(next)
	if cid, _ := qOf(leapFrame(t, source, wire.MsgEntity), 16); cid != next.act.cid {
		t.Fatal("tower return", cid)
	}
	clear()
}

func TestMapAudienceExactFloors(t *testing.T) {
	s, _, p := mazeFixture(t)
	source := p[0]
	for i := 0; i < 80; i++ {
		dropClient(s, 24, 32, contract.SupportedCaps)
	}
	for id, c := range s.conns {
		c.act.mapKey = "maze0_1_1"
		if id%2 == 0 {
			c.act.mapKey = "maze0_1_2"
		}
		c.noteLocked()
	}
	s.fan(source)
	sent := 0
	for _, c := range s.conns {
		if c == source || c.act.mapKey != source.act.mapKey {
			if len(c.out) != 0 {
				t.Fatal("wrong audience", c.conn)
			}
			continue
		}
		if len(c.out) != 1 {
			t.Fatal("same floor peer missing", c.conn)
		}
		sent++
	}
	if sent != 40 {
		t.Fatal(sent)
	}
}

func BenchmarkMapAudience(b *testing.B) {
	s := &NxServer{conns: map[uint64]*nxConn{}}
	for i := 0; i < 500; i++ {
		n := dropClient(s, 24, 32, contract.SupportedCaps)
		if i >= 25 {
			n.act.mapKey = "sands"
		}
		n.publishMap()
	}
	n := s.conns[1]
	b.ReportAllocs()
	for b.Loop() {
		n.publishMap()
		var local [32]*nxConn
		if len(s.mapAudience(local[:0], n, "grassland")) != 24 {
			b.Fatal("missing audience")
		}
	}
}
