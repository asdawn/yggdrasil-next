package gate

import (
	"slices"
	"testing"

	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
)

// A finisher can first level from the tower, roads or shared kills.
// Starting with the farm after that must not lose their personal lessons.
func TestTeachingDropsAfterGreyKills(t *testing.T) {
	s, db, p := mazeFixture(t)
	n := p[0]
	a := n.act
	a.level = 40
	a.advances = 48 | 1<<6 | 1<<10 | nxstore.TowerCrownFlag
	initial := a.advances
	// A separate opener outside the experience bracket has no random
	// material rows, so every gem and rune here must be personal.
	opener := &huntClaim{owner: p[1].act.cid, job: 3, level: 180}
	kill := func(level int, want ...int) {
		t.Helper()
		h := landHit{level: level, eid: uint32(a.hunt.Beasts + 1), mx: a.x, my: a.y, first: opener}
		side := n.settleHuntKill(h)
		var got []int
		for _, it := range side.drops {
			if nxstore.IsGem(it.Tpl) || (it.Tpl >= 2000031 && it.Tpl <= 2000036) || it.Tpl == nxstore.RunePowder {
				checkRights(t, s, it, a.cid, 0, 1)
				checkRights(t, s, it, opener.owner, 0, 4)
				got = append(got, it.Tpl)
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("kill %d level %d got %v want %v", a.hunt.Beasts, level, got, want)
		}
		kills := a.hunt.Beasts
		a.advances, a.hunt = 0, night.Hunt{}
		n.loadTrail()
		if a.hunt.Beasts != kills || a.hunt.Fangs != min(kills/2, 5) || a.advances&initial != initial || a.honours() != 2|4|32 {
			t.Fatal("lost saved progress", a.hunt, a.advances, a.honours())
		}
	}
	for range 9 {
		kill(1)
	}
	kill(15, nxstore.GemLife, 2000033, nxstore.RunePowder) // exactly 25 levels below
	kill(65)                                               // one above the eligibility window
	kill(64, 2000034, nxstore.RunePowder)
	kill(40)
	if !a.hunt.Ready() {
		t.Fatal("lost hunt")
	}
	_, _, _, kit, err := db.Trail(a.cid)
	if err != nil || kit != initial {
		t.Fatal("residual flag", kit, err)
	}
}

func TestAreaHuntTrail(t *testing.T) {
	s, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	tr, err := db.Train(a.cid, progress.Reward{XP: progress.Total(40)})
	if err != nil {
		t.Fatal(err)
	}
	a.setTraining(tr)
	a.castTrained = true // A later segment with zero XP will not call trainField.
	const initial = 48 | 1<<6 | 1<<10 | nxstore.TowerCrownFlag
	a.advances = initial
	a.hunt.Book2, a.hunt.Choice = true, "move"
	first := &huntClaim{owner: players[1].act.cid, job: 3, level: 180}
	segment := func(levels []int, wantBeasts, pending int, want ...int) {
		t.Helper()
		var lands []landHit
		for i, lv := range levels {
			lands = append(lands, landHit{level: lv, eid: uint32(i + 1), dmg: 1, killed: true, mx: a.x + i, my: a.y, first: first})
		}
		var side killSide
		hits := n.settleCast(pendSeg{skill: 103}, lands, nil, &side)
		if len(hits) != len(levels) {
			t.Fatal("missing hits", len(hits))
		}
		var got []int
		for _, it := range side.drops {
			if nxstore.IsGem(it.Tpl) || it.Tpl >= 2000031 && it.Tpl <= 2000036 || it.Tpl == nxstore.RunePowder {
				checkRights(t, s, it, a.cid, 0, 1)
				checkRights(t, s, it, first.owner, 0, 4)
				got = append(got, it.Tpl)
			}
		}
		if !slices.Equal(got, want) {
			t.Fatal("lesson order", got, want)
		}
		a.advances, a.hunt = 0, night.Hunt{}
		n.loadTrail()
		if a.hunt.Beasts != wantBeasts || a.hunt.Fangs != min(wantBeasts/2, 5) || a.advances != initial|pending ||
			!a.hunt.Book2 || a.hunt.Choice != "move" {
			t.Fatal("reloaded", a.hunt, a.advances)
		}
	}
	segment([]int{1, 1, 1, 1, 1, 1}, 6, lessonLife|lessonFirstRune)
	segment([]int{1, 1, 1}, 9, pendingLessons)
	// Kill 10 earns the gem and first rune. Grey 11 delays the second
	// until 12, still in the same damage segment.
	segment([]int{40, 1, 40}, 12, 0, nxstore.GemLife, 2000033, nxstore.RunePowder, 2000034, nxstore.RunePowder)
	segment([]int{40, 40}, 14, 0)
}

func TestTeachingDropOrder(t *testing.T) {
	// Every eligibility sequence through kill nine, followed by two valid
	// kills, must issue exactly one of each lesson in the right order.
	for job, first := range map[int]int{1: 2000033, 2: 2000035, 3: 2000031, 4: 2000035, 5: 2000031, 90: 2000033} {
		for history := 0; history < 1<<9; history++ {
			a := actor{cid: 1, job: job, level: 40}
			var drops []int
			for kill := 1; kill <= 11; kill++ {
				a.recordBeast()
				level := 40
				if history&(1<<(kill-1)) != 0 {
					level = 1
				}
				r := fieldRoll{first: &huntClaim{owner: 2, job: 3, level: 180}}
				_, items := r.rewards(&a, level, false, uint32(kill), kill)
				for _, i := range r.personal {
					id := items[i].Tpl
					if id >= 2000001 && id <= 2000036 {
						if level == 1 {
							t.Fatal("ineligible", job, history, kill, id)
						}
						drops = append(drops, id)
					}
				}
			}
			if !slices.Equal(drops, []int{nxstore.GemLife, first, nxstore.RunePowder, first + 1, nxstore.RunePowder}) || a.advances != 0 {
				t.Fatal(job, history, drops, a.advances)
			}
		}
	}
}

func TestTeachingDropsNoRetroactiveGrants(t *testing.T) {
	_, db, p := mazeFixture(t)
	n := p[0]
	if err := db.SaveTrail(n.act.cid, 9, 4, 0); err != nil {
		t.Fatal(err)
	}
	n.loadTrail()
	first := &huntClaim{owner: p[1].act.cid, job: 4, level: 180}
	for _, it := range n.settleHuntKill(landHit{level: 10, eid: 1, first: first}).drops {
		if it.Tpl >= 2000001 && it.Tpl <= 2000036 {
			t.Fatal("no pending claim in old record", it)
		}
	}
}
