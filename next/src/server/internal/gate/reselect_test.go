package gate

import (
	"testing"
	"time"

	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func TestReselectPreservesActiveInstance(t *testing.T) {
	s, db, players := mazeFixture(t)
	p := nxstore.DigSite{Map: "grassland", X: 30, Y: 32}
	s.installEvent(nxstore.MazeEvent{ID: 1, Site: p, Plan: "0", Expires: deadline(time.Now(), true)})
	if players[0].mazeAction(13) != 0 {
		t.Fatal("maze entry")
	}
	players[1].act.mapKey = "tower"
	players[1].act.changeFloor(3)
	players[1].savePlace()
	for _, n := range players {
		a := n.act
		t.Run(a.mapKey, func(t *testing.T) {
			a.level = 1
			updateLimits(a)
			a.hp, a.mp = 15, 0
			a.seq, a.castNext = 14, 90
			a.segs = []pendSeg{{at: 12, skill: 101}}
			a.lastMobZone, a.lastGround, a.groundCheck = a.zoneKey, &groundList{count: 1}, 60
			key, zone, x, y, visit, run := a.mapKey, a.zoneKey, a.x, a.y, a.maze, a.climb
			saved, err := db.Person(a.cid)
			if err != nil || saved.MapKey == key && saved.X == x && saved.Y == y {
				t.Fatal("expected a distinct return point", saved, err)
			}
			var req wire.Builder
			req.Q(2, 0)
			req.Q(4, a.cid)
			req.U8(6, 0)
			body, err := req.Bytes()
			if err != nil {
				t.Fatal(err)
			}
			batch := a.batch
			if !n.selectPlayer(body) || n.act != a || a.batch <= batch {
				t.Fatal("missing fresh snapshot")
			}
			if a.mapKey != key || a.zoneKey != zone || a.x != x || a.y != y || a.maze != visit || a.climb != run {
				t.Fatalf("instance replaced with return point %s (%d,%d) -> %s (%d,%d)", zone, x, y, a.zoneKey, a.x, a.y)
			}
			if a.hp != 15 || a.mp != 0 || a.seq != 14 || a.castNext != 90 || len(a.segs) != 1 || a.segs[0].at != 12 {
				t.Fatal("live combat reset", a.hp, a.mp, a.seq, a.castNext, a.segs)
			}
			if a.lastMobZone != "" || a.lastGround != nil || a.groundCheck != 0 {
				t.Fatal("mob or ground list would not refresh")
			}
		})
	}
}

func TestAllocateWithEmptyMana(t *testing.T) {
	_, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	training, err := db.Train(a.cid, progress.Reward{XP: progress.Total(a.level)})
	if err != nil {
		t.Fatal(err)
	}
	a.setTraining(training)
	// The fixture starts with a synthetic level. Mirror live selection
	// after training has advanced the persisted roster revision.
	person, err := db.Person(a.cid)
	if err != nil {
		t.Fatal(err)
	}
	a.charRev = person.CharRev
	updateLimits(a)
	a.mp = 0
	old := a.maxMP
	var req wire.Builder
	req.U32(1, a.scene)
	_ = req.Str(2, "stats")
	req.Q(3, 1)
	req.U8(5, 2)
	req.U16(6, 0)
	req.U16(7, 0)
	req.U16(8, 0)
	req.U16(9, 1)
	req.Q(10, 0)
	req.Q(12, 0)
	body, err := req.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	n.onStats(body)
	points, err := db.Axes(a.cid)
	if err != nil || points[3] != 1 || a.maxMP <= old || a.mp != 0 {
		t.Fatal("one spirit should raise capacity only", points, old, a.maxMP, a.mp, err)
	}
}

func TestAllocateLifeCapacityOnly(t *testing.T) {
	n, db := axesFixture(t, progress.Axes{})
	a := n.act
	base := a.maxHP
	n.onStats(statRequest(a, 2, progress.Axes{0, 0, 1, 0}))
	saved, _, _, _, err := db.Trail(a.cid)
	if err != nil || a.maxHP <= base || a.hp != base || saved != base {
		t.Fatal("vitality changed current life", base, a.hp, a.maxHP, saved, err)
	}
}
