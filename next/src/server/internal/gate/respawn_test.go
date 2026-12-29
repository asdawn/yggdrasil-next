package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/sim"
	"reliquia/server/internal/wire"
)

func spawnFrame(t *testing.T, n *nxConn, id uint16) wire.Frame {
	t.Helper()
	if len(n.out) == 0 {
		t.Fatalf("missing frame %04x", id)
	}
	f, _, err := wire.Decode(<-n.out)
	if err != nil || f.ID != id {
		t.Fatalf("got %04x, want %04x, %v", f.ID, id, err)
	}
	return f
}

func requireSpawn(t *testing.T, n *nxConn, m night.MobActor, eid uint32, state byte, wait int) int {
	t.Helper()
	f := spawnFrame(t, n, wire.MsgRespawn)
	fields, err := wire.Parse(f.Body)
	if err != nil || len(fields) != 8 {
		t.Fatal(err, len(fields))
	}
	fs := wire.FieldMap(fields)
	scene, _ := wire.U32(fs[1])
	zone, _ := wire.Str(fs[2])
	got, _ := wire.U32(fs[3])
	name, _ := wire.Str(fs[4])
	x, _ := wire.U16(fs[5])
	y, _ := wire.U16(fs[6])
	status, _ := u8(fs[7])
	left, _ := wire.U16(fs[8])
	if scene != n.act.scene || zone != n.act.zoneKey || got != eid || name != m.Name || int(x) != m.BornX || int(y) != m.BornY || status != state || int(left) != wait {
		t.Fatalf("zone %s scene %d eid %d name %s (%d,%d) state %d/%d wait %d/%d", zone, scene, got, name, x, y, status, state, left, wait)
	}
	return len(f.Body)
}

func TestRespawnCountdown(t *testing.T) {
	s, _, ns := mazeFixture(t)
	n, b := ns[0], ns[1]
	count := 0
	for _, original := range s.mobs {
		if !respawnObjective(&original) {
			continue
		}
		count++
		t.Run(original.Zone, func(t *testing.T) {
			s.mobs = []night.MobActor{original}
			m := &s.mobs[0]
			for _, p := range ns {
				p.act.mapKey, p.act.zoneKey = parentOf(m.Zone), m.Zone
				p.act.x, p.act.y = m.BornX-4, m.BornY
				p.act.lastMobZone = ""
			}
			s.freezeMobsLocked()
			n.sendMobViewLocked()
			spawnFrame(t, n, wire.MsgMobView)
			size := requireSpawn(t, n, *m, 1, spawnAlive, 0)
			// Move the last visible position away from the public spawn.
			m.X, m.Y = m.BornX+2, m.BornY-1
			m.Hurt(0, m.Max)
			frames := 0
			for tick := 0; tick < 900; tick++ {
				s.freezeMobsAtLocked(tick)
				n.sendMobViewLocked()
				if tick == 0 {
					spawnFrame(t, n, wire.MsgMobView)
				}
				if tick%contract.TickHz == 0 {
					requireSpawn(t, n, *m, 1, spawnWaiting, 900-tick)
					frames++
				}
				if len(n.out) != 0 {
					t.Fatalf("duplicate or legacy page at tick %d", tick)
				}
			}
			m.DeadAt = -900
			b.act.x = m.BornX - 3
			s.stepMobs()
			n.sendMobViewLocked()
			requireSpawn(t, n, *m, 1, spawnNearOther, 0)
			b.sendMobViewLocked()
			spawnFrame(t, b, wire.MsgMobView)
			requireSpawn(t, b, *m, 1, spawnNearSelf, 0)
			n.sendMobViewLocked()
			if len(n.out) != 0 {
				t.Fatal("stationary blocker spam")
			}
			b.act.y--
			s.stepMobs()
			n.sendMobViewLocked()
			spawnFrame(t, n, wire.MsgMobView)
			requireSpawn(t, n, *m, 1, spawnAlive, 0)
			t.Logf("%s %d B, %d countdown updates in 900 ticks", m.Name, size, frames)
		})
	}
	if count != 6 {
		t.Fatal("only public named objectives", count)
	}
}

func TestRespawnInterleavedZones(t *testing.T) {
	for _, count := range []int{7, 8, 9} {
		first := atlas.Bosses[0].spawnWild()
		other := atlas.Bosses[1].spawnWild()
		first.Hurt(-899, first.Max)
		other.Hurt(-899, other.Max)
		s := &NxServer{
			cap:        new(sim.Capital),
			conns:      make(map[uint64]*nxConn),
			mobs:       []night.MobActor{first, other, {}, first},
			windTarget: map[int]int64{0: 1, 1: 2, 2: 1, 3: 1},
		}
		for i := 1; i <= count; i++ {
			a := &actor{cid: int64(i), hp: 1, mapKey: parentOf(first.Zone), zoneKey: first.Zone, x: first.BornX - 4, y: first.BornY}
			s.conns[uint64(i)] = &nxConn{s: s, act: a}
		}
		// Nobody nearby on the last waiting tick. Timers still advance
		// and any stale single-target warning must be forgotten.
		s.stepMobs()
		clocks := s.views[first.Zone].objectives
		if len(s.windTarget) != 0 || len(clocks) != 2 || clocks[0].left != 1 || clocks[1].left != 1 {
			t.Fatal(count, s.windTarget, clocks)
		}
		for i := range s.mobs {
			s.mobs[i].DeadAt = -900
		}
		a := s.conns[uint64(count)].act
		a.x++
		s.stepMobs()
		if s.mobs[0].HP != 0 || s.mobs[3].HP != 0 || s.mobs[1].HP != other.Max {
			t.Fatal("block both same-zone spawns at three cells only", count)
		}
		a.y++
		s.stepMobs()
		if s.mobs[0].HP != first.Max || s.mobs[3].HP != first.Max {
			t.Fatal("resume both spawns outside the circle", count)
		}
	}
}

func TestRespawnScopeAndReset(t *testing.T) {
	s, _, ns := mazeFixture(t)
	n := ns[0]
	first := atlas.Bosses[0].spawnWild()
	second := first
	second.Name = "同区目标"
	second.BornX += 2
	second.Hurt(0, second.Max)
	other := atlas.Bosses[1].spawnWild()
	s.mobs = []night.MobActor{first, second, other}
	s.freezeMobsLocked()
	a := n.act
	a.mapKey, a.zoneKey = parentOf(first.Zone), first.Zone
	n.offered = contract.SupportedCaps &^ contract.BitRespawn
	n.sendMobViewLocked()
	legacy := spawnFrame(t, n, wire.MsgMobView)
	if len(n.out) != 0 {
		t.Fatal("legacy received respawn")
	}
	n.offered = contract.SupportedCaps
	a.lastMobZone = ""
	n.sendMobViewLocked()
	page := spawnFrame(t, n, wire.MsgMobView)
	oldRows, _ := wire.Parse(legacy.Body)
	rows, _ := wire.Parse(page.Body)
	if len(rows) != 5 || len(oldRows) != len(rows) || string(oldRows[4].Val) != string(rows[4].Val) {
		t.Fatal("changed 5189")
	}
	requireSpawn(t, n, first, 1, spawnAlive, 0)
	requireSpawn(t, n, second, 2, spawnWaiting, 900)
	if len(n.out) != 0 {
		t.Fatal("broadcast another zone")
	}
	a.scene++
	s.freezeMobsAtLocked(7)
	n.sendMobViewLocked()
	spawnFrame(t, n, wire.MsgMobView)
	requireSpawn(t, n, first, 1, spawnAlive, 0)
	requireSpawn(t, n, second, 2, spawnWaiting, 893)
	s.mobs[1].Zone = ""
	s.freezeMobsAtLocked(8)
	n.sendMobViewLocked()
	requireSpawn(t, n, night.MobActor{}, 2, spawnRemoved, 0)
	a.mapKey, a.zoneKey = "royalia", "royalia.center"
	n.sendMobViewLocked()
	if len(a.lastRespawn) != 0 || len(n.out) != 0 {
		t.Fatal("town retained field timers")
	}
	a.mapKey, a.zoneKey = parentOf(first.Zone), first.Zone
	n.sendMobViewLocked()
	spawnFrame(t, n, wire.MsgMobView)
	requireSpawn(t, n, first, 1, spawnAlive, 0)
	a.mapKey, a.zoneKey = parentOf(other.Zone), other.Zone
	n.sendMobViewLocked()
	spawnFrame(t, n, wire.MsgMobView)
	requireSpawn(t, n, other, 3, spawnAlive, 0)
	if len(n.out) != 0 || len(a.lastRespawn) != 1 {
		t.Fatal("stale zone state")
	}
}
