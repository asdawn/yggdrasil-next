package gate

import (
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/sim"
	"reliquia/server/internal/wire"
	"testing"
)

func TestMobFrameBudget(t *testing.T) {
	s := new(NxServer)
	s.primeMobs()
	if len(s.views) != 23 {
		t.Fatal(len(s.views))
	}
	for key, v := range s.views {
		for i := range v.hits {
			v.hits[i] = 255
		}
		v = v.nearby(8, 32)
		extended, err := v.project(1, key, true, true)
		if err != nil || len(extended) > wire.MaxBody {
			t.Fatal(key, err, len(extended))
		}
		body, err := v.body(1, key)
		if err != nil || len(body) > wire.MaxBody {
			t.Fatal(key, err, len(body))
		}
	}
}
func TestAttackParity(t *testing.T) {
	grid := &dataspec.TerrainGrid{W: 96, H: 64, Blocked: make([]bool, 96*64)}
	s := &NxServer{cap: new(sim.Capital), pack: &dataspec.NextPack{Terrain: map[string]*dataspec.TerrainGrid{"grassland": grid}}}
	a := &actor{zoneKey: "grassland.farm", mapKey: "grassland", x: 20, y: 32, sex: 1, level: 20}
	s.mobs = []night.MobActor{{X: 21, Y: 32, Zone: a.zoneKey, HP: 9999}, {X: 23, Y: 32, Zone: a.zoneKey, HP: 9999}}
	for job, axis := range []int{0, 3, 1} {
		a.job = job + 1
		a.invested = progress.Axes{}
		first, _, _, _, _, _, _ := s.strike(a, 10000, 5000, false, 2)
		a.invested[axis] = 5
		next, eid, _, _, _, _, _ := s.strike(a, 10000, 5000, false, 2)
		if next != first+6 || eid != 2 || s.mobs[0].HP != 9999 {
			t.Fatalf("job %d dmg %d -> %d eid %d", a.job, first, next, eid)
		}
		h := s.strikeSet(a, 10000, 5000, night.Shape{Kind: night.KindCircle, R1: 5000, Cap: 2}, 0)
		if len(h) != 2 || h[1].dmg != next {
			t.Fatal(h)
		}
		s.mobs[0].HP = 9999
	}
	grid.Blocked[32*96+22] = true
	for _, id := range []uint32{2, 999} {
		dmg, eid, _, _, _, _, _ := s.strike(a, 10000, 5000, false, id)
		if dmg != 0 || eid != 0 {
			t.Fatal("retargeted", eid)
		}
	}
	if clearRay(1, 1, 2, 2, func(x, y int) bool { return x == y }) {
		t.Fatal("corner")
	}
}

func TestTacticsFrameBudget(t *testing.T) {
	s := new(NxServer)
	s.primeMobs()
	for i := range s.mobs {
		m := &s.mobs[i]
		m.Wind, m.AimX, m.AimY, m.After = 32, 956, 125, 60
	}
	s.freezeMobsLocked()
	for key, v := range s.views {
		v = v.nearby(950, 120)
		projected, err := v.encode(1, key, true)
		legacy, _ := v.body(1, key)
		if err != nil || len(projected) > wire.MaxBody || len(projected) <= len(legacy) {
			t.Fatal(key, err, len(projected))
		}
		t.Log(key, len(projected))
	}
	a := &actor{zoneKey: "cave.well", mapKey: "cave", x: 24, y: 32}
	s.mobs = []night.MobActor{{Zone: a.zoneKey, HP: 1, Tactic: night.Web, AimX: 24, AimY: 32, After: 60}}
	if s.moveRate(a) != stepMilli/2 {
		t.Fatal("web speed")
	}
	a.x = 26
	if s.moveRate(a) != stepMilli {
		t.Fatal("speed outside web")
	}
}
