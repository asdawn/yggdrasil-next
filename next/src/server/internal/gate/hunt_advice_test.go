package gate

import (
	"slices"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
)

func TestHuntAdvice(t *testing.T) {
	s, db, players := mazeFixture(t)
	n, peer := players[0], players[1]
	a := n.act
	tr, err := db.Train(a.cid, progress.Reward{XP: progress.Total(30)})
	if err != nil {
		t.Fatal(err)
	}
	a.setTraining(tr)
	a.x, a.y = 24, 32
	n.writeSnapshot()
	a.hp, a.mp = a.maxHP, a.maxMP
	for i, lv := range []int{1, 1, 5, 1, 1, 1, 1, 1, 1, 1} {
		a.swing, a.busyUntil = night.Swing{}, 0
		m := leapMob(25, 32)
		m.Level, m.HP = lv, 1
		s.mobs = []night.MobActor{m}
		skill, want, message := uint32(0), 0, ""
		if i == 5 {
			skill, want, message = 101, 1, "单杀1级怪无经验。先走本图出口(572,32)。回廊(216,32)有30级甲虫。"
		}
		before := a.training.XP
		attackBoss(t, n, 1, skill)
		if got := a.training.XP - before; got != progress.FieldXP(a.level, lv, false) || s.mobs[0].HP != 0 {
			t.Fatalf("kill %d: xp=%d hp=%d", i, got, s.mobs[0].HP)
		}
		checkPrivateHint(t, n, want, "练级", message)
		checkPrivateHint(t, peer, 0, "练级", "")
	}
}

func TestHuntAdviceRules(t *testing.T) {
	a := &actor{cid: 1, job: 90, level: 30, zoneKey: "grassland.farm"}
	n := &nxConn{act: a, offered: contract.SupportedCaps}
	hit := landHit{killed: true, level: 1}
	check := func(h landHit, want int) {
		t.Helper()
		n.trackHuntLevel(h)
		if got := a.huntAdvice.streak; got != want {
			t.Fatalf("mob=%+v streak=%d want=%d", h, got, want)
		}
	}
	for _, bit := range []uint32{contract.BitTraining, contract.BitFieldUI} {
		n.offered &^= bit
		check(hit, 0)
		n.offered |= bit
	}
	check(hit, 1)
	check(landHit{level: 1, dmg: 2}, 1)
	check(landHit{killed: true, level: 1, hits: attackers{1: {}, 2: {}}}, 0)
	check(landHit{killed: true, level: 4}, 1)
	check(landHit{killed: true, level: 5}, 0)
	check(landHit{killed: true, level: 55}, 1)
	check(landHit{killed: true, level: 54}, 0)
	check(hit, 1)
	a.zoneKey = "grassland.ravine"
	check(hit, 1)
	a.resetFieldMotion()
	check(hit, 1)
	a.climb = &towerRun{}
	check(hit, 0)
	a.climb = nil
	a.maze.ID = 4
	check(hit, 0)
	a.maze.ID = 0
	a.level = 200
	check(hit, 0)
	a.level = 1
	check(landHit{killed: true, level: 26}, 1)
}

func TestHuntAdvicePriority(t *testing.T) {
	_, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	tr, err := db.Train(a.cid, progress.Reward{XP: progress.Total(30)})
	if err != nil {
		t.Fatal(err)
	}
	a.setTraining(tr)
	gear, err := db.Holdings(a.cid)
	if err != nil || len(gear) != 1 {
		t.Fatal(gear, err)
	}
	if err := db.SetDur(gear[0].IID, 2); err != nil {
		t.Fatal(err)
	}
	n.loadPurse(a.cid)
	n.writeSnapshot()
	// Same area cast, with the three grey targets listed last.
	grey := landHit{killed: true, level: 1}
	paid := landHit{killed: true, level: 5}
	for _, hit := range []landHit{paid, grey, grey, grey} {
		n.trackHuntLevel(hit)
	}
	if !n.trainField(progress.Reward{Practice: true, XP: progress.FieldXP(a.level, paid.level, false)}, nil, &a.hands) {
		t.Fatal("training")
	}
	checkPrivateHint(t, n, 0, "练级", "")
	if a.huntAdvice.streak != 0 {
		t.Fatal(a.huntAdvice)
	}
	for range 3 {
		n.trackHuntLevel(grey)
	}
	if !n.trainField(progress.Reward{Practice: true}, nil, &a.hands) {
		t.Fatal("break")
	}
	checkPrivateHint(t, n, 1, "耐久", "主手已损坏")
	if a.huntAdvice.sent {
		t.Fatal("advice replaced wear")
	}
	n.trackHuntLevel(grey)
	if !n.trainField(progress.Reward{Practice: true, Unarmed: true}, nil, &a.hands) {
		t.Fatal("next")
	}
	checkPrivateHint(t, n, 1, "练级", "30级甲虫")
}

func TestHuntAdviceCrossings(t *testing.T) {
	s := &NxServer{pack: atlasPack(t)}
	s.primeMobs()
	for _, tc := range []struct {
		from, to string
		level    int
		want     string
	}{
		{"grassland", "grassland", 10, ""},
		{"grassland", "cave", 30, "先走本图出口(572,32)。"},
		{"grassland", "frostvalley", 49, "出口 572,32→东口。"},
		{"grassland", "wasteland", 160, "出口 200,37→东口→东口。"},
		{"greenmarch", "elfwood", 70, "出口 183,37→东口→东口→东口。"},
		{"shadowmoor", "wasteland", 165, "出口 188,32→西口→200,37→东口→东口。"},
	} {
		if got := practiceDirections(practiceExits(tc.from, tc.to, tc.level)); got != tc.want {
			t.Fatalf("%+v got %s", tc, got)
		}
	}
	local := s.practiceSpot(40, "frostvalley")
	if local.level != 40 || parentOf(local.zone) != "frostvalley" {
		t.Fatal("equally levelled local pack", local)
	}
	for level := 1; level < 200; level++ {
		baseline := s.practiceSpot(level, "")
		for _, origin := range s.pack.Atlas {
			if dataspec.Town(origin.Key) {
				continue
			}
			current := origin.Key
			spot := s.practiceSpot(level, current)
			if spot.level != baseline.level {
				t.Fatal("changed target level", current, level, spot)
			}
			dest := parentOf(spot.zone)
			for _, g := range practiceExits(current, dest, level) {
				entry, ok := walkExit(current, g.x, g.y)
				if !ok || current != g.from || entry != g.dest || dataspec.Town(entry.toMap) || shoalTooHigh(current, entry.toMap, level) || !s.walkable(current, g.x, g.y) || !s.walkable(entry.toMap, entry.toX, entry.toY) {
					t.Fatal("invalid crossing", origin.Key, level, g)
				}
				current = entry.toMap
			}
			if current != dest {
				t.Fatal("missing crossing", origin.Key, level, spot)
			}
		}
	}
}

func TestHuntAdviceTargets(t *testing.T) {
	s := &NxServer{pack: atlasPack(t)}
	s.primeMobs()
	checked := map[practiceSpot]bool{}
	worst := 0
	for lv := 1; lv < 200; lv++ {
		spot := s.practiceSpot(lv, "")
		gap := max(spot.level-lv, lv-spot.level)
		worst = max(worst, gap)
		if gap > 5 || progress.FieldXP(lv, spot.level, false) == 0 {
			t.Fatal(lv, spot)
		}
		if checked[spot] {
			continue
		}
		checked[spot] = true
		z, ok := s.wildZone(spot.zone)
		if !ok || !z.Open || zoneAt(z.Parent, spot.x, spot.y) != spot.zone {
			t.Fatal(lv, spot, z)
		}
		if _, ok := route(s.terrain(z.Parent), z.Slot*dataspec.FieldWidth+8, 32, spot.x, spot.y, z.Parent); !ok {
			t.Fatal("unreachable", spot)
		}
		found := false
		for _, m := range s.mobs {
			if m.Zone == spot.zone && m.X == spot.x && m.Y == spot.y && m.Name == spot.name && m.Level == spot.level && !m.Elite {
				found = true
				break
			}
		}
		if !found {
			t.Fatal("missing target", spot)
		}
	}
	t.Logf("%d targets, max gap %d", len(checked), worst)
}

func TestGalleryAdvice(t *testing.T) {
	checkPracticeKill(t, practiceSpot{"cave.well", "幼蛛", 27, 48, 15}, 38,
		"往东到回廊营地(200,32)。先打壁蛛(240,51)，群攻试盲蝠(240,13)。")
}

func TestHornAdvice(t *testing.T) {
	checkPracticeKill(t, practiceSpot{"cave.gallery", "壁蛛", 36, 240, 51}, 47,
		"想更快升级，可往东到牛首厅营地(392,32)。打弓卫(432,50)或甲虫(432,14)，绕开牛首卫士。")
}

func TestSnowAdvice(t *testing.T) {
	checkPracticeKill(t, practiceSpot{"cave.horn", "弓卫", 45, 432, 50}, 56, "想更快升级，绕开牛首卫士走东口(572,32)。过山脚往东，到雪原打58级雪卫(240,48)。")
	checkPracticeKill(t, practiceSpot{"frostvalley.foot", "岩羊", 47, 48, 48}, 56, "想更快升级，可往东到雪原营地(200,32)。58级雪卫(240,48)有机会掉寒地披风。")
}

func checkPracticeKill(t *testing.T, spot practiceSpot, level int, hint string) {
	t.Helper()
	s, db, players := mazeFixture(t)
	n, peer := players[0], players[1]
	a := n.act
	a.mapKey, a.zoneKey, a.x, a.y = parentOf(spot.zone), spot.zone, spot.x-1, spot.y
	tr, err := db.Train(a.cid, progress.Reward{XP: progress.Total(level) - 2})
	if err != nil {
		t.Fatal(err)
	}
	a.setTraining(tr)
	n.writeSnapshot()
	a.hp, a.mp = a.maxHP, a.maxMP
	if !n.trainField(progress.Reward{XP: 1}, nil, nil) || a.level != level-1 {
		t.Fatal(a.training)
	}
	checkPrivateHint(t, n, 0, "练级", "")

	var eid uint32
	for i := range s.mobs {
		m := &s.mobs[i]
		if m.Zone == a.zoneKey && m.X == spot.x && m.Y == spot.y && m.Level == spot.level && m.Name == spot.name {
			eid, m.HP = uint32(i+1), 1
			break
		}
	}
	if eid == 0 {
		t.Fatal("missing practice pack", spot)
	}
	sendFieldAction(t, n, eid, 0)
	if a.level != level || s.mobs[eid-1].HP != 0 {
		t.Fatal("failed to level", a.training)
	}
	checkPrivateHint(t, n, 1, "练级", hint)
	checkPrivateHint(t, peer, 0, "练级", "")
	a.resetFieldMotion()
	n.writeCombatSnapshot(1)
	checkPrivateHint(t, n, 0, "练级", "")
}

func TestGalleryAdviceWindow(t *testing.T) {
	_, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.mapKey, a.zoneKey, a.x, a.y = "cave", "cave.well", 47, 15
	a.level = 43
	n.writeCombatSnapshot(1)
	checkPrivateHint(t, n, 0, "练级", "")
	a.level = 42
	n.writeCombatSnapshot(0)
	checkPrivateHint(t, n, 0, "练级", "")
	n.offered &^= contract.BitFieldUI
	n.writeCombatSnapshot(1)
	checkPrivateHint(t, n, 0, "练级", "")
	n.offered |= contract.BitFieldUI
	a.zoneKey, a.x = "cave.gallery", 215
	n.writeCombatSnapshot(1)
	checkPrivateHint(t, n, 0, "练级", "")
	a.zoneKey, a.x = "cave.well", 47
	gear, err := db.Holdings(a.cid)
	if err != nil || len(gear) != 1 {
		t.Fatal(gear, err)
	}
	if err := db.SetDur(gear[0].IID, 0); err != nil {
		t.Fatal(err)
	}
	n.loadPurse(a.cid)
	n.writeCombatSnapshot(1)
	checkPrivateHint(t, n, 1, "耐久", "主手已损坏")
	n.writeCombatSnapshot(1)
	checkPrivateHint(t, n, 1, "练级", "回廊营地")
}

func TestHornAdviceWindow(t *testing.T) {
	_, _, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.mapKey, a.zoneKey, a.x, a.y = "cave", "cave.gallery", 239, 51
	a.level = 51
	n.writeCombatSnapshot(1)
	a.level = 50
	n.writeCombatSnapshot(0)
	n.offered &^= contract.BitFieldUI
	n.writeCombatSnapshot(1)
	n.offered |= contract.BitFieldUI
	checkPrivateHint(t, n, 0, "练级", "")
	n.writeCombatSnapshot(1)
	checkPrivateHint(t, n, 1, "练级", "牛首厅营地")
}

func TestSnowAdviceWindow(t *testing.T) {
	_, _, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.mapKey, a.zoneKey, a.x, a.y = "cave", "cave.horn", 431, 50
	for _, lv := range []int{55, 61} {
		a.level = lv
		n.writeCombatSnapshot(1)
	}
	a.level = 60
	n.writeCombatSnapshot(0)
	n.offered &^= contract.BitFieldUI
	n.writeCombatSnapshot(1)
	n.offered |= contract.BitFieldUI
	checkPrivateHint(t, n, 0, "练级", "")
	n.writeCombatSnapshot(1)
	checkPrivateHint(t, n, 1, "练级", "东口(572,32)")
	a.resetFieldMotion()
	a.mapKey, a.zoneKey, a.x, a.y = "frostvalley", "frostvalley.foot", 47, 48
	n.writeCombatSnapshot(1)
	checkPrivateHint(t, n, 0, "练级", "")
}

func TestGalleryAdviceRoute(t *testing.T) {
	checkPracticeRoute(t, "cave.well", 200, "",
		practiceSpot{"cave.gallery", "壁蛛", 36, 240, 51},
		practiceSpot{"cave.gallery", "盲蝠", 36, 240, 13})
}

func TestHornAdviceRoute(t *testing.T) {
	checkPracticeRoute(t, "cave.gallery", 392, "牛首卫士",
		practiceSpot{"cave.horn", "弓卫", 45, 432, 50},
		practiceSpot{"cave.horn", "甲虫", 45, 432, 14})
}

func TestGrottoAdvice(t *testing.T) {
	checkPracticeKill(t, practiceSpot{"frostvalley.drift", "雪卫", 58, 240, 48}, 69, "雪卫只给一半经验。往东到冰窟西营(392,32)，打雪灵(432,50)或冰卫(432,14)，绕开冰晶女王。")
	checkPracticeRoute(t, "frostvalley.drift", 392, "冰晶女王",
		practiceSpot{"frostvalley.grotto", "雪灵", 68, 432, 50},
		practiceSpot{"frostvalley.grotto", "冰卫", 68, 432, 14})
}

func TestGrottoAdviceWindow(t *testing.T) {
	_, _, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.mapKey, a.zoneKey, a.x, a.y = "frostvalley", "frostvalley.drift", 239, 48
	for _, lv := range []int{68, 73} {
		a.level = lv
		n.writeCombatSnapshot(1)
	}
	a.level = 72
	n.writeCombatSnapshot(0)
	n.offered &^= contract.BitFieldUI
	n.writeCombatSnapshot(1)
	n.offered |= contract.BitFieldUI
	a.zoneKey, a.x = "frostvalley.grotto", 431
	n.writeCombatSnapshot(1)
	checkPrivateHint(t, n, 0, "练级", "")
	a.zoneKey, a.x = "frostvalley.drift", 239
	n.writeCombatSnapshot(1)
	checkPrivateHint(t, n, 1, "练级", "冰窟西营(392,32)")
}

func TestGroveAdvice(t *testing.T) {
	checkPracticeKill(t, practiceSpot{"elfwood.post", "游弓", 72, 48, 50}, 78, "先击败哨所破门兽(72,32)，80级可用第五招。往东到古树林西营(200,32)练级。")
	checkPracticeKill(t, practiceSpot{"elfwood.grove", "树人", 78, 240, 50}, 80, "第五招还需哨所凭证。往西回哨所外围，击败破门兽(72,32)。")
	checkPracticeRoute(t, "elfwood.post", 200, "", practiceSpot{"elfwood.grove", "树人", 78, 240, 50})
	s := &NxServer{pack: atlasPack(t)}
	s.primeMobs()
	for i := range s.mobs {
		m := &s.mobs[i]
		if m.Zone != "elfwood.post" || !m.Elite || m.Name != "破门兽" {
			continue
		}
		if m.X != 72 || m.Y != 32 || m.Level != 80 || !s.walkable("elfwood", 68, 32) {
			t.Fatal("outpost objective", m)
		}
		for _, src := range [][2]int{{8, 32}, {183, 32}, {48, 50}, {240, 50}} {
			if _, ok := route(s.terrain("elfwood"), src[0], src[1], 68, 32, "elfwood"); !ok {
				t.Fatal("outpost marker", src)
			}
		}
		return
	}
	t.Fatal("missing outpost elite")
}

func TestGroveProofWindow(t *testing.T) {
	_, _, players := mazeFixture(t)
	n := players[0]
	a := n.act
	for _, tc := range []struct {
		job, level, proof int
		zone, hint        string
	}{
		{1, 77, 0, "elfwood.post", ""},
		{1, 83, 0, "elfwood.post", ""},
		{1, 79, 0, "elfwood.grove", ""},
		{1, 80, 16, "elfwood.grove", ""},
		{90, 80, 0, "elfwood.grove", ""},
		{90, 80, 0, "elfwood.post", "林羽材"},
		{1, 82, 16, "elfwood.post", "林羽材"},
		{5, 82, 32, "elfwood.post", "第五招"},
		{3, 82, 0, "elfwood.grove", "哨所凭证"},
	} {
		a.job, a.level, a.advances = tc.job, tc.level, tc.proof
		a.reportedSkills = skillReport{}
		a.huntAdvice = huntAdvice{}
		a.mapKey, a.zoneKey, a.x, a.y = "elfwood", tc.zone, 47, 50
		if tc.zone == "elfwood.grove" {
			a.x = 239
		}
		n.writeSnapshot()
		n.writeCombatSnapshot(0)
		n.offered &^= contract.BitFieldUI
		n.writeCombatSnapshot(1)
		n.offered |= contract.BitFieldUI
		checkPrivateHint(t, n, 0, "练级", "")
		n.writeCombatSnapshot(1)
		want := 0
		if tc.hint != "" {
			want = 1
		}
		checkPrivateHint(t, n, want, "练级", tc.hint)
		if want == 1 {
			a.zoneKey, a.x = "elfwood.grove", 239
			n.writeCombatSnapshot(1)
			checkPrivateHint(t, n, 0, "练级", "")
		}
	}
}

func TestBlightAdvice(t *testing.T) {
	checkPracticeKill(t, practiceSpot{"elfwood.grove", "树人", 78, 240, 50}, 89, "树人经验减半。往东到腐化林地西营(392,32)，打92级腐木(432,13)或85级毒蕨(432,51)。")
	checkPracticeRoute(t, "elfwood.grove", 392, "",
		practiceSpot{"elfwood.blight", "腐木", 92, 432, 13},
		practiceSpot{"elfwood.blight", "毒蕨", 85, 432, 51})
	for level := 89; level <= 93; level++ {
		if progress.FieldXP(level, 78, false)*2 != progress.FieldXP(78, 78, false) ||
			progress.FieldXP(level, 92, false) != progress.FieldXP(92, 92, false) {
			t.Fatal("unexpected leveling window", level)
		}
	}
}

func TestBlightAdviceWindow(t *testing.T) {
	_, _, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.huntAdvice.groveSent = true
	a.mapKey, a.zoneKey, a.x, a.y = "elfwood", "elfwood.grove", 239, 50
	for _, lv := range []int{88, 94} {
		a.level = lv
		n.writeCombatSnapshot(1)
	}
	a.level = 93
	n.writeCombatSnapshot(0)
	n.offered &^= contract.BitFieldUI
	n.writeCombatSnapshot(1)
	n.offered |= contract.BitFieldUI
	a.zoneKey, a.x = "elfwood.blight", 431
	n.writeCombatSnapshot(1)
	checkPrivateHint(t, n, 0, "练级", "")
	a.zoneKey, a.x = "elfwood.grove", 239
	n.writeCombatSnapshot(1)
	checkPrivateHint(t, n, 1, "练级", "腐化林地西营(392,32)")
}

func TestShoalPractice(t *testing.T) {
	checkPracticeKill(t, practiceSpot{"elfwood.blight", "腐木", 92, 432, 13}, 101, "想更快升级，补满血走东口(572,32)，再走高塔营地东口(92,32)。到浅海打礁蟹(24,32)。")
	checkPracticeRoute(t, "sands.shoal", 8, "", practiceSpot{"sands.shoal", "礁蟹", 99, 24, 32})
	s := &NxServer{pack: atlasPack(t)}
	for _, leg := range []struct {
		from, to     string
		sx, sy, exit int
	}{
		{"elfwood", "tower", 432, 13, 572},
		{"tower", "sands", 8, 32, 92},
	} {
		path, ok := route(s.terrain(leg.from), leg.sx, leg.sy, leg.exit, 32, leg.from)
		if !ok || len(path) == 0 {
			t.Fatal("missing path", leg)
		}
		to, ok := walkExit(leg.from, leg.exit, 32)
		if !ok || to != (gateLink{leg.to, 8, 32}) || !s.walkable(leg.to, 8, 32) || !campAt(leg.to, 8, 32) {
			t.Fatal("missing safe exit", leg, to)
		}
	}
}

func TestShoalPracticeWindow(t *testing.T) {
	_, _, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.mapKey, a.zoneKey, a.x, a.y = "elfwood", "elfwood.blight", 431, 13
	a.huntAdvice.blightSent = true
	for _, lv := range []int{100, 105} {
		a.level = lv
		n.writeCombatSnapshot(1)
	}
	a.level = 104
	n.writeCombatSnapshot(0)
	n.offered &^= contract.BitFieldUI
	n.writeCombatSnapshot(1)
	n.offered |= contract.BitFieldUI
	a.mapKey, a.zoneKey, a.x, a.y = "sands", "sands.shoal", 23, 32
	n.writeCombatSnapshot(1)
	checkPrivateHint(t, n, 0, "练级", "")
	a.mapKey, a.zoneKey, a.x, a.y = "elfwood", "elfwood.blight", 431, 13
	n.writeCombatSnapshot(1)
	checkPrivateHint(t, n, 1, "练级", "高塔营地东口(92,32)")
}

func TestCoralPractice(t *testing.T) {
	checkPracticeKill(t, practiceSpot{"sands.shoal", "水灵", 106, 48, 14}, 119, "补满血往东到珊瑚城区西营(200,32)，打118级鱼群(216,32)升级。找潮息可打浅海巨蟹。")
	checkPracticeRoute(t, "sands.shoal", 200, "", practiceSpot{"sands.coral", "鱼群", 118, 216, 32})
	// Keep the material alternative grounded in the local elite table.
	found := false
	for _, m := range night.Populate() {
		if m.Zone == "sands.shoal" && m.Elite && m.Name == "巨蟹" {
			for _, item := range regionLoot(m.Zone, 1, 119, m.Level, m.Elite, func(string) int { return 0 }) {
				if item.Tpl == 2000035 {
					found = true
				}
			}
		}
	}
	if !found {
		t.Fatal("shoal giant crab no longer drops tide")
	}
}

func TestCoralPracticeWindow(t *testing.T) {
	_, _, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.mapKey, a.zoneKey, a.x, a.y = "sands", "sands.shoal", 47, 14
	a.huntAdvice.shoalSent = true
	for _, lv := range []int{118, 124} {
		a.level = lv
		n.writeCombatSnapshot(1)
	}
	a.level = 123
	n.writeCombatSnapshot(0)
	n.offered &^= contract.BitFieldUI
	n.writeCombatSnapshot(1)
	n.offered |= contract.BitFieldUI
	a.zoneKey, a.x, a.y = "sands.coral", 215, 32
	n.writeCombatSnapshot(1)
	checkPrivateHint(t, n, 0, "练级", "")
	a.zoneKey, a.x, a.y = "sands.shoal", 47, 14
	n.writeCombatSnapshot(1)
	checkPrivateHint(t, n, 1, "练级", "珊瑚城区西营(200,32)")
}

func TestGuardianAdvice(t *testing.T) {
	checkPracticeKill(t, practiceSpot{"sands.rift", "海蛇", 125, 408, 32}, 138, "第六招需140级、哨所破门兽和深海守卫。在沉没神殿(635,32)等守卫，上下走一格躲陨石。")
	for _, tc := range []struct {
		job, level, flags int
		want              string
	}{
		{2, 137, 16, ""}, {2, 146, 16, ""}, {contract.HeroJob, 140, 0, ""},
		{4, 139, 48, ""}, {4, 140, 48, ""},
		{2, 145, 16, "第六招需140级。到沉没神殿西营(584,32)，在(635,32)等深海守卫，上下走一格躲陨石。"},
		{3, 140, 32, "已击败深海守卫。140级第六招还需击败阿卡狄亚哨所外围的破门兽(72,32)。"},
	} {
		_, _, players := mazeFixture(t)
		n := players[0]
		a := n.act
		a.job, a.level, a.advances = tc.job, tc.level, tc.flags
		a.mapKey, a.zoneKey, a.x, a.y = "sands", "sands.temple", 600, 32
		n.writeCombatSnapshot(0)
		n.offered &^= contract.BitFieldUI
		n.writeCombatSnapshot(1)
		n.offered |= contract.BitFieldUI
		checkPrivateHint(t, n, 0, "练级", "")
		n.writeCombatSnapshot(1)
		count := 0
		if tc.want != "" {
			count = 1
		}
		checkPrivateHint(t, n, count, "练级", tc.want)
		a.zoneKey, a.x = "sands.rift", 408
		n.writeCombatSnapshot(1)
		checkPrivateHint(t, n, 0, "练级", "")
	}
}

func TestGuardianApproach(t *testing.T) {
	s := &NxServer{pack: atlasPack(t)}
	s.primeMobs()
	const zone = "sands.temple"
	var guardian, general night.MobActor
	for _, m := range s.mobs {
		if m.Zone != zone {
			continue
		}
		switch m.Name {
		case "深海守卫":
			guardian = m
		case "海将":
			general = m
		}
	}
	if !guardian.WorldBoss || !general.Elite || !campAt("sands", 584, 32) {
		t.Fatal("missing temple encounters")
	}
	path, ok := route(s.terrain("sands"), 584, 32, 635, 32, "sands")
	if !ok || len(path) == 0 {
		t.Fatal("temple route")
	}
	blocked := func(x, y int) bool { return zoneAt("sands", x, y) != zone || !s.walkable("sands", x, y) }
	for _, step := range path {
		if step.x > 635 {
			t.Fatal("approach enters patrol", step)
		}
	}
	// Vary the patrol phase before the player stops at the suggested tile.
	for start := 0; start < 256; start++ {
		b, g := guardian, general
		x, y := 635, 32
		dodged := false
		for now := start; now < start+180; now++ {
			if b.Wind == 16 {
				lock, ok := areaMarker(&b)
				if !ok || !lock.covers(x, y) || blocked(x, y-1) || lock.covers(x, y-1) {
					t.Fatal("bad warning", start, lock)
				}
				y--
				dodged = true
			}
			g.Tick(now, x, y, 0, false, blocked)
			if hit := b.Tick(now, x, y, 0, false, blocked); hit != 0 || g.Chasing {
				t.Fatal("extra threat", start, hit, g.Chasing)
			}
			if dodged && b.Wind == 0 {
				break
			}
		}
		if !dodged {
			t.Fatal("no guardian warning", start)
		}
		guardian.Tick(start, 610, 32, 0, false, blocked)
		general.Tick(start, 610, 32, 0, false, blocked)
	}
}

func TestOuterCampAdvice(t *testing.T) {
	for _, tc := range []struct {
		job, level, proofs int
		want               bool
	}{
		{3, 150, 48, false}, {3, 151, 48, true}, {4, 154, 32, true}, {5, 155, 48, false},
		{1, 151, 16, false}, {2, 152, 0, false}, {contract.HeroJob, 153, 0, true},
	} {
		_, _, players := mazeFixture(t)
		n, other := players[0], players[1]
		a := n.act
		a.job, a.level, a.advances = tc.job, tc.level, tc.proofs
		a.huntAdvice.guardianSent = true
		a.mapKey, a.zoneKey, a.x, a.y = "sands", "sands.rift", 408, 32
		n.writeCombatSnapshot(1)
		a.zoneKey, a.x = "sands.temple", 600
		n.writeCombatSnapshot(0)
		n.offered &^= contract.BitFieldUI
		n.writeCombatSnapshot(1)
		n.offered |= contract.BitFieldUI
		checkPrivateHint(t, n, 0, "练级", "")
		n.writeCombatSnapshot(1)
		if tc.want {
			checkPrivateHint(t, n, 1, "练级", "想更快升级，备好血药走东口(764,32)去塔尔塔罗斯外营。跑到(39,13)等147级战犬。")
		} else {
			checkPrivateHint(t, n, 0, "练级", "")
		}
		n.writeCombatSnapshot(1)
		checkPrivateHint(t, n, 0, "练级", "")
		checkPrivateHint(t, other, 0, "练级", "")
	}
}

func TestOuterCampAfterSixthSkill(t *testing.T) {
	_, _, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.mapKey, a.zoneKey, a.x, a.y = "sands", "sands.temple", 635, 32
	a.level, a.advances = 150, 16
	n.writeCombatSnapshot(0)
	a.level, a.advances = 151, 48
	n.writeCombatSnapshot(1)
	checkPrivateHint(t, n, 1, "技能", "第6招已解锁")
	n.writeCombatSnapshot(1)
	checkPrivateHint(t, n, 1, "练级", "(39,13)")
}

func TestOuterCampApproach(t *testing.T) {
	s := &NxServer{pack: atlasPack(t)}
	s.primeMobs()
	exit, ok := walkExit("sands", 764, 32)
	if !ok || exit != (gateLink{"wasteland", 8, 32}) || !campAt(exit.toMap, exit.toX, exit.toY) {
		t.Fatal("missing camp", exit)
	}
	for _, p := range [][2]int{{584, 32}, {635, 32}, {720, 96}} {
		if _, ok := route(s.terrain("sands"), p[0], p[1], 764, 32, "sands"); !ok {
			t.Fatal("unreachable exit", p)
		}
	}
	checkPackApproach(t, s, exit, practiceSpot{"wasteland.camp", "战犬", 147, 39, 13})
}

func TestLavaAdvice(t *testing.T) {
	checkPracticeKill(t, practiceSpot{"wasteland.camp", "战犬", 147, 48, 13}, 155, "想更快升级，补满血带上大生命药，选熔岩区西营。到(207,32)等155级焰犬。")
	for _, tc := range []struct {
		x, y, level int
		dig         bool
		want        string
	}{
		{39, 13, 154, false, ""},
		{39, 13, 155, false, "(38,30)"},
		{41, 15, 161, false, "(38,30)"},
		{42, 13, 156, false, "想更快升级"},
		{39, 10, 159, false, "想更快升级"},
		{39, 13, 160, true, "想更快升级"},
		{39, 13, 162, false, ""},
	} {
		s, _, players := mazeFixture(t)
		n, peer := players[0], players[1]
		a := n.act
		a.level = tc.level
		a.mapKey, a.zoneKey, a.x, a.y = "wasteland", "wasteland.lava", 207, 32
		n.writeCombatSnapshot(1)
		a.zoneKey, a.x, a.y = "wasteland.camp", tc.x, tc.y
		if tc.dig {
			s.mazes[91] = &mazeEvent{MazeEvent: nxstore.MazeEvent{ID: 91, Site: nxstore.DigSite{Map: "wasteland", X: 38, Y: 30}}}
		}
		n.writeCombatSnapshot(0)
		n.offered &^= contract.BitFieldUI
		n.writeCombatSnapshot(1)
		n.offered |= contract.BitFieldUI
		checkPrivateHint(t, n, 0, "练级", "")
		n.writeCombatSnapshot(1)
		if tc.want == "" {
			checkPrivateHint(t, n, 0, "练级", "")
		} else {
			checkPrivateHint(t, n, 1, "练级", tc.want)
		}
		n.writeCombatSnapshot(1)
		checkPrivateHint(t, n, 0, "练级", "")
		checkPrivateHint(t, peer, 0, "练级", "")
	}
}

func TestLavaApproach(t *testing.T) {
	s := &NxServer{pack: atlasPack(t)}
	s.primeMobs()
	const key = "wasteland"
	if !campAt(key, 200, 32) || zoneAt(key, 200, 32) != "wasteland.lava" {
		t.Fatal("missing lava camp")
	}
	for x := 37; x <= 41; x++ {
		for y := 11; y <= 15; y++ {
			if _, ok := route(s.terrain(key), x, y, 38, 30, key); !ok {
				t.Fatal("unreachable turn", x, y)
			}
		}
	}
	if _, ok := route(s.terrain(key), 38, 30, 200, 32, key); !ok {
		t.Fatal("unreachable lava camp")
	}
	checkPackApproach(t, s, gateLink{key, 200, 32}, practiceSpot{"wasteland.lava", "焰犬", 155, 207, 32})
}

func TestPrisonAdvice(t *testing.T) {
	checkPracticeKill(t, practiceSpot{"wasteland.lava", "火巫", 160, 240, 48}, 171, "想更快升级，带血药去地下监牢西营。到(400,32)等165级狱卒。想攒钱可留在熔岩区。")
	_, _, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.mapKey, a.zoneKey, a.x, a.y = "wasteland", "wasteland.lava", 207, 32
	for _, level := range []int{170, 176} {
		a.level = level
		n.writeCombatSnapshot(1)
	}
	a.level = 175
	n.writeCombatSnapshot(0)
	n.offered &^= contract.BitFieldUI
	n.writeCombatSnapshot(1)
	n.offered |= contract.BitFieldUI
	checkPrivateHint(t, n, 0, "练级", "")
	n.writeCombatSnapshot(1)
	checkPrivateHint(t, n, 1, "练级", "(400,32)")
	n.writeCombatSnapshot(1)
	checkPrivateHint(t, n, 0, "练级", "")
	checkPrivateHint(t, players[1], 0, "练级", "")
}

func TestPrisonApproach(t *testing.T) {
	s := &NxServer{pack: atlasPack(t)}
	s.primeMobs()
	const key = "wasteland"
	if !campAt(key, 392, 32) || zoneAt(key, 392, 32) != "wasteland.prison" {
		t.Fatal("missing prison camp")
	}
	checkPackApproach(t, s, gateLink{key, 392, 32}, practiceSpot{"wasteland.prison", "狱卒", 165, 400, 32})
}

func TestLateFieldAdvice(t *testing.T) {
	checkPracticeKill(t, practiceSpot{"wasteland.prison", "狱犬", 172, 432, 13}, 181, "想更快升级，补满血跑到中央要塞西营。在(592,32)等180级盾卫。慢走小心刑官。")
	checkPracticeKill(t, practiceSpot{"wasteland.citadel", "援兵", 187, 624, 13}, 191, "冲200级可补满血跑到王座厅西营。在(784,32)等195级黑卫。慢走小心骑将。")
	for _, tc := range []struct {
		zone           string
		x, first, last int
		want           string
	}{
		{"wasteland.prison", 400, 181, 190, "(592,32)"},
		{"wasteland.citadel", 592, 191, 199, "(784,32)"},
	} {
		_, _, players := mazeFixture(t)
		n := players[0]
		a := n.act
		a.mapKey, a.zoneKey, a.x, a.y = "wasteland", tc.zone, tc.x, 32
		for _, lv := range []int{tc.first - 1, tc.last + 1} {
			a.level = lv
			n.writeCombatSnapshot(1)
		}
		a.level = tc.last
		n.writeCombatSnapshot(0)
		n.offered &^= contract.BitFieldUI
		n.writeCombatSnapshot(1)
		n.offered |= contract.BitFieldUI
		checkPrivateHint(t, n, 0, "练级", "")
		n.writeCombatSnapshot(1)
		checkPrivateHint(t, n, 1, "练级", tc.want)
		n.writeCombatSnapshot(1)
		checkPrivateHint(t, n, 0, "练级", "")
		checkPrivateHint(t, players[1], 0, "练级", "")
	}
}

func TestLateFieldApproach(t *testing.T) {
	s := &NxServer{pack: atlasPack(t)}
	s.primeMobs()
	for _, spot := range []practiceSpot{
		{"wasteland.citadel", "盾卫", 180, 592, 32},
		{"wasteland.throne", "黑卫", 195, 784, 32},
	} {
		const key = "wasteland"
		if !campAt(key, spot.x-8, 32) || zoneAt(key, spot.x-8, 32) != spot.zone {
			t.Fatal("missing camp", spot)
		}
		checkPackApproach(t, s, gateLink{key, spot.x - 8, 32}, spot)
	}
}

func checkPackApproach(t *testing.T, s *NxServer, exit gateLink, spot practiceSpot) {
	t.Helper()
	x, y := spot.x, spot.y
	if _, ok := route(s.terrain(exit.toMap), exit.toX, exit.toY, x, y, exit.toMap); !ok {
		t.Fatal("unreachable targets")
	}
	blocked := func(x, y int) bool { return zoneAt(exit.toMap, x, y) != spot.zone || !s.walkable(exit.toMap, x, y) }
	var pack []night.MobActor
	for _, m := range s.mobs {
		if m.Zone == spot.zone && m.Level == spot.level && m.Name == spot.name && cheb(x, y, m.X, m.Y) <= 12 {
			pack = append(pack, m)
		}
	}
	// The western edge should draw the pack and leave two seconds
	// to act without requiring a click in the middle of the pack.
	for start := 0; start < 256; start++ {
		pulled := false
		for i, mob := range pack {
			for tick := start; tick < start+90; tick++ {
				if mob.Tick(tick, x, y, 0, false, blocked) != 0 && tick < start+40 {
					t.Fatal("early hit", start, mob)
				}
				pulled = pulled || mob.Chasing
			}
			pack[i].Tick(start, exit.toX, exit.toY, 0, false, blocked)
		}
		if !pulled {
			t.Fatal("no targets in range", start)
		}
	}
}

func TestSnowAdviceRoute(t *testing.T) {
	exit, ok := walkExit("cave", 572, 32)
	if !ok || exit != (gateLink{"frostvalley", 8, 32}) {
		t.Fatal(exit, ok)
	}
	checkPracticeRoute(t, "frostvalley.foot", 200, "", practiceSpot{"frostvalley.drift", "雪卫", 58, 240, 48})
}

func checkPracticeRoute(t *testing.T, from string, campX int, avoid string, targets ...practiceSpot) {
	t.Helper()
	s := &NxServer{pack: atlasPack(t)}
	s.primeMobs()
	key := parentOf(from)
	if !campAt(key, campX, 32) {
		t.Fatal("missing camp", campX)
	}
	grid := s.terrain(key)
	starts := 0
	var boss *night.MobActor
	for i, m := range s.mobs {
		if m.Zone == from {
			starts++
			if _, ok := route(grid, m.X, m.Y, campX, 32, key); !ok {
				t.Fatal("camp unreachable", m.X, m.Y)
			}
		}
		if m.Zone == zoneAt(key, campX, 32) && m.WorldBoss && m.Name == avoid {
			boss = &s.mobs[i]
		}
	}
	if starts == 0 || avoid != "" && boss == nil {
		t.Fatal("missing encounters", starts, avoid)
	}
	for _, spot := range targets {
		if spot.zone != zoneAt(key, campX, 32) || !slices.Contains(s.practiceSpots, spot) {
			t.Fatal("missing pack", spot)
		}
		path, ok := route(grid, campX, 32, spot.x, spot.y, key)
		if !ok {
			t.Fatal("unreachable pack", spot)
		}
		for _, step := range path {
			if boss != nil && boss.CanFocus(step.x, step.y, nil) {
				t.Fatal("route pulls boss", spot, step)
			}
		}
	}
	t.Log("reachable spawns", from, starts)
}

func TestHuntBoardReturn(t *testing.T) {
	for _, from := range []string{"grassland", "greenmarch", "shadowmoor"} {
		t.Run(from, func(t *testing.T) {
			_, db, players := mazeFixture(t)
			n, peer := players[0], players[1]
			a := n.act
			a.mapKey, a.x, a.y = from, 3, 32
			a.zoneKey = zoneAt(from, a.x, a.y)
			dest, ok := walkExit(from, a.x, a.y)
			if !ok || !dataspec.Town(dest.toMap) {
				t.Fatal("missing home gate")
			}
			for range 10 {
				a.recordBeast()
			}
			n.saveTrail()
			hunt := a.hunt
			n.travel(dest)
			checkPrivateHint(t, n, 1, "猎证", "委托看板(46,34)")
			checkPrivateHint(t, peer, 0, "猎证", "")
			_, beasts, fangs, kit, err := db.Trail(a.cid)
			if err != nil || beasts != 10 || fangs != 5 || kit != 0 || a.hunt != hunt {
				t.Fatal("return consumed proof or delivered book", beasts, fangs, kit, err)
			}
			n.travel(gateLink{from, 8, 32})
			n.travel(dest)
			checkPrivateHint(t, n, 0, "猎证", "")
			a.x, a.y = boardX, boardY
			n.turnInBook(2, 0)
			if !a.hunt.Book2 || !a.knows(102) {
				t.Fatal("manual claim failed", a.mapKey)
			}
		})
	}
}

func TestHuntBoardEligibility(t *testing.T) {
	_, _, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.level = 7
	a.hunt.Beasts, a.hunt.Fangs = 9, 5
	enter := func(want int) {
		t.Helper()
		n.travel(gateLink{"grassland", 8, 32})
		n.travel(gateLink{"royalia", 48, 52})
		checkPrivateHint(t, n, want, "猎证", "10级")
	}
	enter(0)
	a.hunt.Beasts, a.hunt.Fangs = 10, 4
	enter(0)
	a.hunt.Fangs, a.hunt.Book2 = 5, true
	enter(0)
	a.hunt.Book2 = false
	for _, bit := range []uint32{contract.BitFieldUI, contract.BitParty} {
		n.offered &^= bit
		enter(0)
		n.offered |= bit
	}
	a.job = 90
	enter(0)
	a.job = 1
	n.travel(gateLink{"arcana", 48, 28})
	checkPrivateHint(t, n, 0, "猎证", "")
	enter(1)
}
