package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/sim/road"
	"reliquia/server/internal/wire"
)

func TestTechniqueWire(t *testing.T) {
	r := &roadRoom{members: map[*nxConn]int{}}
	s := &NxServer{roads: map[uint32]*roadRoom{7: r}}
	n := &nxConn{s: s, offered: contract.BitRoad, roadID: 7, act: &actor{cid: 8, scene: 12}}
	r.members[n] = 8
	r.session.Join(8, 1, false)
	press := func(keys, action byte) {
		var b wire.Builder
		b.U32(1, 12)
		b.U32(2, 7)
		b.U32(3, 1)
		b.U32(4, uint32(r.session.Snapshot().Tick))
		b.U8(5, keys)
		b.U8(6, action)
		body, _ := b.Bytes()
		n.handleRoadInput(body)
		r.session.Tick()
	}
	press(0, 1)
	n.offered |= contract.BitTechnique
	press(64, 1)
	press(32, 1)
	press(0, 2)
	if r.session.Snapshot().Players[0].TechCD != 0 {
		t.Fatal("unnegotiated or conflicting press accepted")
	}
	press(0, 1)
	v := r.session.Snapshot()
	if v.Players[0].Cover != 12 {
		t.Fatal("press rejected")
	}
	for _, enabled := range []bool{false, true} {
		body, err := encodeRoad(12, 7, v, nil, enabled)
		if err != nil {
			t.Fatal(err)
		}
		fs, err := wire.Parse(body)
		raw, ok := wire.FieldMap(fs)[15]
		row, _ := wire.Str(raw)
		if err != nil || ok != enabled || enabled && row != "0,120,12" {
			t.Fatal("projection", enabled, row, err)
		}
	}
}

func TestTechniqueBudget(t *testing.T) {
	var room road.Session
	room.EnterWell()
	var events []road.Event
	for i := 1; i <= 3; i++ {
		room.Join(1000000000+i, i, false)
		for range 4 {
			events = append(events, road.Event{Kind: "protect", ID: 1000000000 + i, Value: 1000000003})
		}
	}
	v := room.Snapshot()
	v.Tick = 999999
	b, err := encodeRoad(1, 1, v, events, true)
	if err != nil || len(b) > wire.MaxBody {
		t.Fatal("snapshot budget", len(b), err)
	}
}
