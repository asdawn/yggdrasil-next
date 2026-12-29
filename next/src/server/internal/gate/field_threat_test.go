package gate

import (
	"fmt"
	"testing"

	"reliquia/server/internal/next/night"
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

func TestRetiredThreat(t *testing.T) {
	s, _, players := mazeFixture(t)
	a := players[0].act
	s.noteThreat(s.rescue.first, a, 100, 10, false)
	s.installRescue(s.rescue.current)
	if len(s.threat) != 0 {
		t.Fatal("respawned guard inherited threat")
	}
	s.noteThreat(0, a, 100, 10, false)
	s.retire(&mazeEvent{slots: []int{0}}, 0)
	if len(s.threat) != 0 {
		t.Fatal("recycled slot inherited threat")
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
