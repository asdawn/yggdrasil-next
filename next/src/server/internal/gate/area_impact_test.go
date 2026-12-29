package gate

import (
	"testing"

	"reliquia/server/internal/next/night"
)

func TestHuntAreaOccupants(t *testing.T) {
	s, _, players := mazeFixture(t)
	spawns := s.mobs
	a, b := players[0].act, players[1].act
	for _, spec := range []struct {
		name       string
		tactic, dx int
	}{
		{"web", night.Web, 4},
		{"guard", night.Pillar, 2},
		{"stones", night.Stones, 4},
	} {
		var src night.MobActor
		for _, spawn := range spawns {
			if spawn.Tactic == spec.tactic {
				src = spawn
				break
			}
		}
		if src.HP == 0 {
			t.Fatal("missing live spawn", spec.name)
		}
		for _, test := range []string{"both", "dodge", "away", "edge", "solo", "empty"} {
			t.Run(spec.name+"/"+test, func(t *testing.T) {
				s.mobs = []night.MobActor{src}
				m := &s.mobs[0]
				for _, p := range []*actor{a, b} {
					p.level, p.mapKey, p.zoneKey = 200, parentOf(src.Zone), src.Zone
					updateLimits(p)
					p.hp = p.maxHP
				}
				x, y := src.X+spec.dx, src.Y
				a.x, a.y = x, y
				b.mapKey, b.zoneKey = "royalia", "royalia.center"
				s.stepMobs()
				if m.Wind == 0 || m.AimX != x || m.AimY != y {
					t.Fatal("no area tell", m)
				}
				b.mapKey, b.zoneKey, b.x, b.y = a.mapKey, a.zoneKey, x, y+1
				b.arm = 0
				if spec.tactic == night.Web {
					b.x++
				}
				switch test {
				case "dodge":
					a.x = x + 2
				case "away":
					a.mapKey, a.zoneKey, a.x, a.y = "royalia", "royalia.center", 48, 28
				case "edge":
					b.x = x + 2
				case "solo":
					b.mapKey, b.zoneKey = "royalia", "royalia.center"
				case "empty":
					a.mapKey, a.zoneKey = "royalia", "royalia.center"
					b.mapKey, b.zoneKey = "royalia", "royalia.center"
					s.stepMobs()
					if m.Wind != 0 || m.After != 0 {
						t.Fatal("empty area retained a warning")
					}
					return
				}
				before := [2]int{a.hp, b.hp}
				for ticks := m.Wind; ticks > 1; ticks-- {
					s.stepMobs()
					if m.Wind != ticks-1 || m.AimX != x || m.AimY != y || before != [2]int{a.hp, b.hp} {
						t.Fatal("area changed or vanished while occupied", ticks, m.Wind)
					}
				}
				expected := [2]int{}
				for i, n := range players {
					p := n.act
					if p.zoneKey != src.Zone {
						continue
					}
					if !s.walkable(p.mapKey, p.x, p.y) || zoneAt(p.mapKey, p.x, p.y) != p.zoneKey {
						t.Fatal("unreachable test tile", p.x, p.y)
					}
					probe := *m
					raw := probe.Tick(0, p.x, p.y, p.arm, false, nil)
					raw += probe.Rockfall(p.x, p.y, p.arm)
					if raw > 0 {
						expected[i] = p.fieldDamage(levelDamage(raw, p.level, src.Level), 0)
					}
				}
				if (expected[0] > 0) != (test != "away" && test != "dodge") || (expected[1] > 0) != (test != "edge" && test != "solo") {
					t.Fatal("unexpected reference hit", expected)
				}
				s.stepMobs()
				if got := [2]int{before[0] - a.hp, before[1] - b.hp}; got != expected {
					t.Fatalf("first impact got %v want %v", got, expected)
				}
				if test != "away" {
					return
				}
				// The field effect must follow the one impact, even when
				// the originally selected character has left the area.
				if spec.tactic == night.Web {
					if m.After != 60 || s.moveRate(b) != stepMilli/2 {
						t.Fatal("missing web", m.After)
					}
					return
				}
				hp := b.hp
				last := 20
				if spec.tactic == night.Pillar {
					last = 1
				}
				for m.After > last {
					if hp != b.hp {
						t.Fatal("early follow-up hit")
					}
					s.stepMobs()
				}
				raw := m.Rockfall(b.x, b.y, b.arm) + m.PillarWave(b.x, b.y, b.arm)
				if raw <= 0 || hp-b.hp != b.fieldDamage(levelDamage(raw, b.level, m.Level), 0) || a.hp != before[0] {
					t.Fatal("second impact", hp-b.hp, m.After)
				}
			})
		}
	}
}

func TestPillarOccupiedBehindWall(t *testing.T) {
	s := &NxServer{pack: atlasPack(t)}
	s.primeMobs()
	for _, m := range s.mobs {
		if m.Tactic != night.Pillar {
			continue
		}
		m.Wind = 1
		marker, ok := areaMarker(&m)
		snaps := []mobSnap{
			{cid: 1, zone: m.Zone, x: m.X + 2, y: m.Y},
			{cid: 2, zone: m.Zone, x: m.X, y: m.Y + 2},
			{cid: 3, zone: m.Zone, x: m.X, y: m.Y + 1, safe: true},
			{cid: 4, zone: "royalia.center", x: m.X, y: m.Y + 1},
		}
		wall := func(x, y int) bool { return x == m.X+1 && y == m.Y }
		hurts := map[int64]int{}
		if !ok || !hitAreaMarker(&m, marker, 1, snaps, wall, hurts) || len(hurts) != 1 || hurts[2] <= 0 || m.After != 25 {
			t.Fatal("wrong occupants or missing wave", hurts, m.After)
		}
		return
	}
	t.Fatal("missing pillar")
}

func TestSilkStillTracksOnePlayer(t *testing.T) {
	s, _, players := mazeFixture(t)
	for _, m := range s.mobs {
		if m.Tactic != night.Silk {
			continue
		}
		m.Wind = 1
		m.AimX, m.AimY = m.X+3, m.Y
		if _, ok := areaMarker(&m); ok {
			t.Fatal("single-target shot got an area")
		}
		a, b := players[0].act, players[1].act
		a.mapKey, a.zoneKey = "royalia", "royalia.center"
		b.mapKey, b.zoneKey, b.x, b.y = parentOf(m.Zone), m.Zone, m.AimX, m.AimY
		s.mobs = []night.MobActor{m}
		s.windTarget[0] = a.cid
		hp := b.hp
		s.stepMobs()
		if b.hp != hp || s.mobs[0].Wind != 0 || s.mobs[0].Next != 0 {
			t.Fatal("single-target shot acquired a different player")
		}
		return
	}
	t.Fatal("missing weaving spider")
}

func TestHydraVenomAfterTargetLeaves(t *testing.T) {
	s, _, players := mazeFixture(t)
	a, b := players[0].act, players[1].act
	for _, n := range players {
		templeEntry(t, n)
		n.act.level = 200
		updateLimits(n.act)
		n.act.hp = n.act.maxHP
	}
	a.x, a.y = hydraX, hydraY+1
	s.stepMobs()
	m := &s.mobs[s.hydraEID-1]
	if m.Wind != 32 {
		t.Fatal("venom not locked", m.Wind)
	}
	b.x, b.y = a.x+1, a.y
	a.x, a.y = mazeStartX, mazeStartY
	before := [2]int{a.hp, b.hp}
	for i := 0; i < 32; i++ {
		s.stepMobs()
	}
	raw := night.Strike(m.Atk, 16000, b.arm, m.Level, night.B, false, false, false)
	if a.hp != before[0] || before[1]-b.hp != b.fieldDamage(levelDamage(raw, b.level, m.Level), 0) {
		t.Fatal("wrong venom impact after a retreat", before[0]-a.hp, before[1]-b.hp)
	}
}
