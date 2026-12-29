package gate

import (
	"fmt"
	"testing"

	"reliquia/server/internal/next/night"
	"reliquia/server/internal/sim"
)

// Two real connections in an otherwise empty section of farm terrain.
func TestFieldRetaliation(t *testing.T) {
	s, _, players := mazeFixture(t)
	a, b := players[0].act, players[1].act
	a.x, a.y, b.x, b.y = 27, 8, 30, 8
	s.mobs = []night.MobActor{{
		Name: "hunter", Kind: 'R', Zone: a.zoneKey, X: 24, Y: 8, HomeX: 24, HomeY: 8, BornX: 24, BornY: 8,
		Level: 10, HP: 200, Max: 200, Atk: 30,
	}}
	m := &s.mobs[0]
	hit := func(source *actor, damage int) {
		t.Helper()
		h := s.resolveHit(source, m, 0, damage)
		if h.dmg != damage || h.killed {
			t.Fatalf("unexpected hit %+v", h)
		}
	}
	hit(a, 8)
	hit(b, 5)
	hit(b, 5)
	s.stepMobs()
	if s.windTarget[0] != b.cid || m.AimX != b.x || m.Wind != 24 {
		t.Fatalf("nearby player 8 damage, farther player 5+5 damage: locked x=%d want %d", m.AimX, b.x)
	}
	hit(a, 6)
	for i := 0; i < 24; i++ {
		s.stepMobs()
	}
	if b.hp >= 500 || a.hp != 500 {
		t.Fatal("windup changed victims", a.hp, b.hp)
	}
	m.Next = 0
	s.stepMobs()
	if s.windTarget[0] != a.cid || m.AimX != a.x {
		t.Fatal("next windup ignored changed threat")
	}
}

// Use a single ordinary ranged mob so that the first attacker can
// leave during its windup while the other remains a legal target.
func TestFieldEncounterHandoff(t *testing.T) {
	for _, mode := range []string{"locked-retreat", "locked-distant", "empty", "before-chase", "before-leash", "leash"} {
		t.Run(mode, func(t *testing.T) {
			s, _, players := mazeFixture(t)
			a, b := players[0].act, players[1].act
			a.x, a.y, b.x, b.y = 27, 8, 30, 8
			s.mobs = []night.MobActor{night.Encounter(a.zoneKey, "archer", 'R', 10, 0, false, 24, 8)}
			m := &s.mobs[0]
			m.HP, m.Max = 1000, 1000
			first := s.resolveHit(a, m, 0, 20).first
			if first == nil || first.owner != a.cid {
				t.Fatal("missing opener")
			}
			if mode == "leash" {
				m.Next = 100
			}
			if mode != "before-chase" && mode != "before-leash" {
				s.resolveHit(b, m, 0, 5)
				s.stepMobs()
				if !m.Chasing || mode != "leash" && s.windTarget[0] != a.cid {
					t.Fatal("expected pursuit of first attacker")
				}
			}
			a.x, a.y = 8, 32
			switch mode {
			case "locked-distant":
				b.x = 43
			case "empty", "before-chase":
				b.x, b.y = 8, 32
			case "leash", "before-leash":
				a.x, a.y, b.x = 41, 8, 43
			}
			s.stepMobs()
			if m.Wind != 0 || s.windTarget[0] != 0 || b.hp != 500 {
				t.Fatal("old windup was redirected")
			}
			if mode == "locked-retreat" {
				if !m.ActiveLife(first.life) {
					t.Error("retreating target cancelled the other player's fight")
				}
				s.stepMobs()
				if s.windTarget[0] != b.cid || m.Wind != 24 {
					t.Fatal("missing fresh warning for other player")
				}
				hit := s.resolveHit(b, m, 0, m.HP)
				if !hit.killed || hit.first != first || len(hit.hits) != 2 {
					t.Fatalf("claim changed or contribution lost: same opener=%t hitters=%d", hit.first == first, len(hit.hits))
				}
				return
			}
			if m.ActiveLife(first.life) || s.firstHit[0] != nil || len(s.hitRoster[0])+len(s.threat[0]) != 0 {
				t.Errorf("old fight retained: active=%t loot=%t credit=%d threat=%d", m.ActiveLife(first.life), s.firstHit[0] != nil, len(s.hitRoster[0]), len(s.threat[0]))
			}
			a.x, a.y, b.x, b.y = 27, 8, 30, 8
			m.Next = 0
			hit := s.resolveHit(b, m, 0, 1)
			if hit.first == nil || hit.first.owner != b.cid || hit.first.life == first.life || len(s.hitRoster[0]) != 1 {
				t.Error("new attacker inherited loot or XP credit")
			}
			s.stepMobs()
			if s.windTarget[0] != b.cid {
				t.Fatalf("old threat beat new hit: target=%d want=%d", s.windTarget[0], b.cid)
			}
		})
	}
}

func TestThreatSeparateFromCredit(t *testing.T) {
	s := &NxServer{}
	a := &actor{cid: 101, job: 1, scene: 3, returns: 7}
	b := &actor{cid: 102, job: 3}
	snaps := []mobSnap{{cid: 101, scene: 3, returns: 7, zone: "grassland.farm"}}
	s.recordHit(4, a, 100, false)
	s.noteThreat(4, a, 100, 10, false)
	s.recordHit(4, a, 120, false)
	s.noteThreat(4, a, 120, 4, false)
	if got := s.recentThreat(4, 159, "grassland.farm", snaps).damage(101); got != 14 {
		t.Fatal(got)
	}
	if got := s.recentThreat(4, 160, "grassland.farm", snaps).damage(101); got != 4 {
		t.Fatal(got)
	}
	if _, credit := s.recordHit(4, b, 161, true)[101]; credit {
		t.Fatal("aggro extended the XP window")
	}
	s.noteThreat(4, b, 161, 20, true)
	if len(s.threat) != 0 {
		t.Fatal("dead mob retained threat")
	}
	s.noteThreat(4, a, 170, 0, false)
	a.climb = &towerRun{}
	s.noteThreat(4, a, 170, 1, false)
	if len(s.threat) != 0 {
		t.Fatal("miss or private tower created public threat")
	}
}

func TestCampClearsMobFocus(t *testing.T) {
	s := &NxServer{cap: new(sim.Capital), pack: atlasPack(t), conns: make(map[uint64]*nxConn)}
	m := atlas.Bosses[0].spawnWild()
	a := &actor{cid: 17, hp: 1, mapKey: parentOf(m.Zone), zoneKey: m.Zone, x: m.BornX/192*192 + 8, y: 32}
	if !campAt(a.mapKey, a.x, a.y) {
		t.Fatal("test needs a safe camp")
	}
	s.conns[1] = &nxConn{s: s, act: a}
	m.Wind, m.Chasing = 3, true
	s.mobs = []night.MobActor{m}
	s.windTarget = map[int]int64{0: a.cid}
	s.noteThreat(0, a, 0, 1, false)
	s.recordHit(0, a, 0, false)
	s.stepMobs()
	if len(s.threat) != 0 || len(s.hitRoster) != 0 || len(s.windTarget) != 0 || s.mobs[0].Wind != 0 || s.mobs[0].Chasing {
		t.Fatal("return to camp left an attack or encounter active")
	}
}

func TestThreatAbandonment(t *testing.T) {
	for _, test := range []string{"safe", "away", "dead", "reconnect", "gone", "timeout"} {
		t.Run(test, func(t *testing.T) {
			s := &NxServer{}
			a := &actor{cid: 101, scene: 4, returns: 2}
			snaps := []mobSnap{{cid: a.cid, scene: a.scene, returns: a.returns, zone: "grassland.farm"}}
			s.noteThreat(0, a, 20, 10, false)
			now := uint64(21)
			switch test {
			case "safe":
				snaps[0].safe = true
			case "away":
				snaps[0].zone = "grassland.ravine"
			case "dead":
				snaps[0].returns++
			case "reconnect":
				snaps[0].scene++
			case "gone":
				snaps = nil
			case "timeout":
				now = 80
			}
			if len(s.recentThreat(0, now, "grassland.farm", snaps)) != 0 || len(s.threat) != 0 {
				t.Fatal("invalid threat retained")
			}
		})
	}
}

func TestThreatCandidateSelection(t *testing.T) {
	m := &night.MobActor{Kind: 'R', Zone: "cave.well", HP: 50}
	snaps := []mobSnap{{cid: 1, zone: m.Zone, x: 1, y: 2}, {cid: 2, zone: m.Zone, x: 5}}
	threat := threatWindow{1: {total: 2}, 2: {total: 30}}
	check := func(id int64, blocked func(int, int) bool) {
		t.Helper()
		sn, ok := mobFocus(m, snaps, 1, false, blocked, threat)
		if !ok || sn.cid != id {
			t.Fatalf("got %d want %d", sn.cid, id)
		}
	}
	check(2, nil)
	check(1, func(x, y int) bool { return x == 2 && y == 0 })
	m.Wind = 1
	check(1, nil)
	m.Wind = 0
	threat[1].total = 30
	check(1, nil)
}

func TestFocusPriorityWithCover(t *testing.T) {
	m := &night.MobActor{Kind: 'R', Zone: "cave.well", HP: 100, Chasing: true}
	players := []mobSnap{
		{cid: 5, zone: m.Zone, x: 1},
		{cid: 4, zone: m.Zone, x: 0, y: 4},
		{cid: 3, zone: m.Zone, x: 0, y: -4},
		{cid: 2, zone: m.Zone, x: 3},
		{cid: 1, zone: m.Zone, safe: true},
		{cid: 7, zone: "cave.horn"},
	}
	hits := threatWindow{1: {total: 200}, 7: {total: 300}, 2: {total: 1, tauntUntil: 10}, 3: {total: 20}, 4: {total: 20}}
	wall := func(x, y int) bool { return x == 2 && y == 0 }
	check := func(want, locked int64, marked bool, blocked func(int, int) bool) {
		t.Helper()
		for i := range players {
			p, ok := mobFocus(m, players, locked, marked, blocked, hits)
			if ok != (want != 0) || p.cid != want {
				t.Fatalf("order %d: got %d %t, want %d", i, p.cid, ok, want)
			}
			first := players[0]
			copy(players, players[1:])
			players[len(players)-1] = first
		}
	}
	check(2, 0, false, nil)  // Taunt outranks damage.
	check(3, 0, false, wall) // Unobstructed tie goes to the smaller CID.
	m.Wind = 1
	check(5, 2, true, nil) // A ground marker uses distance, not threat.
	check(4, 4, false, nil)
	check(0, 1, false, nil) // The locked player is in camp.
}

func TestRetiredThreat(t *testing.T) {
	s, _, players := mazeFixture(t)
	a := players[0].act
	s.noteThreat(s.rescue.first, a, 100, 10, false)
	s.installRescue(s.rescue.current)
	if len(s.threat) != 0 {
		t.Fatal("respawned guard inherited threat")
	}
	e := &mazeEvent{}
	s.addEventMob(e, night.Encounter(a.zoneKey, "guard", 'B', 10, 0, true, 24, 8))
	i := e.slots[0]
	s.resolveHit(a, &s.mobs[i], i, 1)
	if s.firstHit[i] == nil || len(s.threat[i]) == 0 || len(s.hitRoster[i]) == 0 {
		t.Fatal("missing guard contribution")
	}
	s.retire(e, 0)
	if len(s.threat)+len(s.firstHit)+len(s.hitRoster) != 0 {
		t.Fatal("recycled slot inherited encounter")
	}
}

// Worst-case contested target. All players landed ten hits in three seconds.
func BenchmarkPublicThreat(b *testing.B) {
	for _, size := range []int{5, 25, 100} {
		b.Run(fmt.Sprintf("%d", size), func(b *testing.B) {
			s := &NxServer{}
			m := &night.MobActor{Kind: 'R', Zone: "cave.well", HP: 100000}
			var snaps []mobSnap
			for i := 1; i <= size; i++ {
				a := &actor{cid: int64(i)}
				snaps = append(snaps, mobSnap{cid: a.cid, zone: m.Zone, x: i%6 + 1})
				for tick := 0; tick < 60; tick += 6 {
					s.noteThreat(0, a, uint64(tick), i, false)
				}
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				hits := s.recentThreat(0, 59, m.Zone, snaps)
				sn, ok := mobFocus(m, snaps, 0, false, nil, hits)
				if !ok || sn.cid != int64(size) {
					b.Fatal(sn.cid)
				}
			}
		})
	}
}
