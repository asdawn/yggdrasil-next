package gate

import (
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/sim"
	"slices"
	"testing"
)

func TestZoneTargetsStaticAndBorrowed(t *testing.T) {
	s := &NxServer{pack: atlasPack(t)}
	s.primeMobs()
	if s.eventStart != len(s.mobs) || len(s.zoneMobs) == 0 {
		t.Fatal("no static spawns")
	}
	a := &actor{}
	check := func(zone string) {
		t.Helper()
		a.zoneKey = zone
		mobs := a.foes(s)
		var got, want []int
		for i := range mobs {
			if m := &mobs[i]; m.Zone == zone && m.HP > 0 {
				want = append(want, i)
			}
		}
		s.visitZone(a, mobs, func(i int, m *night.MobActor) {
			if m != &mobs[i] {
				t.Fatal("stale reference", zone, i)
			}
			got = append(got, i)
		})
		if !slices.Equal(got, want) {
			t.Fatal(zone, got, want)
		}
	}
	for i := range s.mobs {
		if i%3 == 0 {
			s.mobs[i].Hurt(0, s.mobs[i].HP)
		}
	}
	for _, m := range s.mobs {
		check(m.Zone)
	}
	e := &mazeEvent{}
	s.addEventMob(e, leapMob(25, 32))
	check("grassland.farm")
	s.retire(e, 0)
	check("grassland.farm")
	next := &mazeEvent{}
	m := leapMob(26, 32)
	m.Zone = "sands.temple"
	s.addEventMob(next, m)
	if next.slots[0] != e.slots[0] {
		t.Fatal("event did not reuse slot")
	}
	check("sands.temple")
	check("grassland.farm")
	// Even a private list as large as the field must never borrow it.
	a.climb = &towerRun{mobs: make([]night.MobActor, len(s.mobs))}
	a.climb.mobs[2] = m
	check("sands.temple")
}

func TestZoneTargetsAcrossStaticAndEvent(t *testing.T) {
	s := &NxServer{pack: atlasPack(t), cap: new(sim.Capital)}
	s.primeMobs()
	a := &actor{cid: 9, job: 3, mapKey: "grassland", zoneKey: "grassland.farm", x: 24, y: 32}
	for i := range s.mobs {
		s.mobs[i].HP = 0
	}
	first := s.zoneMobs[a.zoneKey][0]
	s.mobs[first] = leapMob(25, 32)
	e := &mazeEvent{}
	s.addEventMob(e, leapMob(23, 32))
	last := e.slots[0]
	if got := s.pointTarget(a, s.mobs, 0, 2000); got != first {
		t.Fatal("auto aim tie", got)
	}
	row, _ := night.SkillOf(302)
	seg := pendSeg{skill: 302, target: uint32(last + 1), aim: spellAim{x: 24, y: 32}, power: strikePower{attack: 100, level: 10}}
	hits := s.strikeArea(a, seg, row.Shape(), true)
	if len(hits) != 2 || hits[0].eid != uint32(last+1) || hits[1].eid != uint32(first+1) {
		t.Fatal("selected event target", hits)
	}
	s.mobs[first].HP = 0
	if got := s.pointTarget(a, s.mobs, 0, 2000); got != last {
		t.Fatal("event only", got)
	}
	s.retire(e, 0)
	if got := s.pointTarget(a, s.mobs, 0, 2000); got != -1 {
		t.Fatal("retired", got)
	}
}
