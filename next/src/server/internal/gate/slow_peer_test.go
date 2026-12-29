package gate

import (
	"io"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/sim"
	"reliquia/server/internal/wire"
)

// An expired write can leave a prefix of a frame in a TCP stream.
func TestPartialFrameClosesConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server, peer := net.Pipe()
		defer server.Close()
		defer peer.Close()
		n := &nxConn{c: server}
		stop := n.startWriter()
		defer stop()
		go n.send(wire.MsgPong, []byte{1, 2})
		if _, err := io.ReadFull(peer, make([]byte, wire.HeadLen)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(3 * time.Second)
		synctest.Wait()
		_ = peer.SetReadDeadline(time.Now().Add(time.Second))
		if _, err := peer.Read(make([]byte, 1)); err != io.EOF {
			t.Fatalf("partial frame must end in EOF, got %v", err)
		}
	})
}

func TestSlowPeerKeepsMobTarget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server, peer := net.Pipe()
		defer server.Close()
		defer peer.Close()
		const farm = "grassland.farm"
		a := &actor{cid: 1, mapKey: "grassland", zoneKey: farm, x: 23, y: 32, hp: 100, maxHP: 100}
		n := &nxConn{c: server, act: a}
		s := &NxServer{cap: new(sim.Capital), conns: map[uint64]*nxConn{1: n},
			mobs:       []night.MobActor{{Zone: farm, Kind: 'M', X: 24, Y: 32, HP: 10, Max: 10, Wind: 5}},
			windTarget: map[int]int64{0: 1}}
		stop := n.startWriter()
		defer stop()
		go n.send(wire.MsgPong, nil)
		synctest.Wait()
		start := time.Now()
		s.stepMobs()
		if time.Since(start) != 0 || s.mobs[0].Wind != 4 || s.windTarget[0] != 1 {
			t.Fatalf("elapsed=%s wind=%d target=%d", time.Since(start), s.mobs[0].Wind, s.windTarget[0])
		}
	})
}

func TestMobViewZoneChanges(t *testing.T) {
	s := new(NxServer)
	s.primeMobs()
	const farm = "grassland.farm"
	a := &actor{mapKey: "grassland", zoneKey: farm}
	server, peer := net.Pipe()
	defer server.Close()
	defer peer.Close()
	go io.Copy(io.Discard, peer)
	n := &nxConn{s: s, act: a, c: server, offered: contract.BitMobView}
	n.sendMobViewLocked()
	s.freezeMobsLocked()
	n.sendMobViewLocked()
	if n.seq != 1 {
		t.Fatal("static view resent")
	}
	for i := range s.mobs {
		if s.mobs[i].Zone != farm {
			s.mobs[i].HP--
			break
		}
	}
	s.freezeMobsLocked()
	n.sendMobViewLocked()
	if n.seq != 1 {
		t.Error("unrelated zone resent farm")
	}
	a.mapKey, a.zoneKey = "royalia", "royalia.center"
	n.sendMobViewLocked()
	a.mapKey, a.zoneKey = "grassland", farm
	before := n.seq
	n.sendMobViewLocked()
	if n.seq != before+1 {
		t.Error("missing view after returning from town")
	}
	for i := range s.mobs {
		if s.mobs[i].Zone == farm {
			s.mobs[i].HP = 0
		}
	}
	before = n.seq
	s.freezeMobsLocked()
	n.sendMobViewLocked()
	s.freezeMobsLocked()
	n.sendMobViewLocked()
	if n.seq != before+1 || len(s.views[farm].rows) != 0 {
		t.Fatal("last death must send one empty view")
	}
}

func TestFullQueueDisconnectsSlowPeer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server, peer := net.Pipe()
		defer server.Close()
		defer peer.Close()
		n := &nxConn{c: server}
		stop := n.startWriter()
		defer stop()
		n.send(wire.MsgPong, nil)
		synctest.Wait() // One frame is in flight and the peer is not reading.
		start := time.Now()
		for i := 0; i <= cap(n.out); i++ {
			n.send(wire.MsgPong, nil)
		}
		synctest.Wait()
		if time.Since(start) != 0 {
			t.Fatal("queue stalled sender")
		}
		_ = peer.SetReadDeadline(time.Now().Add(time.Second))
		if _, err := peer.Read(make([]byte, 1)); err != io.EOF {
			t.Fatalf("queue overflow must close the stream, got %v", err)
		}
	})
}

func TestFieldAudienceTransitions(t *testing.T) {
	s := &NxServer{conns: map[uint64]*nxConn{}}
	n := &nxConn{conn: 1}
	s.conns[n.conn] = n
	check := func(want int) {
		t.Helper()
		if got := len(s.fieldAudience(nil)); got != want {
			t.Fatalf("got %d field candidates, want %d", got, want)
		}
	}
	check(1) // No published map yet. Inspect under the connection lock.
	n.publishMap()
	check(0) // Roster.
	for _, key := range []string{"royalia", "sylvan", "arcana"} {
		n.act = &actor{mapKey: key}
		n.publishMap()
		check(0)
	}
	n.act.mapKey = "grassland"
	n.publishMap()
	check(1)
	n.roadID = 1
	n.publishMap()
	check(0)
	n.roadID = 0
	n.act.mapKey = "tower"
	n.act.climb = &towerRun{}
	n.publishMap()
	check(0)
	n.act.climb = nil
	n.act.mapKey = "maze0_123_2"
	n.publishMap()
	check(1)
}

func TestFieldWindupAcrossMaps(t *testing.T) {
	s := &NxServer{cap: new(sim.Capital), conns: map[uint64]*nxConn{}, windTarget: map[int]int64{0: 1, 1: 2, 2: 3}}
	for _, key := range []string{"grassland", "greenmarch", "shadowmoor"} {
		s.mobs = append(s.mobs, night.MobActor{Zone: zoneAt(key, 24, 32), Kind: 'M', X: 24, Y: 32, HP: 10, Max: 10, Wind: 5})
	}
	// Identical local coordinates in different zones. The third mob has
	// no one left on its map. Cross the inline buffer boundary as well.
	for id := 1; id <= 32; id++ {
		key := "greenmarch"
		if id%2 == 1 {
			key = "grassland"
		}
		a := &actor{cid: int64(id), mapKey: key, zoneKey: zoneAt(key, 23, 32), x: 23, y: 32, hp: 100}
		s.track(&nxConn{conn: uint64(id), act: a})
	}
	s.stepMobs()
	if s.mobs[0].Wind != 4 || s.mobs[1].Wind != 4 || s.mobs[2].Wind != 0 || len(s.windTarget) != 2 {
		t.Fatal("bad target after grouping", s.windTarget)
	}
	n := s.conns[1]
	n.act.mapKey, n.act.zoneKey = "royalia", "royalia.center"
	n.publishMap()
	s.stepMobs()
	if s.mobs[0].Wind != 0 || s.mobs[1].Wind != 3 || len(s.windTarget) != 1 || s.windTarget[1] != 2 {
		t.Fatal("attack followed a transfer or changed victims", s.windTarget)
	}
}
