package gate

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/repo"
	"reliquia/server/internal/sim"
	"reliquia/server/internal/wire"
)

func TestMobCacheProjection(t *testing.T) {
	const zone = "wasteland.citadel"
	m := night.MobActor{Zone: zone, Name: "骑将", Kind: 'B', Level: 195, X: 12, Y: 8, HP: 500, Max: 600, Wind: 2, Elite: true,
		Tactic: night.Pillar, AimX: 4, AimY: 7, HomeX: 16, HomeY: 12, After: 8, ObstacleHits: 3}
	s := &NxServer{mobs: []night.MobActor{m}}
	s.freezeMobsAtLocked(1)
	first := s.views[zone]
	if first.rows[0] != "1,12,8,500,600,2,195,B,true,骑将" || first.tells[0] != fmt.Sprintf(",%d,16,12,8", night.Pillar) || first.hits[0] != 3 {
		t.Fatal(first)
	}
	a := &s.mobs[0]
	a.AimX++
	a.Armor++
	a.Chasing = true
	s.freezeMobsAtLocked(2)
	if s.views[zone].revision != first.revision {
		t.Fatal("internal AI changes published")
	}
	a.HomeX++
	s.freezeMobsAtLocked(3)
	if got := s.views[zone]; got.revision != first.revision+1 || got.tells[0] != fmt.Sprintf(",%d,17,12,8", night.Pillar) {
		t.Fatal(got)
	}
	a.ObstacleHits++
	s.freezeMobsAtLocked(4)
	if got := s.views[zone]; got.revision != first.revision+2 || got.hits[0] != 4 || first.hits[0] != 3 {
		t.Fatal(got)
	}
	a.Tactic, a.FaceX, a.FaceY = night.Scales, -1, 0
	s.freezeMobsAtLocked(5)
	if got := s.views[zone]; got.tells[0] != fmt.Sprintf(",%d,11,8,8", night.Scales) {
		t.Fatal(got)
	}
	a.FaceY = 1
	s.freezeMobsAtLocked(6)
	if got := s.views[zone]; got.tells[0] != fmt.Sprintf(",%d,11,9,8", night.Scales) {
		t.Fatal(got)
	}
	a.Zone = "wasteland.throne"
	s.freezeMobsAtLocked(7)
	old, next := s.views[zone], s.views[a.Zone]
	if len(old.rows) != 0 || len(next.rows) != 1 || old.revision != next.revision || first.tells[0] != fmt.Sprintf(",%d,16,12,8", night.Pillar) {
		t.Fatal(old, next, first)
	}
}

func TestMobCacheRetiredSlot(t *testing.T) {
	e := &mazeEvent{MazeEvent: nxstore.MazeEvent{ID: 7, Plan: "0"}}
	s := &NxServer{}
	m := night.MobActor{Zone: e.key(1) + ".hall", Name: "守卫", Kind: 'M', Level: 71, HP: 123, Max: 123}
	s.addEventMob(e, m)
	s.freezeMobsAtLocked(0)
	before := s.views[m.Zone]
	s.retire(e, 0)
	if _, ok := s.views[m.Zone]; ok {
		t.Fatal("stale maze view")
	}
	// Same visible values and EID, with no intervening freeze.
	e = &mazeEvent{MazeEvent: e.MazeEvent}
	s.addEventMob(e, m)
	s.freezeMobsAtLocked(1)
	if v := s.views[m.Zone]; len(v.rows) != 1 || v.rows[0] != before.rows[0] || v.revision <= before.revision {
		t.Fatal(v)
	}
	s.retire(e, 0)
	s.freezeMobsAtLocked(2)
	if _, ok := s.views[m.Zone]; ok {
		t.Fatal("retired zone reappeared")
	}
	m.Zone = "elfwood.post"
	s.addEventMob(&mazeEvent{}, m)
	s.freezeMobsAtLocked(3)
	if len(s.views[m.Zone].rows) != 1 || s.views[m.Zone].rows[0] != before.rows[0] {
		t.Fatal(s.views)
	}
	s.mobs = nil
	s.freezeMobsAtLocked(4)
	if len(s.views[m.Zone].rows) != 0 || len(s.mobKeys) != 0 {
		t.Fatal("stale slot")
	}
}

func TestMobRowEncoding(t *testing.T) {
	for _, m := range []night.MobActor{
		{Kind: 'B', Name: "狱犬", HP: 123, Max: 123, Elite: true, Tactic: night.Pillar, AimX: -8, AimY: 11, HomeX: 2, HomeY: 4},
		{Kind: 255, Name: strings.Repeat("试", 50), HP: 1, Max: 1 << 30, Wind: 23, Level: 200, After: 41, X: 444, Y: 115, ObstacleHits: 255},
	} {
		var v mobView
		v.appendMob(678, mobKey(&m))
		row := fmt.Sprintf("%d,%d,%d,%d,%d,%d,%d,%c,%t,%s", 678, m.X, m.Y, m.HP, m.Max, m.Wind, m.Level, m.Kind, m.Elite, m.Name)
		tell := fmt.Sprintf(",%d,%d,%d,%d", m.Tactic, m.AimX, m.AimY, m.After)
		if v.rows[0] != row || v.tells[0] != tell || v.hits[0] != m.ObstacleHits {
			t.Fatal(v)
		}
	}
}

func TestMobViewFieldFormats(t *testing.T) {
	const zone = "maze.hall"
	var v mobView
	v.revision = 27
	v.appendMob(42, mobViewKey{x: 51, y: 20, hp: 500, max: 1000, wind: 12, level: 45, kind: 'B', elite: true, name: "层主·泥潭巨鳄", aimX: 52, aimY: 21, after: 13, hits: 255})
	const base = "42,51,20,500,1000,12,45,B,true,层主·泥潭巨鳄"
	const tell = base + ",0,52,21,13"
	for _, test := range []struct {
		tactics, collisions bool
		want                string
	}{{false, false, base}, {false, true, base}, {true, false, tell}, {true, true, tell + ",255"}} {
		var expected wire.Builder
		expected.U32(1, 84)
		expected.U32(2, v.revision)
		if err := expected.Str(3, zone); err != nil {
			t.Fatal(err)
		}
		expected.U8(4, 1)
		if err := expected.Str(5, test.want); err != nil {
			t.Fatal(err)
		}
		want, _ := expected.Bytes()
		got, err := v.project(84, zone, test.tactics, test.collisions)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("got %q want %q: %v", got, want, err)
		}
	}
}

func BenchmarkFreezeMobSnapshots(b *testing.B) {
	p, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		b.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		n    int
	}{{"idle", 0}, {"duel", 1}, {"pack", 5}, {"scattered", 20}, {"boss", 0}, {"all", -1}} {
		b.Run(tc.name, func(b *testing.B) {
			s := &NxServer{pack: p, cap: new(sim.Capital)}
			s.primeMobs()
			var update []int
			for j := range s.mobs {
				if tc.name == "boss" && respawnObjective(&s.mobs[j]) {
					s.mobs[j].Hurt(1, s.mobs[j].Max)
				}
				if tc.n >= 0 && len(update) >= tc.n || tc.name == "scattered" && j%27 != 0 {
					continue
				}
				update = append(update, j)
			}
			s.freezeMobsAtLocked(5)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				for _, j := range update {
					s.mobs[j].Wind = (i % 2) + 2
				}
				s.freezeMobsAtLocked(6 + i%700)
			}
			b.ReportMetric(float64(len(s.mobs)), "mobs")
		})
	}
}

func BenchmarkStepEmptyWorld(b *testing.B) {
	p, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		b.Fatal(err)
	}
	s := &NxServer{pack: p, cap: new(sim.Capital)}
	s.primeMobs()
	s.stepMobs()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s.stepMobs()
	}
}
