package gate

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"reliquia/server/internal/contract"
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

func TestMobCacheRetireBorrowedSlot(t *testing.T) {
	// A wild event ends, then its slot hosts a short-lived maze, all
	// before the next tick. The last published row was in the wild.
	s := &NxServer{}
	wild := &mazeEvent{MazeEvent: nxstore.MazeEvent{ID: 6}}
	m := night.MobActor{Zone: "elfwood.post", Name: "守卫", Kind: 'M', HP: 1, Max: 1}
	s.addEventMob(wild, m)
	s.freezeMobsAtLocked(0)
	s.retire(wild, 0)
	maze := &mazeEvent{MazeEvent: nxstore.MazeEvent{ID: 7, Plan: "0"}}
	m.Zone = maze.key(1) + ".hall"
	s.addEventMob(maze, m)
	s.retire(maze, 0)
	s.freezeMobsAtLocked(1)
	if v := s.views["elfwood.post"]; len(v.rows) != 0 || v.revision != 2 {
		t.Fatal("stale public row after a borrowed slot was retired", v)
	}
	if _, ok := s.views[m.Zone]; ok {
		t.Fatal("retired floor published")
	}
}

func TestMobCacheRetainedObjectives(t *testing.T) {
	first := atlas.Bosses[0].spawnWild()
	s := &NxServer{mobs: []night.MobActor{first}}
	s.freezeMobsAtLocked(0)
	old := s.views[first.Zone]
	start := old.objectives[0]
	// Leave spare capacity, as if a reader still held a longer view.
	sentinel := respawnView{eid: 99}
	prior := []respawnView{start, sentinel}
	old.objectives = prior[:1]
	s.views[first.Zone] = old
	second := first
	second.Name = "同区目标"
	second.Hurt(1, second.Max)
	s.mobs = append(s.mobs, second)
	s.freezeMobsAtLocked(1)
	both := s.views[first.Zone]
	if len(both.objectives) != 2 || both.objectives[1].left != 900 || both.revision != old.revision || prior[1] != sentinel {
		t.Fatal("new clock changed a published snapshot", prior, both)
	}
	s.freezeMobsAtLocked(2)
	now := s.views[first.Zone]
	if both.objectives[1].left != 900 || now.objectives[1].left != 899 || now.revision != old.revision {
		t.Fatal("timer advanced a row or an old clock", both, now)
	}
	s.mobs = s.mobs[:1]
	s.mobs[0].Hurt(3, first.Max)
	s.freezeMobsAtLocked(3)
	end := s.views[first.Zone]
	if len(end.rows) != 0 || len(end.objectives) != 1 || !end.objectives[0].dead || end.revision != old.revision+1 ||
		old.objectives[0] != start || now.objectives[0] != start || len(now.rows) != 1 || now.rows[0] != old.rows[0] {
		t.Fatal("bad death snapshot", old, now, end)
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

func TestMobViewHiddenChanges(t *testing.T) {
	s := &NxServer{pack: atlasPack(t)}
	s.primeMobs()
	var boss night.MobActor
	for _, m := range s.mobs {
		if respawnObjective(&m) && m.Slam() {
			boss = m
			break
		}
	}
	if boss.HP == 0 {
		t.Fatal("missing slam boss")
	}
	a := &actor{scene: 12, hp: 1, zoneKey: boss.Zone, mapKey: parentOf(boss.Zone), x: boss.X - 6, y: boss.Y}
	n := &nxConn{s: s, act: a, offered: contract.SupportedCaps, out: make(chan []byte, 16)}
	s.mobs = nil
	for i := 0; i < mobPageLimit+1; i++ {
		s.mobs = append(s.mobs, night.Encounter(boss.Zone, "守卫", 'M', 20, i, false, a.x, a.y))
	}
	s.mobs = append(s.mobs, boss)
	eid := uint32(len(s.mobs))
	m := &s.mobs[eid-1]
	var serial uint32
	page := func(hasBoss bool) {
		t.Helper()
		frame := spawnFrame(t, n, wire.MsgMobView)
		fs, err := wire.Parse(frame.Body)
		if err != nil {
			t.Fatal(err)
		}
		rev, ok := wire.U32(fs[1])
		if !ok || rev <= serial {
			t.Fatal("revision", serial, rev)
		}
		serial = rev
		found := false
		for _, f := range fs[4:] {
			row, _ := wire.Str(f)
			found = found || strings.HasPrefix(row, fmt.Sprintf("%d,", eid))
		}
		if found != hasBoss {
			t.Fatal("boss warning", found, hasBoss)
		}
	}
	idle := func() {
		t.Helper()
		if len(n.out) > 0 || a.mobSerial != serial {
			t.Fatal("hidden change resent a page", len(n.out), serial, a.mobSerial)
		}
	}
	step := func(tick int) { s.freezeMobsAtLocked(tick); n.sendMobViewLocked() }
	step(0)
	page(false)
	requireSpawn(t, n, boss, eid, spawnAlive, 0)
	m.HP--
	step(0)
	idle()
	a.x++
	step(0)
	page(false)
	m.Wind, m.AimX, m.AimY = 2, a.x, a.y
	step(0)
	page(true)
	m.Wind = 1
	step(0)
	page(true)
	m.Wind = 0
	step(0)
	page(false)
	m.Hurt(0, m.Max)
	step(0)
	requireSpawn(t, n, boss, eid, spawnWaiting, 900)
	idle()
	s.mobs[mobPageLimit].HP--
	step(20)
	requireSpawn(t, n, boss, eid, spawnWaiting, 880)
	idle()
	s.mobs[0].ObstacleHits++
	step(20)
	page(false)
	a.lastMobZone = ""
	step(20)
	page(false)
	requireSpawn(t, n, boss, eid, spawnWaiting, 880)
	idle()
}

func TestMobPagePriorityAndOrder(t *testing.T) {
	const count = 80
	v := mobView{revision: 77}
	for i := range count {
		v.rows = append(v.rows, fmt.Sprintf("%03d,0,0,12,12,0,45,M,false,守卫", i+1))
		v.tells = append(v.tells, fmt.Sprintf(",0,%02d,0,0", i))
		v.hits = append(v.hits, byte(i))
		v.positions = append(v.positions, [2]int{3, 3})
		v.rowBytes += v.rowSize(i)
	}
	check := func(page mobView, indices []int) {
		t.Helper()
		if len(page.rows) != len(indices) || page.revision != v.revision {
			t.Fatalf("rows=%d want=%d rev=%d", len(page.rows), len(indices), page.revision)
		}
		for i, j := range indices {
			if page.rows[i] != v.rows[j] || page.tells[i] != v.tells[j] || page.hits[i] != v.hits[j] {
				t.Fatalf("row %d got %d want %d", i, page.hits[i], j)
			}
		}
		if _, err := page.project(8, "cave.well", true, true); err != nil {
			t.Fatal(err)
		}
	}
	// Two distant threats and a closer idle mob displace the last
	// three tied rows. A threat on a different cell has no priority.
	v.positions[70] = [2]int{1, 1}
	v.positions[78], v.positions[79] = [2]int{9, 9}, [2]int{9, 9}
	v.locks = []mobLock{{row: 77, x: 1, y: 1, ticks: 1}, {row: 78, ticks: 8}, {row: 79, ticks: 2}}
	page := v.nearby(0, 0)
	want := []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 70, 78, 79}
	check(page, want)
	_ = v.nearby(9, 9)
	check(page, want)

	v.locks = nil
	v.rowBytes = 0
	for i := range v.rows {
		v.rows[i] += strings.Repeat("界", 40)
		v.rowBytes += v.rowSize(i)
		v.locks = append(v.locks, mobLock{row: i, ticks: count - i})
	}
	// The nearest deadline wins even when the byte budget is tighter
	// than the row count. Output still follows the original EID order.
	want = nil
	for i := count - mobPageBytes/v.rowSize(0); i < count; i++ {
		want = append(want, i)
	}
	check(v.nearby(0, 0), want)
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
