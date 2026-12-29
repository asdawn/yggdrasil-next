package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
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
			skill, want, message = 101, 1, "单杀1级怪无经验。回廊(216,32)有30级甲虫"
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

func TestHuntAdviceTargets(t *testing.T) {
	s := &NxServer{pack: atlasPack(t)}
	s.primeMobs()
	checked := map[practiceSpot]bool{}
	worst := 0
	for lv := 1; lv < 200; lv++ {
		spot := s.practiceSpot(lv)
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
