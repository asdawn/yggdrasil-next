package gate

import (
	"testing"

	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
)

func TestClickedWarCryCrowd(t *testing.T) {
	s, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	tr, err := db.Train(a.cid, progress.Reward{XP: progress.Total(30)})
	if err != nil {
		t.Fatal(err)
	}
	a.setTraining(tr)
	a.hunt.Book2, a.hunt.Book3, a.hunt.Book4 = true, true, true
	a.x, a.y = 24, 8
	s.mobs = nil
	for _, delta := range [][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}, {2, 0}, {-2, 0}, {3, 0}} {
		x, y := a.x+delta[0], a.y+delta[1]
		s.mobs = append(s.mobs, night.MobActor{Kind: 'M', Level: 10, Zone: a.zoneKey, X: x, Y: y, HomeX: x, HomeY: y, HP: 10000, Max: 10000})
	}
	// Six closer targets and one legal enemy clicked at the outer edge.
	sendFieldAction(t, n, 7, 104)
	if !a.casting {
		t.Fatal("cast refused")
	}
	a.castE = 0
	n.step()
	for i, m := range s.mobs {
		want := i != 5
		if (m.HP < 10000) != want || s.threat[i].tauntedBy(a.cid) != want {
			t.Errorf("clicked EID 7: EID %d hp=%d taunted=%t want hit=%t", i+1, m.HP, s.threat[i].tauntedBy(a.cid), want)
		}
	}
}

func TestClickedAreaEachSegment(t *testing.T) {
	s, _, players := mazeFixture(t)
	a := players[0].act
	a.x, a.y = 24, 8
	s.mobs = nil
	for _, x := range []int{26, 27, 28} {
		s.mobs = append(s.mobs, night.MobActor{Kind: 'M', Level: 10, Zone: a.zoneKey, X: x, Y: 8, HP: 10000, Max: 10000})
	}
	sh := night.Shape{Kind: night.KindCircle, R1: 2000, Cap: 2}
	seg := pendSeg{target: 3, coeff: night.B, reach: 6000, aim: spellAim{x: 26, y: 8}}
	check := func(want0, want1 uint32) {
		t.Helper()
		hits := s.strikeArea(a, seg, sh, true)
		if len(hits) != 2 || hits[0].eid != want0 || hits[1].eid != want1 {
			t.Fatalf("hits=%v want [%d %d]", hits, want0, want1)
		}
	}
	check(3, 1)
	s.mobs[2].X++ // left the committed ground area before the next segment
	check(1, 2)
	s.mobs[2].X--
	s.mobs[2].Zone = "grassland.ravine"
	check(1, 2)
	s.mobs[2].Zone = a.zoneKey
	s.mobs[2].HP = 0
	check(1, 2)
	s.mobs[2].HP = 10000
	seg.target = 0
	check(1, 2)
}
