package gate

import (
	"fmt"
	"strings"
	"testing"

	"reliquia/server/internal/next/night"
	"reliquia/server/internal/wire"
)

func TestWorldBossTelegraphs(t *testing.T) {
	for _, def := range atlas.Bosses {
		t.Run(def.Name, func(t *testing.T) {
			for _, half := range []bool{false, true} {
				m := def.spawnWild()
				wind, gap := 32, 48
				if half {
					m.HP = m.Max / 2
					wind, gap = 26, 34
				}
				x, y := m.X-3, m.Y
				if dmg := m.Tick(0, x, y, 0, false, nil); dmg != 0 || m.Wind != wind {
					t.Fatalf("attack before warning or wrong windup: %+v", m)
				}
				move, after := 0, 0
				if m.Kind == 'R' {
					move = night.Meteor
				} else if half {
					after = wind + 1
				}
				// Exercise the same optional tell extension used by PC clients.
				s := NxServer{mobs: []night.MobActor{m}}
				s.freezeMobsLocked()
				want := fmt.Sprintf(",%d,%d,%d,%d", move, x, y, after)
				if got := s.views[m.Zone].tells[0]; got != want {
					t.Fatalf("wrong projection %q, want %q", got, want)
				}
				// A phase change during the cast cannot move or widen its marker.
				if !half {
					m.HP = m.Max / 2
				}
				for tick := 1; tick < wind; tick++ {
					if m.Tick(tick, x+1, y+1, 0, false, nil) != 0 || m.AimX != x || m.AimY != y {
						t.Fatalf("tracking the evader at tick %d", tick)
					}
				}
				dmg := func(dx, dy int, wall bool) int {
					copy := m
					return copy.Tick(wind, x+dx, y+dy, 0, false, func(i, j int) bool {
						return wall && i == x+1
					})
				}
				if dmg(0, 0, false) <= 0 || dmg(0, 0, true) != 0 || dmg(1, 1, false) != 0 {
					t.Fatal("impact must respect the marker and walls")
				}
				if (dmg(0, 1, false) > 0) != (after > 0) {
					t.Fatal("only a telegraphed cross may hit an adjacent cell")
				}
				if !half {
					m.HP = m.Max
				}
				m.Tick(wind, x, y, 0, false, nil)
				if m.Next != wind+gap {
					t.Fatalf("unexpected recovery %d", m.Next-wind)
				}
			}
		})
	}
	for _, m := range night.Populate() {
		if m.WorldBoss {
			t.Fatalf("normal hunt inherited boss pressure: %s", m.Name)
		}
	}
}

func TestWorldBossRangedKeepsDistance(t *testing.T) {
	for _, def := range atlas.Bosses {
		m := def.spawnWild()
		if m.Kind != 'R' {
			continue
		}
		m.Next = 100
		x, y := m.X-1, m.Y
		for i := 0; i < 60; i++ {
			m.Tick(i, x, y, 0, false, nil)
		}
		if d := cheb(x, y, m.X, m.Y); d < 3 || d > 5 {
			t.Fatalf("%s stopped kiting, final distance %d", m.Name, d)
		}
	}
}

func TestMobImpactAfterReturn(t *testing.T) {
	a := &actor{cid: 1, scene: 4, returns: 3, hp: 60, mapKey: "grassland", zoneKey: "grassland.farm", x: 30, y: 32}
	sn := mobSnap{c: &nxConn{act: a}, cid: a.cid, scene: a.scene, returns: a.returns, zone: a.zoneKey}
	if !sn.canTakeHit() {
		t.Fatal("active actor ignored")
	}
	a.scene++
	if sn.canTakeHit() {
		t.Fatal("stale scene")
	}
	a.scene--
	a.returns++
	if sn.canTakeHit() {
		t.Fatal("stale hit after return to the same tile")
	}
	a.returns--
	a.x = 8
	if sn.canTakeHit() {
		t.Fatal("safe camp")
	}
}

func TestBossMarkerBehindWall(t *testing.T) {
	for _, def := range atlas.Bosses {
		m := def.spawnWild()
		m.HP = m.Max / 2
		x, y := m.X-3, m.Y
		m.Tick(0, x, y, 0, false, nil)
		for m.Wind > 1 {
			m.Tick(1, x, y, 0, false, nil)
		}
		if m.Wind != 1 {
			t.Fatal("missing final tick", m.Name)
		}
		snaps := []mobSnap{
			{cid: 1, zone: m.Zone, x: x, y: y},
			{cid: 2, zone: m.Zone, x: x, y: y + 1},
		}
		hurts := map[int64]int{}
		wall := func(i, j int) bool { return i == x+1 }
		marker, ok := areaMarker(&m)
		if !ok || hitAreaMarker(&m, marker, 1, snaps, wall, hurts) || len(hurts) != 0 || m.Wind != 1 {
			t.Fatal("blocked marker dealt damage", m.Name, hurts)
		}
	}
}

func TestWorldBossOccupiedMarker(t *testing.T) {
	s, _, players := mazeFixture(t)
	a, b := players[0].act, players[1].act
	for _, p := range []*actor{a, b} {
		p.level = 200
		updateLimits(p)
	}
	for _, def := range atlas.Bosses {
		for _, half := range []bool{false, true} {
			for _, trial := range []string{"take_place", "stack", "edge", "leave_zone", "empty", "returned", "down", "other_zone"} {
				t.Run(fmt.Sprintf("%s/half=%t/%s", def.Name, half, trial), func(t *testing.T) {
					m := def.spawnWild()
					if half {
						m.HP = m.Max / 2
					}
					s.mobs = []night.MobActor{m}
					x, y := def.X-3, def.Y
					for _, p := range []*actor{a, b} {
						updateLimits(p)
						p.mapKey, p.zoneKey, p.hp = parentOf(def.Zone), def.Zone, p.maxHP
					}
					b.arm += 50
					a.x, a.y = x, y
					b.x, b.y = x-1, y+1
					s.stepMobs()
					wind := s.mobs[0].Wind
					if wind < 2 || s.mobs[0].AimX != x || s.mobs[0].AimY != y {
						t.Fatal("marker not locked", s.mobs[0])
					}
					hitA, hitB := false, false
					switch trial {
					case "take_place":
						a.x, a.y = x-1, y+1
						b.x, b.y, hitB = x, y, true
					case "stack":
						b.x, b.y, hitA, hitB = x, y, true, true
					case "edge":
						b.x, b.y, hitA, hitB = x, y+1, true, half && m.Slam()
					case "leave_zone":
						a.mapKey, a.zoneKey, a.x, a.y = "royalia", "royalia.center", 48, 28
						b.x, b.y, hitB = x, y, true
					case "empty":
						a.x, a.y = x-1, y+1
					case "returned":
						before := a.returns
						players[0].hurt(a.maxHP * 4)
						if a.returns != before+1 || !campAt(a.mapKey, a.x, a.y) {
							t.Fatal("not back at camp")
						}
						b.x, b.y, hitB = x, y, true
					case "down":
						b.x, b.y, b.hp, hitA = x, y, 0, true
					case "other_zone":
						b.mapKey = "grassland"
						b.zoneKey = zoneAt(b.mapKey, x, y)
						b.x, b.y, hitA = x, y, true
					}
					health := [2]int{a.hp, b.hp}
					returns := [2]uint32{a.returns, b.returns}
					for i := 1; i < wind; i++ {
						s.stepMobs()
						active := s.mobs[0]
						if active.Wind != wind-i || active.AimX != x || active.AimY != y || health != [2]int{a.hp, b.hp} {
							t.Fatal("marker moved, expired early, or hit during windup", i, active.Wind)
						}
					}
					expected := [2]int{}
					for i, hit := range []bool{hitA, hitB} {
						if !hit {
							continue
						}
						probe, p := s.mobs[0], *players[i].act
						raw := probe.Tick(0, x, y, p.arm, false, nil)
						expected[i] = p.fieldDamage(levelDamage(raw, p.level, m.Level), 0)
						if expected[i] <= 0 {
							t.Fatal("expected positive single hit")
						}
					}
					s.stepMobs()
					for i, p := range []*actor{a, b} {
						if got := health[i] - p.hp; got != expected[i] || p.returns != returns[i] {
							t.Fatalf("player %d at %d,%d took %d, want %d", p.cid, p.x, p.y, got, expected[i])
						}
					}
					if m.Slam() && (s.mobs[0].Pause > 0) != (trial == "empty") {
						t.Fatal("wrong miss pause", s.mobs[0].Pause)
					}
				})
			}
		}
	}
}

func TestCrowdedWarningPriority(t *testing.T) {
	for _, def := range atlas.Bosses {
		m := def.spawnWild()
		m.HP = m.Max / 2
		x, y := m.X-4, m.Y
		if m.Tick(0, x, y, 0, false, nil) != 0 || m.Wind == 0 {
			t.Fatal("expected a locked cell", m.Name)
		}
		// A cluster of nearby entities used to hide the farther attacker.
		s := NxServer{}
		for dy := -2; dy <= 2; dy++ {
			for dx := -2; dx <= 2; dx++ {
				if dx != 0 || dy != 0 {
					s.mobs = append(s.mobs, night.Encounter(m.Zone, "守卫", 'M', m.Level, 0, false, x+dx, y+dy))
				}
			}
		}
		s.mobs = append(s.mobs, m)
		s.freezeMobsLocked()
		id := fmt.Sprintf("%d,", len(s.mobs))
		check := func(px, py int, visible bool) {
			t.Helper()
			page := s.views[m.Zone].nearby(px, py)
			if len(page.rows) == 0 || len(page.rows) > mobPageLimit {
				t.Fatal("invalid page", len(page.rows))
			}
			last := len(page.rows) - 1
			if strings.HasPrefix(page.rows[last], id) != visible {
				t.Fatalf("%s at (%d,%d) locked target visibility must be %v", m.Name, px, py, visible)
			}
			if visible && page.tells[last] != s.views[m.Zone].tells[len(s.mobs)-1] {
				t.Fatal("warning separated from its owner")
			}
			for _, tactical := range []bool{false, true} {
				if _, err := page.project(1, m.Zone, tactical, tactical); err != nil {
					t.Fatal(err)
				}
			}
		}
		check(x, y, true)
		check(x, y+1, m.Slam())
		check(x-1, y+1, false)
		s.mobs[len(s.mobs)-1].Wind = 0
		s.freezeMobsLocked()
		check(x, y, false)
	}
}

func TestCrowdedWarningDeadline(t *testing.T) {
	s := NxServer{}
	const count = mobPageLimit + 3
	for wind := count; wind >= 1; wind-- {
		m := atlas.Bosses[0].spawnWild()
		m.Wind, m.AimX, m.AimY = wind, 10, 10
		s.mobs = append(s.mobs, m)
	}
	s.freezeMobsLocked()
	page := s.views[s.mobs[0].Zone].nearby(10, 10)
	if len(page.rows) == 0 || len(page.rows) > mobPageLimit {
		t.Fatal("invalid page length", len(page.rows))
	}
	for i, row := range page.rows {
		if !strings.HasPrefix(row, fmt.Sprintf("%d,", count-len(page.rows)+1+i)) {
			t.Fatal("must keep earliest impacts in stable ID order", row)
		}
	}
}

func TestWorldBossDodgeWhileMoving(t *testing.T) {
	s, _, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.level = 200
	for _, def := range atlas.Bosses {
		x, y := def.X-3, def.Y
		a.mapKey, a.zoneKey = parentOf(def.Zone), def.Zone
		for _, pace := range []int{-1, 0, 1} {
			// Start each trial on the same marked tile in the second phase.
			m := def.spawnWild()
			m.HP = m.Max / 2
			s.mobs = []night.MobActor{m}
			a.x, a.y, a.acc = x, y, 0
			n.writeSnapshot()
			a.hp = a.maxHP
			before := a.returns
			s.stepMobs()
			if s.mobs[0].Wind != 26 {
				t.Fatal(m.Name, "missing second phase warning")
			}
			moving := 0
			for s.mobs[0].Wind > 0 {
				if pace >= 0 && s.mobs[0].Wind == 14 {
					var req wire.Builder
					req.U32(1, a.scene)
					req.U32(2, a.seq+1)
					req.U8(3, 2)
					req.U8(4, 0)
					req.U16(5, uint16(4*(x-1)+2))
					req.U16(6, uint16(4*(y+1)+2))
					req.U32(7, 0)
					req.U8(8, byte(pace))
					body, err := req.Bytes()
					if err != nil {
						t.Fatal(err)
					}
					n.onMove(body)
					if len(a.path) != 1 {
						t.Fatal(m.Name, "missing sidestep route")
					}
				}
				if len(a.path) > 0 {
					n.step()
					moving++
				}
				s.stepMobs()
			}
			hit := a.hp < a.maxHP || a.returns != before
			if hit != (pace < 0) || moving != [...]int{0, 8, 12}[pace+1] || pace >= 0 && (a.x != x-1 || a.y != y+1) {
				t.Fatal(m.Name, "pace", pace, "steps", moving, "hit", hit, "position", a.x, a.y)
			}
		}
	}
}
