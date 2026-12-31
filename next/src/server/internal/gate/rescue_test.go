package gate

import (
	"strings"
	"testing"
	"time"

	"reliquia/server/internal/next/night"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/sim"
)

func rescueFixture(t *testing.T) *NxServer {
	t.Helper()
	s := &NxServer{pack: atlasPack(t), cap: new(sim.Capital)}
	s.primeMobs()
	r, err := s.newRescue(1000)
	if err != nil {
		t.Fatal(err)
	}
	s.rescue.first = len(s.mobs)
	s.mobs = append(s.mobs, make([]night.MobActor, 12)...)
	s.installRescue(r)
	s.rescue.published = r
	return s
}

func TestRescueRoutesAndHour(t *testing.T) {
	s := rescueFixture(t)
	size := len(s.mobs)
	seen := [3]map[[2]int]bool{{}, {}, {}}
	for n := 0; n < 20; n++ {
		original := s.rescue.current
		call := rescueCall(original)
		s.advanceRescue(original.Started+rescueStep, nil)
		for i, c := range s.rescue.current.Cars {
			field := rescueRoutes[i+1].field
			if !strings.Contains(call, captives[i]) || !strings.Contains(call, rescueFields[i]) || c.Phase != nxstore.RescueMoving || c.Y != c.StartY+c.Direction || c.Gift.Map != "" {
				t.Fatal(call, c)
			}
			seen[i][[2]int{c.X, c.StartY}] = true
			if _, ok := route(s.terrain(field), 8, 32, c.X, c.Y, field); !ok {
				t.Fatal("inaccessible", c)
			}
			for j := range c.HP {
				m := s.mobs[s.rescue.first+i*4+j]
				if m.Elite != (j == 0) || m.HP <= 0 || m.X != c.X+guardOffsets[j][0] || m.Y != c.Y+c.Direction*guardOffsets[j][1] || !s.walkable(field, m.X, m.Y) {
					t.Fatal(c, m)
				}
			}
		}
		s.advanceRescue(original.Started+rescuePeriod-1, nil)
		for i, c := range s.rescue.current.Cars {
			if c.Phase != nxstore.RescueLost || c.HP != [4]int{} || s.mobs[s.rescue.first+i*4].HP != 0 {
				t.Fatal("unopposed convoy failed to leave", c)
			}
		}
		s.rescue.published = s.rescue.current
		s.advanceRescue(original.Started+rescuePeriod, nil)
		if s.rescue.current.Started != original.Started+rescuePeriod || len(s.mobs) != size {
			t.Fatal("hourly respawn", s.rescue)
		}
	}
	for _, sites := range seen {
		if len(sites) < 5 {
			t.Fatal("site diversity", sites)
		}
	}
	if _, _, ok := s.rescueSpot("missing"); ok {
		t.Fatal("unknown field")
	}
}

func TestRescueInterception(t *testing.T) {
	s := rescueFixture(t)
	r := &s.rescue.current
	c := &r.Cars[0]
	first := s.rescue.first
	s.advanceRescue(r.Started, []mobSnap{{zone: s.mobs[first+4].Zone, x: r.Cars[1].X, y: r.Cars[1].Y}})
	if c.Phase != nxstore.RescueMoving || r.Cars[1].Phase != nxstore.RescueStopped {
		t.Fatal("wrong map intercepted", r)
	}
	a := &actor{cid: 41, job: 1, sex: 1, level: 10, zoneKey: s.mobs[first].Zone, mapKey: "grassland", x: c.X, y: c.Y}
	dmg, _, dead, _, _, _, _ := s.strike(a, night.B, 5000, false, uint32(first+1))
	if dmg <= 0 || dead || c.Phase != nxstore.RescueStopped {
		t.Fatal("nonlethal strike", dmg, dead, c)
	}
	s.advanceRescue(r.Started+1000, nil)
	if c.Y != c.StartY || r.Cars[1].Y != r.Cars[1].StartY || r.Cars[2].Phase != nxstore.RescueLost {
		t.Fatal(r)
	}
	a.weaponBonus = 10000
	_, _, dead, _, _, _, _ = s.strike(a, night.B, 5000, false, uint32(first+2))
	if !dead || c.Killers[1] != 41 || c.Phase != nxstore.RescueStopped {
		t.Fatal(c)
	}
	a.cid = 42
	s.strikeSet(a, night.B, 5000, night.Shape{Kind: night.KindCircle, R1: 2000, Cap: 8}, 0)
	if c.Phase != nxstore.RescueWaiting || c.Killers != [4]int64{42, 41, 42, 42} || !s.walkable("grassland", c.X, c.Y) {
		t.Fatal("rescued NPC did not wait for dialogue", c)
	}
	for j := range c.HP {
		if s.mobs[first+j].HP != 0 {
			t.Fatal("guard survived")
		}
	}
}

func TestRescuePortalDeadline(t *testing.T) {
	s := rescueFixture(t)
	r := &s.rescue.current
	c := &r.Cars[0]
	first := s.rescue.first
	edge := rescueMinY
	if c.Direction > 0 {
		edge = rescueMaxY
	}
	arrival := r.Started + int64((edge-c.StartY)*c.Direction*rescueStep)
	s.advanceRescue(arrival-1, nil)
	if c.Phase != nxstore.RescueMoving || c.Y != edge-c.Direction {
		t.Fatal("premature portal", c)
	}
	s.advanceRescue(arrival, nil)
	if c.Phase != nxstore.RescuePortal || c.Y != edge || c.TeleportAt != arrival+300 || portalSeconds(*r, arrival)[0] != 300 || !strings.Contains(rescueCall(*r), captives[0]) {
		t.Fatal("missing portal", c)
	}
	for j := range c.HP {
		m := s.mobs[first+j]
		if m.HP == 0 || !s.walkable("grassland", m.X, m.Y) || m.Y != edge+c.Direction*guardOffsets[j][1] {
			t.Fatal("guard not standing on edge", m)
		}
	}
	// Recreate from the saved state. Neither proximity nor a kill resets the clock.
	s.installRescue(*r)
	s.advanceRescue(arrival+299, []mobSnap{{zone: s.mobs[first].Zone, x: c.X, y: c.Y}})
	s.mobs[first+1].HP = 0
	a := &actor{cid: 5}
	s.rescueHit(a, first+1, 500)
	if c.Phase != nxstore.RescuePortal || c.Killers[1] != 5 || portalSeconds(*r, arrival+299)[0] != 1 {
		t.Fatal("deadline reset", c)
	}
	s.rescue.published = *r
	s.publishRescue(*r, arrival+299)
	if s.rescue.seconds[0] != 1 || s.rescue.revision != 1 {
		t.Fatal("missing countdown update")
	}
	// This synthetic round is already expired in wall time.
	if hit := s.resolveHit(a, &s.mobs[first], first, 99999); hit.dmg != 0 || hit.killed {
		t.Fatal("late attack", hit)
	}
	s.recordHit(first, a, 1, false)
	s.advanceRescue(arrival+300, nil)
	if c.Phase != nxstore.RescueLost || c.HP != [4]int{} || c.TeleportAt != 0 || s.hitRoster[first] != nil {
		t.Fatal("failed to teleport", c)
	}
	for j := range c.HP {
		if s.mobs[first+j].HP != 0 {
			t.Fatal("guard left behind")
		}
	}
}

func TestRescuePortalVictory(t *testing.T) {
	s := rescueFixture(t)
	r := &s.rescue.current
	r.Started = time.Now().Unix() - 400
	// Simulate returning online after all three convoys reached their edges.
	s.advanceRescue(r.Started+400, nil)
	for i, c := range r.Cars {
		if c.Phase != nxstore.RescuePortal || c.TeleportAt <= r.Started+400 || c.TeleportAt >= r.Started+700 {
			t.Fatal("missed arrival while offline", c)
		}
		first := s.rescue.first + 4*i
		a := &actor{cid: 5}
		for j := range c.HP {
			hit := s.resolveHit(a, &s.mobs[first+j], first+j, 99999)
			if !hit.killed {
				t.Fatal(hit)
			}
		}
	}
	s.advanceRescue(r.Started+800, nil)
	for _, c := range r.Cars {
		if c.Phase != nxstore.RescueWaiting || c.TeleportAt != 0 || c.Killers != [4]int64{5, 5, 5, 5} {
			t.Fatal("victory overwritten by deadline", c)
		}
	}
}

func TestRescueMobBudget(t *testing.T) {
	s := rescueFixture(t)
	for i := range s.mobs {
		m := &s.mobs[i]
		m.Wind, m.After, m.AimX, m.AimY, m.ObstacleHits = 32, 60, 92, 61, 255
	}
	s.freezeMobsLocked()
	for i, c := range s.rescue.current.Cars {
		zone := s.mobs[s.rescue.first+i*4].Zone
		view := s.views[zone].nearby(c.X, c.Y)
		if len(view.rows) > 16 || !strings.Contains(strings.Join(view.rows, ""), "押送官") {
			t.Fatal(zone, view.rows)
		}
		if _, err := view.project(1, zone, true, true); err != nil {
			t.Fatal(zone, err)
		}
	}
}
