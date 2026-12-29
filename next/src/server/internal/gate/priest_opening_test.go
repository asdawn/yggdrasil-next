package gate

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func TestPriestOpeningDamage(t *testing.T) {
	for _, tc := range []struct{ level, raw, want int }{
		{1, 100, 80}, {2, 100, 80}, {3, 100, 80}, {4, 100, 90}, {5, 100, 100}, {200, 100, 100}, {1, 0, 0}, {1, 1, 1}, {1, 9, 7},
	} {
		a := actor{job: 4, level: tc.level, zoneKey: "grassland.farm"}
		if got := a.fieldDamage(tc.raw, 1); got != tc.want {
			t.Errorf("L%d hit %d: got %d, want %d", tc.level, tc.raw, got, tc.want)
		}
	}
	a := actor{job: 4, level: 3, zoneKey: "grassland.ravine", barrier: 85}
	if got := a.fieldDamage(100, 1); got != 0 || a.barrier != 5 {
		t.Fatal("barrier must absorb the reduced hit", got, a.barrier)
	}
	a.barrier = 0
	a.maze.ID = 1
	if got := a.fieldDamage(100, 2); got != 100 {
		t.Fatal("maze", got)
	}
	a.maze.ID = 0
	a.climb = &towerRun{}
	if got := a.fieldDamage(100, 3); got != 100 {
		t.Fatal("tower", got)
	}
	a.climb = nil
	a.zoneKey = "grassland.center"
	if got := a.fieldDamage(100, 4); got != 100 {
		t.Fatal("town", got)
	}
	a.zoneKey = "grassland.farm"
	for job, want := range map[int]int{0: 100, 1: 60, 2: 81, 3: 95, 5: 62, 90: 53} {
		a.job = job
		if got := a.fieldDamage(100, 5); got != want {
			t.Errorf("job %d: got %d, want %d", job, got, want)
		}
	}
}

func TestMageOpeningDamage(t *testing.T) {
	// Apply the job's 90% factor first, then the low-level field reduction.
	for _, tc := range []struct{ level, raw, want int }{
		{1, 1000, 810}, {20, 1000, 810}, {21, 1000, 819}, {30, 1000, 855},
		{38, 1000, 891}, {39, 1000, 900}, {40, 1000, 900}, {200, 1000, 900},
		{20, 1, 1}, {20, 11, 8},
	} {
		a := actor{job: 2, level: tc.level, zoneKey: "grassland.quarry"}
		if got := a.fieldDamage(tc.raw, 0); got != tc.want {
			t.Errorf("mage L%d hit %d: got %d want %d", tc.level, tc.raw, got, tc.want)
		}
	}
	a := actor{job: 2, level: 20, zoneKey: "grassland.quarry", barrier: 820}
	if got := a.fieldDamage(1000, 0); got != 0 || a.barrier != 10 {
		t.Fatal("barrier", got, a.barrier)
	}
	a.barrier = 0
	a.maze.ID = 1
	if got := a.fieldDamage(1000, 0); got != 900 {
		t.Fatal("maze", got)
	}
	a.maze.ID = 0
	a.climb = &towerRun{}
	if got := a.fieldDamage(1000, 0); got != 900 {
		t.Fatal("tower", got)
	}
	a.climb = nil
	a.zoneKey = "royalia.center"
	if got := a.fieldDamage(1000, 0); got != 900 {
		t.Fatal("town", got)
	}
	a.zoneKey = "grassland.quarry"
	a.job = 3
	if got := a.fieldDamage(1000, 0); got != 950 {
		t.Fatal("archer", got)
	}
}

func checkCampHint(t *testing.T, n *nxConn, want int, text string) {
	t.Helper()
	checkPrivateHint(t, n, want, "营地", text)
}

func checkPrivateHint(t *testing.T, n *nxConn, want int, sender, text string) {
	t.Helper()
	a := n.act
	count := 0
	var ended bool
	for len(n.out) > 0 {
		frame, _, err := wire.Decode(<-n.out)
		if err != nil {
			t.Fatal(err)
		}
		if frame.ID == wire.MsgEnd {
			ended = true
		}
		if frame.ID != wire.MsgText {
			continue
		}
		fields, err := wire.Parse(frame.Body)
		if err != nil {
			t.Fatal(err)
		}
		row := wire.FieldMap(fields)
		scene, _ := wire.U32(row[1])
		id, ok := qOf(row, 3)
		source, _ := wire.Str(row[5])
		msg, _ := wire.Str(row[6])
		if !ended || scene != a.scene || !ok || id != 0 || source != sender || !strings.Contains(msg, text) {
			t.Fatal("wrong hint", ended, scene, id, source, msg)
		}
		count++
	}
	if count != want {
		t.Fatal(sender, "hints", count, want, a.level, a.zoneKey)
	}
}

func giveCampPotion(t *testing.T, db *nxstore.DB, a *actor, tpl int) nxstore.Holding {
	t.Helper()
	if _, err := db.GiveDrop(a.cid, tpl, nxstore.BindStarter, 0, 0); err != nil {
		t.Fatal(err)
	}
	rows, err := db.Holdings(a.cid)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range rows {
		if h.Tpl == tpl && h.Container == nxstore.BoxBag {
			return h
		}
	}
	t.Fatal("potion missing", tpl)
	return nxstore.Holding{}
}

func TestShortDoseCampHint(t *testing.T) {
	_, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.job, a.sex, a.level = 3, 2, 160
	a.mapKey, a.x, a.y = "wasteland", 240, 48
	a.zoneKey = zoneAt(a.mapKey, a.x, a.y)
	a.loadEquipment(nil, n.s.pack.Runes)
	a.hp, a.mp = 500, 10
	give := func(tpl int) nxstore.Holding { return giveCampPotion(t, db, a, tpl) }
	small, medium, mana := give(2100001), give(2100002), give(2100011)
	check := func(want int) { checkCampHint(t, n, want, "中生命药回800点") }
	drinkHeld(t, n, small, 1, small.Rev+1)
	if a.shortDose {
		t.Fatal("failed drink set hint")
	}
	drinkHeld(t, n, small, 1, small.Rev)
	drinkHeld(t, n, medium, 1, medium.Rev)
	drinkHeld(t, n, mana, 2, mana.Rev)
	if !a.shortDose || a.hp != 632 || a.mp != 70 {
		t.Fatal("last successful HP drink", a.shortDose, a.hp, a.mp)
	}
	check(0)
	n.hurt(50000)
	check(1)
	n.hurt(50000)
	check(0)
	if len(players[1].out) > 0 {
		t.Fatal("hint reached another player")
	}

	a.returns, a.hp, a.pots.HPUntil = 0, 500, 0
	a.huntAdvice.returned = false
	drinkHeld(t, n, medium, 1, medium.Rev)
	if a.shortDose || a.hp != 1300 {
		t.Fatal("medium did not clear hint")
	}
	n.hurt(50000)
	check(0)

	small = give(2100001)
	a.returns, a.hp, a.pots.HPUntil = 0, a.maxHP-10, 0
	a.huntAdvice.returned = false
	drinkHeld(t, n, small, 1, small.Rev)
	if a.shortDose || a.hp != a.maxHP {
		t.Fatal("full recovery")
	}
	n.hurt(50000)
	check(0)

	for _, tc := range []struct{ level, until, want int }{{39, 100, 0}, {40, 100, 1}, {160, 0, 0}} {
		a.level, a.returns, a.shortDose, a.pots.HPUntil = tc.level, 0, true, tc.until
		a.hp = a.maxHP - 1
		a.huntAdvice = huntAdvice{} // Each boundary case is a fresh login.
		n.hurt(50000)
		check(tc.want)
	}
}

func TestFirstPublicCampHint(t *testing.T) {
	for _, where := range []string{"tower", "maze"} {
		t.Run(where, func(t *testing.T) {
			s, db, players := mazeFixture(t)
			n := players[0]
			a := n.act
			tr, err := db.Train(a.cid, progress.Reward{XP: progress.Total(160)})
			if err != nil {
				t.Fatal(err)
			}
			a.setTraining(tr)
			n.writeSnapshot()
			dest := gateLink{a.mapKey, a.x, a.y}
			if where == "tower" {
				n.travel(gateLink{"tower", 48, 32})
				if code := n.towerAction(10); code != 0 {
					t.Fatal("tower", code)
				}
			} else {
				s.installEvent(nxstore.MazeEvent{ID: 1, Site: nxstore.DigSite{Map: a.mapKey, X: a.x, Y: a.y}, Plan: "0", Expires: deadline(time.Now(), true)})
				if code := n.mazeAction(13); code != 0 {
					t.Fatal("maze", code)
				}
				a.x, a.y = mazeGoalX, mazeGoalY
			}
			for len(n.out) > 0 {
				<-n.out
			}
			n.hurt(50000)
			if a.returns != 1 {
				t.Fatal("instance returns", a.returns)
			}
			checkCampHint(t, n, 0, "")
			if where == "tower" {
				n.travel(dest)
			} else if code := n.mazeAction(14); code != 0 {
				t.Fatal("exit maze", code)
			}
			if a.mapKey != dest.toMap || a.maze.ID != 0 || a.climb != nil {
				t.Fatal("return to field", a.mapKey)
			}
			small := giveCampPotion(t, db, a, potHP)
			a.hp = 500
			drinkHeld(t, n, small, 1, small.Rev)
			if !a.shortDose || a.hp != 632 {
				t.Fatal("small dose", a.hp)
			}
			n.hurt(50000)
			if a.returns != 2 {
				t.Fatal("first public return", a.returns)
			}
			checkCampHint(t, n, 1, "中生命药回800点")
			n.hurt(50000)
			if a.returns != 3 {
				t.Fatal("second public return", a.returns)
			}
			checkCampHint(t, n, 0, "")
		})
	}
}

func TestRecoveryClearsShortDoseHint(t *testing.T) {
	for _, source := range []string{"level", "blessing", "partial"} {
		t.Run(source, func(t *testing.T) {
			s, db, players := mazeFixture(t)
			n, peer := players[0], players[1]
			a := n.act
			xp := progress.Total(40)
			if source == "level" {
				xp--
			}
			tr, err := db.Train(a.cid, progress.Reward{XP: xp})
			if err != nil {
				t.Fatal(err)
			}
			a.setTraining(tr)
			n.writeSnapshot()
			small := giveCampPotion(t, db, a, potHP)
			short := 1
			if source == "partial" {
				short = a.maxHP / 8
			}
			a.hp = a.maxHP - 132 - short
			drinkHeld(t, n, small, 1, small.Rev)
			until := a.pots.HPUntil
			if !a.shortDose || a.hp != a.maxHP-short || until <= int(s.cap.Tick()) {
				t.Fatal("small potion did not leave the intended deficit", a.hp, a.maxHP, until)
			}
			if source == "level" {
				if !n.trainField(progress.Reward{XP: 1}, nil, nil) || a.level != 40 {
					t.Fatal("level crossing", a.training)
				}
			} else {
				priest := actor{job: 4, hp: 1, cid: peer.act.cid, zoneKey: a.zoneKey, x: a.x, y: a.y}
				if !priest.blessingFor(403, strikePower{}).apply(a) {
					t.Fatal("missing party heal")
				}
			}
			if (a.hp < a.maxHP) != (source == "partial") {
				t.Fatal("recovery", source, a.hp, a.maxHP)
			}
			for len(n.out) > 0 {
				<-n.out
			}
			// A new injury after reaching full health must not revive the warning.
			if source != "level" {
				n.hurt(10)
			}
			n.hurt(50000)
			if a.returns != 1 || a.pots.HPUntil != until {
				t.Fatal("camp return or cooldown changed", a.returns, a.pots.HPUntil)
			}
			want := 0
			if source == "partial" {
				want = 1
			}
			checkCampHint(t, n, want, "中生命药回800点")
			checkCampHint(t, peer, 0, "")
		})
	}
}

func TestPriestFirstCampHint(t *testing.T) {
	s, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.job, a.sex = 4, 2
	a.x, a.y = 48, 48
	found := false
	for _, m := range s.mobs {
		if m.Zone == "grassland.farm" && m.X == 24 && m.Y == 32 && m.Name == "乳狼" && m.Level == 1 {
			found = true
		}
	}
	if !found {
		t.Fatal("hint destination unavailable")
	}
	check := func(want int) { checkCampHint(t, n, want, "农田(24,32)打乳狼。遇狼群，锁定一只") }
	a.level = 1
	n.hurt(1)
	check(0)
	a.wearableArmour = true
	db.Hook = func() error { return errors.New("interrupt camp return") }
	n.hurt(a.maxHP * 5)
	db.Hook = nil
	check(0)
	if a.returns != 0 {
		t.Fatal("interrupted return counted")
	}
	n.hurt(a.maxHP * 5)
	check(1)
	a.x, a.y = 48, 48
	n.hurt(a.maxHP * 5)
	check(0)
	for _, tc := range []struct{ level, job, x, want int }{
		{4, 4, 216, 1}, {5, 4, 216, 0}, {1, 1, 48, 0}, {1, 90, 48, 0},
	} {
		a.level, a.job, a.returns, a.x = tc.level, tc.job, 0, tc.x
		a.huntAdvice.returned = false
		a.zoneKey = zoneAt(a.mapKey, a.x, a.y)
		n.hurt(a.maxHP * 5)
		check(tc.want)
	}
	a.job, a.level, a.returns, a.x = 4, 1, 0, 48
	a.huntAdvice.returned = false
	n.offered &^= contract.BitFieldUI
	n.hurt(a.maxHP * 5)
	check(0)
	if len(players[1].out) != 0 {
		t.Fatal("camp hint reached another player")
	}
}

// Reuse the campaign's three skill selection policies and target control. Stop at L11 so
// the first few packs can be compared over more seeds than the full campaign.
func TestOpeningRouteLab(t *testing.T) {
	if os.Getenv("BALANCE_OPENING") != "1" {
		t.Skip("extended opening routes")
	}
	p, g := atlasPack(t), labGroups()
	for _, card := range fieldCards[:6] {
		for batch, base := range []int{71051, 8071051, 17441591, 20764381, 31020863, 41199713} {
			var falls [11]int
			ticks, downs, affected, aborts := 0, 0, 0, 0
			for id := 0; id < 120; id++ {
				j := journeyLab{}
				seed := int64(base + id*577)
				e := j.init(p, card, seed, 0, id%3)
				for step := 0; step < 300 && e.a.level < 11; step++ {
					lvl, old := e.a.level, e.downs
					j.step(&e, labPool(g, e.a.job, lvl))
					falls[lvl] += e.downs - old
				}
				if e.a.level < 11 {
					t.Fatal("stalled", card, seed)
				}
				ticks += e.now
				downs += e.downs
				aborts += e.aborts
				if e.downs > 0 {
					affected++
				}
			}
			t.Logf("card=%d focus=%v batch=%d deaths=%d affected=%d timeouts=%d byLevel=%v mean_seconds=%.2f", card, labFocus, batch, downs, affected, aborts, falls[1:], float64(ticks)/(20*120))
		}
	}
}
