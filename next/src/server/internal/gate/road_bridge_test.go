package gate

import (
	"testing"

	"reliquia/server/internal/sim/road"
	"reliquia/server/internal/wire"
)

func TestRoadFrameBudget(t *testing.T) {
	var room road.Session
	for i := 1; i <= 3; i++ {
		if !room.Join(1000000000+i, i, false) {
			t.Fatal(i)
		}
	}
	var events []road.Event
	for i := 0; i < 10; i++ {
		events = append(events, road.Event{Kind: "guard_miss", ID: 1000000000 + i, Value: 1280})
	}
	state := room.Snapshot()
	state.Tick = 999999
	body, err := roadBody(1, 1, state, events)
	if err != nil || len(body) > wire.MaxBody {
		t.Fatal(len(body), err)
	}
	fs, err := wire.Parse(body)
	if err != nil || len(fs) != 4+3+5+len(events) {
		t.Fatal(len(fs), err)
	}
	t.Log("three-player snapshot with ten events", len(body), "bytes")
}

// Client cadence cannot advance the room. An idle world update publishes one
// shared tick, even when both clients submit several inputs in one interval.
func TestRoadWorldClock(t *testing.T) {
	s := &NxServer{parties: newCityParties()}
	r := &roadRoom{members: map[*nxConn]int{}}
	s.roads = map[uint32]*roadRoom{42: r}
	for i := 1; i <= 2; i++ {
		n := &nxConn{s: s, roadID: 42, act: &actor{cid: int64(i), scene: uint32(i)}, out: make(chan []byte, 4)}
		r.members[n] = i
		r.session.Join(i, 1, false)
		for seq := uint32(1); seq <= 4; seq++ {
			r.session.Enqueue(i, seq, 0, road.Input{Held: true})
		}
		n.step()
	}
	if r.session.Snapshot().Tick != 0 {
		t.Fatal("connection advanced clock")
	}
	s.stepRoads()
	if x := r.session.Snapshot(); x.Tick != 1 || x.Bull != 218 {
		t.Fatal(x)
	}
	for n := range r.members {
		if len(n.out) != 1 {
			t.Fatal("view count", len(n.out))
		}
		f, _, err := wire.Decode(<-n.out)
		if err != nil || f.ID != wire.MsgRoadView {
			t.Fatal(err, f.ID)
		}
		n.leaveRoadLocked(false)
	}
	if len(s.roads) != 0 {
		t.Fatal("empty room retained")
	}
}
