package gate

import (
	"slices"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/nxstore"
)

func TestDetourAdvice(t *testing.T) {
	s, _, players := mazeFixture(t)
	n, peer := players[0], players[1]
	a := n.act
	for _, tc := range []struct {
		zone   string
		tx, ty int
		pace   byte
		msg    string
	}{
		{"cave.horn", 572, 32, 0, "直路经过牛首卫士出没处。从西营先点(528,96)，到了再点(572,32)。跑步多约25秒。"},
		{"frostvalley.grotto", 567, 32, 1, "直路经过冰晶女王出没处。从西营先点(528,96)，到了再点(567,32)。慢走多约41秒。"},
		{"sands.temple", 762, 32, 0, "直路经过深海守卫出没处。从西营先点(720,96)，到了再点(762,32)。跑步多约25秒。"},
		{"frostvalley.foot", 183, 32, 0, "直路经过路霸出没处。从西营先点(72,80)，到了再点(183,32)。跑步多约25秒。"},
		{"wasteland.lava", 375, 32, 0, "直路经过混沌领主出没处。先点(272,96)，到了再点(375,32)。跑步多约27秒。"},
		{"wasteland.prison", 567, 32, 1, "直路经过刑官出没处。先点(512,96)，到了再点(567,32)。慢走多约43秒。"},
		{"wasteland.citadel", 759, 32, 1, "直路经过骑将出没处。先点(704,96)，到了再点(759,32)。慢走多约40秒。"},
	} {
		a.mapKey, a.zoneKey = parentOf(tc.zone), tc.zone
		a.x, a.y = tc.tx/dataspec.FieldWidth*dataspec.FieldWidth+8, 32
		direct, ok := route(s.terrain(a.mapKey), a.x, a.y, tc.tx, tc.ty, a.mapKey)
		if !ok || len(direct) == 0 {
			t.Fatal("no direct route", tc)
		}
		n.writeSnapshot()
		fieldMoveAtPace(t, n, 2, tc.tx, tc.ty, a.moveOrigin(), tc.pace)
		checkPrivateHint(t, n, 1, "路标", tc.msg)
		if !slices.Equal(a.path, direct) || a.walking != (tc.pace == 1) || len(peer.out) != 0 {
			t.Fatal("route, pace or other player affected", tc)
		}
		a.resetFieldMotion()
		fieldMove(t, n, 2, tc.tx, tc.ty, a.moveOrigin())
		if len(n.out) != 0 || len(peer.out) != 0 {
			t.Fatal("repeat advice", tc)
		}
	}
}

func TestDetourAdviceWindow(t *testing.T) {
	s, _, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.mapKey, a.zoneKey, a.x, a.y = "cave", "cave.horn", 392, 32
	fieldMove(t, n, 2, 572, 32, a.moveOrigin()+1)
	fieldMove(t, n, 4, 572, 32, a.moveOrigin())
	fieldMove(t, n, 2, 528, 96, a.moveOrigin())
	n.offered &^= contract.BitFieldUI
	fieldMove(t, n, 2, 572, 32, a.moveOrigin())
	n.offered |= contract.BitFieldUI
	a.x = 398
	fieldMove(t, n, 2, 572, 32, a.moveOrigin())
	a.x = 392
	// Neither an active dig guard nor the resulting entrance should be
	// mistaken for a clear waypoint. A matching pin on another map is fine.
	e := &mazeEvent{MazeEvent: nxstore.MazeEvent{ID: 91, Site: nxstore.DigSite{Map: "cave", X: 528, Y: 96}}}
	s.mazes[e.ID] = e
	fieldMove(t, n, 2, 572, 32, a.moveOrigin())
	e.Plan = "11"
	fieldMove(t, n, 2, 572, 32, a.moveOrigin())
	if len(n.out) != 0 {
		t.Fatal("unexpected response", len(n.out))
	}
	e.Site.Map = "frostvalley"
	n.writeSnapshot()
	fieldMove(t, n, 2, 572, 34, a.moveOrigin())
	checkPrivateHint(t, n, 1, "路标", "到了再点(572,34)")
}

func TestMountainDetourWindow(t *testing.T) {
	s, _, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.mapKey, a.zoneKey, a.x, a.y = "frostvalley", "frostvalley.foot", 8, 32
	a.level = 76
	fieldMove(t, n, 2, 200, 32, a.moveOrigin())
	a.level = 75
	for _, x := range []int{72, 186, 188} {
		n.adviseDetour(x, 32)
	}
	n.adviseDetour(200, 33)
	e := &mazeEvent{MazeEvent: nxstore.MazeEvent{ID: 91, Site: nxstore.DigSite{Map: "frostvalley", X: 84, Y: 80}}}
	s.mazes[e.ID] = e
	fieldMove(t, n, 2, 183, 32, a.moveOrigin())
	if len(n.out) != 0 {
		t.Fatal("misleading detour")
	}
	delete(s.mazes, e.ID)
	n.writeSnapshot()
	fieldMoveAtPace(t, n, 2, 200, 32, a.moveOrigin(), 1)
	checkPrivateHint(t, n, 1, "路标", "直路经过路霸出没处。从西营先点(72,80)，到了再选雪原西营(200,32)。慢走多约41秒。")
	fieldMove(t, n, 2, 183, 32, a.moveOrigin())
	if len(n.out) != 0 || len(players[1].out) != 0 {
		t.Fatal("repeated or public advice")
	}
}

func TestLavaDetourWindow(t *testing.T) {
	s, _, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.mapKey, a.zoneKey, a.x, a.y = "wasteland", "wasteland.lava", 207, 32
	n.adviseDetour(392, 33)
	n.adviseDetour(272, 96)
	n.adviseDetour(383, 32)
	n.offered &^= contract.BitFieldUI
	n.adviseDetour(392, 32)
	n.offered |= contract.BitFieldUI
	s.mazes[91] = &mazeEvent{MazeEvent: nxstore.MazeEvent{ID: 91, Site: nxstore.DigSite{Map: "wasteland", X: 284, Y: 96}}}
	n.adviseDetour(392, 32)
	delete(s.mazes, 91)
	for _, p := range [][2]int{{194, 32}, {213, 32}, {207, 26}, {207, 38}} {
		a.x, a.y = p[0], p[1]
		n.adviseDetour(392, 32)
	}
	if len(n.out) != 0 {
		t.Fatal("unexpected detour")
	}
	a.x, a.y = 207, 32
	n.writeSnapshot()
	direct, ok := route(s.terrain(a.mapKey), 207, 32, 392, 32, a.mapKey)
	if !ok {
		t.Fatal("missing prison route")
	}
	fieldMoveAtPace(t, n, 2, 392, 32, a.moveOrigin(), 1)
	checkPrivateHint(t, n, 1, "路标", "直路经过混沌领主出没处。先点(272,96)，到了再选地下监牢西营(392,32)。慢走多约43秒。")
	if !a.walking || !slices.Equal(a.path, direct) {
		t.Fatal("pace or path changed")
	}
	fieldMove(t, n, 2, 375, 32, a.moveOrigin())
	if len(n.out) != 0 || len(players[1].out) != 0 {
		t.Fatal("repeated or public detour")
	}
}

func TestLateFieldDetour(t *testing.T) {
	s, _, players := mazeFixture(t)
	n, a := players[0], players[0].act
	for _, tc := range []struct {
		zone, text       string
		start, via, dest int
	}{
		{"wasteland.prison", "直路经过刑官出没处。先点(512,96)，到了再选中央要塞西营(584,32)。慢走多约43秒。", 400, 512, 584},
		{"wasteland.citadel", "直路经过骑将出没处。先点(704,96)，到了再选王座厅西营(776,32)。慢走多约40秒。", 592, 704, 776},
	} {
		a.mapKey, a.zoneKey, a.x, a.y = "wasteland", tc.zone, tc.start, 32
		a.resetFieldMotion()
		fieldMoveAtPace(t, n, 2, tc.dest, 32, a.moveOrigin(), 0)
		if a.walking || len(n.out) != 0 {
			t.Fatal("unwanted detour while running")
		}
		a.resetFieldMotion()
		a.x = tc.start + 6
		fieldMoveAtPace(t, n, 2, tc.dest, 32, a.moveOrigin(), 1)
		a.resetFieldMotion()
		a.x = tc.start
		n.adviseDetour(tc.dest, 33)
		s.mazes[91] = &mazeEvent{MazeEvent: nxstore.MazeEvent{ID: 91, Site: nxstore.DigSite{Map: a.mapKey, X: tc.via, Y: 96}}}
		fieldMoveAtPace(t, n, 2, tc.dest, 32, a.moveOrigin(), 1)
		delete(s.mazes, 91)
		if len(n.out) != 0 {
			t.Fatal("unexpected detour outside window or near dig")
		}
		a.resetFieldMotion()
		n.writeSnapshot()
		direct, ok := route(s.terrain(a.mapKey), a.x, a.y, tc.dest, 32, a.mapKey)
		if !ok {
			t.Fatal("no route", tc.zone)
		}
		fieldMoveAtPace(t, n, 2, tc.dest, 32, a.moveOrigin(), 1)
		checkPrivateHint(t, n, 1, "路标", tc.text)
		if !a.walking || !slices.Equal(a.path, direct) {
			t.Fatal("pace or path changed", tc.zone)
		}
		fieldMoveAtPace(t, n, 2, tc.dest-17, 32, a.moveOrigin(), 1)
		if len(n.out) != 0 || len(players[1].out) != 0 {
			t.Fatal("repeat or public detour")
		}
	}
}

func TestLavaDetourTerrain(t *testing.T) {
	s := &NxServer{pack: atlasPack(t)}
	s.primeMobs()
	const key = "wasteland"
	var threats []night.MobActor
	for _, m := range s.mobs {
		if m.Zone == "wasteland.lava" && (m.WorldBoss || m.Name == "熔卫") {
			threats = append(threats, m)
		}
	}
	if len(threats) != 2 {
		t.Fatal("missing lava threats", len(threats))
	}
	leg := func(x, y, tx, ty int, alert bool) int {
		t.Helper()
		path, ok := route(s.terrain(key), x, y, tx, ty, key)
		if !ok || len(path) == 0 {
			t.Fatal("unreachable", x, y, tx, ty)
		}
		cost := 0
		seen := [2]bool{}
		for _, step := range path {
			cost += step.cost
			for i, m := range threats {
				seen[i] = seen[i] || m.CanFocus(step.x, step.y, nil)
			}
		}
		if seen != [2]bool{alert, alert} {
			t.Fatal("unexpected lava aggro", x, y, tx, ty, seen)
		}
		return cost
	}
	for _, tx := range []int{375, 392} {
		tail := leg(272, 96, tx, 32, false)
		for _, x := range []int{200, 207} {
			extra := leg(x, 32, 272, 96, false) + tail - leg(x, 32, tx, 32, true)
			if extra < 26*20*stepMilli || extra > 28*20*stepMilli || extra < 41*20*walkMilli || extra > 45*20*walkMilli {
				t.Fatal("lava detour changed", x, tx, extra)
			}
		}
	}
}

func TestDetourTerrain(t *testing.T) {
	s := &NxServer{pack: atlasPack(t)}
	s.primeMobs()
	for _, tc := range []struct {
		zone, nextZone, elite                          string
		turnX, turnY, runMin, runMax, walkMin, walkMax int
	}{
		{"cave.horn", "", "", 144, 96, 24, 26, 39, 42},
		{"frostvalley.grotto", "", "", 144, 96, 24, 26, 39, 42},
		{"sands.temple", "", "", 144, 96, 24, 26, 39, 42},
		{"frostvalley.foot", "frostvalley.drift", "路霸", 72, 80, 24, 26, 39, 42},
		{"wasteland.prison", "wasteland.citadel", "刑官", 128, 96, 25, 28, 41, 45},
		{"wasteland.citadel", "wasteland.throne", "骑将", 128, 96, 24, 26, 38, 42},
	} {
		zone := tc.zone
		mi := slices.IndexFunc(s.mobs, func(m night.MobActor) bool {
			if m.Zone != zone {
				return false
			}
			if tc.elite != "" {
				return m.Elite && m.Name == tc.elite
			}
			return m.WorldBoss
		})
		if mi < 0 {
			t.Fatal("missing route hazard", zone)
		}
		enemy := s.mobs[mi]
		base := enemy.X / dataspec.FieldWidth * dataspec.FieldWidth
		key := parentOf(zone)
		vx, vy := base+tc.turnX, tc.turnY
		destinations := []int{dataspec.EastCamp, 186, 188}
		if tc.nextZone != "" {
			destinations = []int{dataspec.EastCamp, 200}
		}
		leg := func(x, y, tx, ty int, alert bool) int {
			t.Helper()
			path, ok := route(s.terrain(key), x, y, tx, ty, key)
			if !ok || len(path) == 0 {
				t.Fatal("unreachable", zone, x, y, tx, ty)
			}
			total, near := 0, false
			for _, step := range path {
				if zoneAt(key, step.x, step.y) != zone && !(tc.nextZone != "" && tx == base+200 && zoneAt(key, step.x, step.y) == tc.nextZone) {
					t.Fatal("left zone", zone, step)
				}
				total += step.cost
				near = near || enemy.CanFocus(step.x, step.y, nil)
			}
			if near != alert {
				t.Fatal("unexpected initial sight", zone, x, y, tx, ty, near)
			}
			return total
		}
		first := leg(base+8, 32, vx, vy, false)
		for _, dest := range destinations {
			direct := leg(base+8, 32, base+dest, 32, true)
			extra := first + leg(vx, vy, base+dest, 32, false) - direct
			run, walk := extra/stepMilli/20, extra/walkMilli/20
			if run < tc.runMin || run > tc.runMax || walk < tc.walkMin || walk > tc.walkMax {
				t.Fatal("extra travel seconds", zone, dest, run, walk)
			}
		}
	}
}
