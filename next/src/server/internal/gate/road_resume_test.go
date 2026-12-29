package gate

import (
	"reliquia/server/internal/sim/road"
	"testing"
)

func TestSeatExpiry(t *testing.T) {
	s := &NxServer{roadClock: 500}
	r := &roadRoom{held: map[int]uint64{7: 1700}, members: map[*nxConn]int{}}
	s.roads = map[uint32]*roadRoom{5: r}
	r.session.Join(7, 3, false)
	r.session.Enqueue(7, 9, 0, road.Input{Held: true})
	r.session.Tick()
	if !r.session.Suspend(7) {
		t.Fatal("suspend")
	}
	for i := 0; i < 1199; i++ {
		s.stepRoads()
	}
	if x := r.session.Snapshot(); s.roadClock != 1699 || !r.seated(7) || x.Tick != 1 || x.Players[0].Charge != 0 {
		t.Fatal("lost seat", x)
	}
	s.stepRoads()
	if len(s.roads) != 0 || r.seated(7) {
		t.Fatal("expired seat retained")
	}
}

func TestPartyKeepsPlaying(t *testing.T) {
	var room road.Session
	room.Join(1, 1, false)
	room.Join(2, 3, false)
	room.Enqueue(2, 72, 0, road.Input{Held: true})
	room.Tick()
	room.Enqueue(2, 73, 1, road.Input{Special: true})
	room.Suspend(2)
	room.Enqueue(1, 1, 1, road.Input{Held: true})
	room.Tick()
	x := room.Snapshot()
	if x.Bull != 229 || x.Players[1].Shots != 0 || x.Players[1].Charge != 0 {
		t.Fatal(x)
	}
	if !room.Enqueue(2, 1, 2, road.Input{Held: true}) {
		t.Fatal("new controller sequence")
	}
}
