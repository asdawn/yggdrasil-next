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
