package gate

import (
	"os"
	"path/filepath"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/repo"
	"reliquia/server/internal/sim"
	"reliquia/server/internal/wire"
)

func atlasPack(t *testing.T) *dataspec.NextPack {
	t.Helper()
	p, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFullAtlas(t *testing.T) {
	p := atlasPack(t)
	s := &NxServer{pack: p, cap: new(sim.Capital)}
	s.primeMobs()
	if len(atlas.Floors) != 10 || len(atlas.Bosses) != 5 || len(s.mobs) != len(night.Populate())+5+30 {
		t.Fatal("incomplete atlas", len(s.mobs))
	}
	zones := map[string]bool{}
	for _, m := range s.mobs {
		k := parentOf(m.Zone)
		if !s.walkable(k, m.X, m.Y) || zoneAt(k, m.X, m.Y) != m.Zone {
			t.Fatal("bad spawn", m.Zone, m.X, m.Y)
		}
		if _, ok := route(s.terrain(k), m.X/dataspec.FieldWidth*dataspec.FieldWidth+8, 32, m.X, m.Y, k); !ok {
			t.Fatal("no route", m.Name, m.Zone)
		}
		zones[m.Zone] = true
	}
	if len(zones) != 24 {
		t.Fatal("missing hunt", len(zones))
	}
	for i, f := range atlas.Floors {
		points := [][2]int{f.Ready, f.Exit}
		points = append(points, f.Points...)
		a, b := actor{mapKey: "tower", job: 2, sex: 2, level: 160}, actor{mapKey: "tower"}
		a.changeFloor(i + 1)
		b.changeFloor(i + 1)
		for _, r := range []*towerRun{a.climb, b.climb} {
			expected := r.remaining()
			r.ready = true
			for ; r.age <= 160; r.age++ {
				r.wave()
			}
			if len(r.mobs) == 0 || len(r.mobs) != expected || r.remaining() != expected {
				t.Fatal("bad waves", f.Key, expected)
			}
		}
		for _, m := range a.climb.mobs {
			points = append(points, [2]int{m.X, m.Y})
		}
		for _, v := range points {
			if _, ok := route(f.grid, f.Spawn[0], f.Spawn[1], v[0], v[1], "tower"); !ok {
				t.Fatal("bad point", f.Key, v)
			}
		}
		m := a.climb.mobs[0]
		a.x, a.y = m.X, m.Y
		dmg, _, _, _, _, _, _ := s.strike(&a, night.B, 5000, false, 1)
		if dmg <= 0 || a.climb.mobs[0].HP >= m.HP || b.climb.mobs[0].HP != m.HP || s.mobs[0].HP != s.mobs[0].Max {
			t.Fatal("private fight", f.Key, dmg)
		}
		a.changeFloor(0)
		if a.zoneKey != "tower.camp" || a.climb != nil || a.x != 48 || a.y != 32 {
			t.Fatal("camp reset")
		}
	}
}
func TestQuarryAdvice(t *testing.T) {
	s, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	// Real quarry spawn, one hit short of the next hunting window.
	a.x, a.y = 407, 32
	a.zoneKey = zoneAt(a.mapKey, a.x, a.y)
	var eid uint32
	spider := false
	for i := range s.mobs {
		m := &s.mobs[i]
		if m.Zone == "grassland.quarry" && m.X == 408 && m.Y == 32 {
			eid = uint32(i + 1)
			m.HP = 1
		}
		if m.Zone == "cave.well" && m.X == 48 && m.Y == 15 && m.Level == 27 && m.Name == "幼蛛" {
			spider = true
		}
	}
	to, exit := walkExit("grassland", 572, 32)
	if eid == 0 || !spider || !exit || to != (gateLink{"cave", 8, 32}) || !campAt(to.toMap, to.toX, to.toY) {
		t.Fatal("route changed", eid, spider, to)
	}
	if _, ok := route(s.terrain("grassland"), a.x, a.y, 572, 32, a.mapKey); !ok {
		t.Fatal("quarry exit blocked")
	}
	if _, ok := route(s.terrain("cave"), 8, 32, 48, 15, "cave"); !ok {
		t.Fatal("spider nest blocked")
	}
	tr, err := db.Train(a.cid, progress.Reward{XP: progress.Total(24) - 2})
	if err != nil {
		t.Fatal(err)
	}
	a.setTraining(tr)
	n.writeSnapshot()
	if !n.trainField(progress.Reward{XP: 1}, nil, nil) || a.level != 23 {
		t.Fatal("bad level", a.level)
	}
	checkPrivateHint(t, n, 0, "练级", "")
	sendFieldAction(t, n, eid, 0)
	if a.level != 24 || s.mobs[eid-1].HP != 0 {
		t.Fatal("failed to level", a.level)
	}
	checkPrivateHint(t, n, 1, "练级", "东口(572,32)去西井，(48,15)有27级幼蛛")
	if !n.trainField(progress.Reward{XP: 1}, nil, nil) {
		t.Fatal("second kill")
	}
	checkPrivateHint(t, n, 0, "练级", "")

	other := players[1]
	checkPrivateHint(t, other, 0, "练级", "")
	a = other.act
	tr, err = db.Train(a.cid, progress.Reward{XP: progress.Total(29)})
	if err != nil {
		t.Fatal(err)
	}
	a.setTraining(tr)
	other.writeSnapshot()
	if !other.trainField(progress.Reward{XP: 1}, nil, nil) {
		t.Fatal("farm")
	}
	a.x, a.zoneKey = 407, "grassland.quarry"
	other.offered &^= contract.BitFieldUI
	if !other.trainField(progress.Reward{XP: 1}, nil, nil) {
		t.Fatal("legacy")
	}
	other.offered |= contract.BitFieldUI
	if !other.trainField(progress.Reward{Practice: true}, nil, nil) {
		t.Fatal("nonlethal")
	}
	checkPrivateHint(t, other, 0, "练级", "")
	if !other.trainField(progress.Reward{XP: 1}, nil, nil) || a.level != 29 {
		t.Fatal("last level")
	}
	checkPrivateHint(t, other, 1, "练级", "西井")
}

func TestQuarrySkillPriority(t *testing.T) {
	n, _ := heroFieldFixture(t)
	checkSkillNotice(t, n, 1, "")
	a := n.act
	a.x, a.y, a.zoneKey = 407, 32, "grassland.quarry"
	if !n.trainField(progress.Reward{XP: (progress.Total(24) + 1) / 2}, nil, nil) || a.level != 24 {
		t.Fatal(a.training)
	}
	checkSkillNotice(t, n, 11, "第2、4招")
	if !n.trainField(progress.Reward{XP: 1}, nil, nil) {
		t.Fatal("next kill")
	}
	checkPrivateHint(t, n, 1, "练级", "西井")
}

func TestShoalGateAdvice(t *testing.T) {
	_, db, players := mazeFixture(t)
	n, other := players[0], players[1]
	for _, tc := range []struct {
		level  int
		from   string
		legacy bool
		want   int
	}{
		{1, "greenmarch", false, 1},
		{74, "greenmarch", false, 1},
		{75, "greenmarch", false, 0},
		{110, "greenmarch", false, 0},
		{200, "greenmarch", false, 0},
		{1, "greenmarch", true, 0},
		{1, "tower", false, 0},
		{20, "sands", false, 1},
		{21, "sands", false, 0},
		{1, "sands", true, 0},
	} {
		n.offered = contract.SupportedCaps
		if tc.legacy {
			n.offered &^= contract.BitFieldUI
		}
		a := n.act
		a.mapKey, a.level = tc.from, tc.level
		to := gateLink{"sands", 8, 32}
		if tc.from == "sands" {
			to = gateLink{"greenmarch", 183, 32}
		}
		n.travel(to)
		p, err := db.Person(a.cid)
		if err != nil || p.MapKey != to.toMap || p.X != to.toX || p.Y != to.toY || !campAt(a.mapKey, a.x, a.y) {
			t.Fatal(tc, p, err)
		}
		notices := 0
		for len(n.out) > 0 {
			f, _, err := wire.Decode(<-n.out)
			if err != nil {
				t.Fatal(err)
			}
			if f.ID == wire.MsgText {
				notices++
			}
		}
		if notices != tc.want || len(other.out) != 0 {
			t.Errorf("%+v notices=%d peer=%d", tc, notices, len(other.out))
		}
	}
	eligible := [2]int{}
	for _, m := range night.Populate() {
		if parentOf(m.Zone) != "sands" {
			continue
		}
		for i := range eligible {
			if progress.FieldXP(74+i, m.Level, m.Elite) > 0 {
				eligible[i]++
			}
		}
	}
	if eligible != [2]int{0, 3} {
		t.Fatalf("level 74/75 eligible targets %v", eligible)
	}
}

func TestReturnToLowLevelHunts(t *testing.T) {
	for _, tc := range [][3]int{{120, 120, 100}, {120, 100, 100}, {120, 99, 96}, {120, 90, 60}, {120, 80, 25}, {180, 1, 25}} {
		if hit := levelDamage(100, tc[0], tc[1]); hit != tc[2] || levelDamage(0, tc[0], tc[1]) != 0 {
			t.Fatal(tc, hit)
		}
	}
	if canEquip(1076060, 1, 59, 11) || canEquip(1076060, 1, 60, 8) || !canEquip(1076060, 1, 60, 11) {
		t.Fatal("cloak slot")
	}
}
func TestBlessingAndFinishers(t *testing.T) {
	priest := actor{job: 4, cid: 9, hp: 100, maxHP: 100, charge: 5, x: 1, y: 2, zoneKey: "cave.horn"}
	b := priest.blessingFor(406, strikePower{spent: 5})
	peer := actor{cid: 10, x: 7, y: 2, zoneKey: priest.zoneKey, hp: 55, maxHP: 100}
	if b.apply(&priest) || !b.apply(&peer) || peer.hp != 67 || peer.barrier != 5 {
		t.Fatal("blessing")
	}
	peer.x++
	if b.apply(&peer) {
		t.Fatal("outside radius")
	}
	peer.x--
	peer.climb = &towerRun{number: 1}
	if b.apply(&peer) {
		t.Fatal("private room")
	}
	peer.climb = nil
	peer.zoneKey = "cave.gallery"
	if b.apply(&peer) {
		t.Fatal("other region")
	}
	for _, test := range [][3]int{{4, 401, 406}, {5, 501, 505}, {6, 601, 606}} {
		a := actor{job: test[0], hp: 100, maxHP: 100}
		row, _ := night.SkillOf(test[2])
		a.rally(test[1], 1, 1, strikePower{})
		base := a.empowered(row)
		if a.charge != 1 || a.previewCoeff(row.ID, base.Coeff) <= row.Coeff {
			t.Fatal("charge", test)
		}
		_, p := a.commitStrike(row.ID, base.Coeff)
		a.rally(test[2], 2, 1, p)
		if a.charge != 0 {
			t.Fatal("finisher", test)
		}
	}
}
func TestSixSlots(t *testing.T) {
	for _, j := range []int{1, 2, 3, 4, 5, 6, 90} {
		a := actor{job: j, level: 1}
		if learnedMask(&a) != 1 {
			t.Fatal(j, "starter skills", learnedMask(&a))
		}
		a.level = 200
		a.hunt.Book2, a.hunt.Book3, a.hunt.Book4 = true, true, true
		if j != 90 {
			if learnedMask(&a) != 15 {
				t.Fatal(j, "premature mastery", learnedMask(&a))
			}
			a.advances = 16
			if learnedMask(&a) != 31 {
				t.Fatal(j, "elfwood mastery", learnedMask(&a))
			}
			a.advances |= 32
			if bookMask(&a) != 63 {
				t.Fatal(j, "missing milestone")
			}
		}
		if learnedMask(&a) != 63 {
			t.Fatal(j, "missing skill", learnedMask(&a))
		}
		for i := 1; i <= 6; i++ {
			row, ok := night.SkillOf(j*100 + i)
			if !ok || row.No != i || len(row.Segs) == 0 || row.Coeff <= 0 {
				t.Fatal("incomplete skill", j, i)
			}
		}
	}
}

// Replay each anchor in spawning order, retaining vitals and cooldowns between
// groups. This isolates combat from travel, plate timing and optional summons.
func TestEncounterLab(t *testing.T) {
	if os.Getenv("BALANCE_OUT") == "" {
		t.Skip("encounter lab")
	}
	p := atlasPack(t)
	columns := []string{"zone", "name", "level", "card", "enemies", "runs", "wins", "deaths", "timeouts", "meanSeconds"}
	solo := labCSV(t, "encounters", columns...)
	paired := labCSV(t, "paired", columns...)
	short := labCSV(t, "undergeared", columns...)
	footwork := labCSV(t, "footwork", "zone", "name", "card", "gear", "runs", "wins", "deaths", "timeouts", "meanSeconds", "warnings", "sidesteps")
	s := &NxServer{pack: p}
	run := func(write func(...any), lowGear, dodge bool, zone, name string, level, number int, packs [][]night.MobActor) {
		total := 0
		for _, pack := range packs {
			total += len(pack)
		}
		const attempts = 60
		gear := level
		if lowGear {
			gear = level * 7 / 10
		}
		for _, card := range fieldCards {
			var ev *bossEvasion
			if dodge {
				key := parentOf(zone)
				ev = &bossEvasion{key: key, grid: s.terrain(key)}
			}
			wins, downs, aborts, ticks := 0, 0, 0, 0
			for seed := 0; seed < attempts; seed++ {
				e := labSetup(p.Runes, card, level, gear, 60, 0, int64(470113+seed*37))
				if lowGear {
					e.a.pots.HPUntil = 100000
					e.a.pots.MPUntil = 100000
				}
				if ev != nil {
					ev.skip = seed%2 == 0
					e.evasion = ev
				}
				e.a.zoneKey = zone
				if number > 0 {
					e.a.climb = &towerRun{number: number}
				}
				e.policy = seed % 3
				for _, pack := range packs {
					e.fight(pack, true)
					if e.downs+e.aborts > 0 {
						break
					}
				}
				if e.kills == total && e.downs+e.aborts == 0 {
					wins++
				}
				downs += e.downs
				aborts += e.aborts
				// Death ends the encounter. Do not include the 20 s return to
				// camp that the full-hour circuit charges after a defeat.
				ticks += e.now - 400*e.downs
			}
			if wins+downs+aborts != attempts {
				t.Fatal("incomplete fight", name, card)
			}
			mean := float64(ticks) / (20 * attempts)
			if ev != nil {
				write(zone, name, card, gear, attempts, wins, downs, aborts, mean, ev.warnings, ev.steps)
			} else {
				write(zone, name, level, card, total, attempts, wins, downs, aborts, mean)
			}
		}
	}
	for _, b := range atlas.Bosses {
		run(solo, false, false, b.Zone, b.Name, b.Level, 0, [][]night.MobActor{{b.spawnWild()}})
		pack := []night.MobActor{b.spawnWild()}
		for _, m := range night.Populate() {
			if m.Zone == b.Zone && m.Elite && cheb(m.X, m.Y, b.X, b.Y) <= 5 {
				// The player has pulled the nearest elite into the boss fight.
				m.X, m.Y = b.X+1, b.Y
				pack = append(pack, m)
			}
		}
		if len(pack) < 2 {
			t.Fatal("no neighbour to pull", b.Name)
		}
		packs := [][]night.MobActor{pack}
		run(paired, false, false, b.Zone, b.Name, b.Level, 0, packs)
		run(short, true, false, b.Zone, b.Name, b.Level, 0, packs)
		run(footwork, false, true, b.Zone, b.Name, b.Level, 0, packs)
		run(footwork, true, true, b.Zone, b.Name, b.Level, 0, packs)
	}
	for i, f := range atlas.Floors {
		r := towerRun{number: i + 1, ready: true}
		var packs [][]night.MobActor
		for ; r.age <= 160; r.age++ {
			before := len(r.mobs)
			r.wave()
			for _, a := range f.Anchors {
				if a.Tick != r.age || a.Solo == 0 {
					continue
				}
				packs = append(packs, r.mobs[before:before+a.Solo])
				before += a.Solo
			}
		}
		run(solo, false, false, f.Key, f.Name, f.Level, i+1, packs)
	}
}

// React to alternate boss warnings, splitting the first dodge evenly by seed.
// Twelve ticks before impact, the shortest warning has already allowed six
// ticks of reaction and eight to cross a diagonal at the normal movement rate.
type bossEvasion struct {
	key             string
	grid            *dataspec.TerrainGrid
	skip            bool
	warnings, steps int
}

func (ev *bossEvasion) step(a *actor, mobs []night.MobActor) bool {
	b := &mobs[0]
	if b.HP <= 0 || !b.WorldBoss || b.Wind != 12 {
		return false
	}
	ev.warnings++
	ev.skip = !ev.skip
	if ev.skip || !b.SlamHits(a.x, a.y, nil) {
		return false
	}
	// Prefer maintaining attack distance, with a walkable diagonal exit
	// when the cross reaches the four neighbouring cells.
	x, y := a.x, a.y
	goal, best := cheb(x, y, b.X, b.Y), 2
	for _, d := range [...][2]int{{0, 1}, {0, -1}, {-1, 0}, {1, 0}, {1, 1}, {-1, -1}, {1, -1}, {-1, 1}} {
		nx, ny := a.x+d[0], a.y+d[1]
		if zoneAt(ev.key, nx, ny) != a.zoneKey || b.SlamHits(nx, ny, nil) {
			continue
		}
		occupied := false
		for _, m := range mobs {
			if m.HP > 0 && m.X == nx && m.Y == ny {
				occupied = true
				break
			}
		}
		dist := cheb(nx, ny, b.X, b.Y)
		delta := max(dist-goal, goal-dist)
		if occupied || delta >= best {
			continue
		}
		if _, ok := movementGrid(ev.grid, ev.key).straight(a.x, a.y, nx, ny, nil); ok {
			x, y, best = nx, ny, delta
		}
	}
	if best == 2 {
		return false
	}
	a.x, a.y = x, y
	ev.steps++
	return true
}
