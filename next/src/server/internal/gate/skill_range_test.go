package gate

import (
	"strconv"
	"testing"

	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
)

func TestFieldSkillDistance(t *testing.T) {
	s, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	tr, err := db.Train(a.cid, progress.Reward{XP: progress.Total(180)})
	if err != nil {
		t.Fatal(err)
	}
	a.setTraining(tr)
	a.x, a.y = 24, 32
	a.hunt.Book2, a.hunt.Book3, a.hunt.Book4 = true, true, true
	a.advances = 48
	for _, tt := range []struct{ id, dx, dy, farX, farY int }{
		{201, 4, 4, 5, 4}, {202, 3, 4, 4, 4}, {303, 0, 7, 5, 5},
		{104, 3, 0, 3, 2}, {105, 3, 1, 3, 2}, {106, 2, 2, 3, 0},
		{404, 3, 0, 3, 1}, {9003, 2, 1, 2, 2},
	} {
		t.Run(strconv.Itoa(tt.id), func(t *testing.T) {
			row, _ := night.SkillOf(tt.id)
			a.job, a.sex = row.Job, 1
			if a.job == 3 {
				a.sex = 2
			}
			updateLimits(a)
			a.mp, a.hp, a.busyUntil, a.castNext = a.maxMP, a.maxHP, 0, 0
			a.casting, a.segs = false, nil
			s.mobs = []night.MobActor{{Zone: a.zoneKey, HP: 10000, Max: 10000}}
			m := &s.mobs[0]
			m.X, m.Y = a.x+tt.farX, a.y+tt.farY
			sendFieldAction(t, n, 1, uint32(tt.id))
			if a.casting {
				t.Errorf("started out of range (%d,%d)", tt.farX, tt.farY)
				a.casting = false
			}
			m.X, m.Y = a.x+tt.dx, a.y+tt.dy
			sendFieldAction(t, n, 1, uint32(tt.id))
			if !a.casting {
				t.Fatal("rejected reachable start", tt.dx, tt.dy)
			}
			m.X, m.Y = a.x+tt.farX, a.y+tt.farY
			a.castE = 0
			n.step()
			if a.mp != a.maxMP || a.castNext != 0 || a.casting || len(a.segs) > 0 || m.HP != m.Max {
				t.Fatal("committed after target escaped", a.maxMP-a.mp, a.castNext, m.Max-m.HP)
			}
			m.X, m.Y = a.x+tt.dx, a.y+tt.dy
			attackBoss(t, n, 1, uint32(tt.id))
			if a.mp != a.maxMP-a.skillCost(row) || a.castNext != row.CD || m.HP == m.Max {
				t.Fatal("valid edge failed", a.maxMP-a.mp, a.castNext, m.Max-m.HP)
			}
		})
	}
}

func TestPointClickRechecksImpact(t *testing.T) {
	s, _, players := mazeFixture(t)
	a := players[0].act
	a.x, a.y = 24, 32
	s.mobs = nil
	for _, x := range []int{23, 25, 27} {
		s.mobs = append(s.mobs, night.MobActor{X: x, Y: a.y, HP: 9999, Max: 9999, Zone: a.zoneKey, Level: 1, Kind: 'M'})
	}
	const reach = 5000
	// Targets 1 and 2 tie at one cell. The explicit choice is farther away.
	check := func(target, want uint32) {
		t.Helper()
		aim, id := s.aimLocked(a, target, reach)
		hit := s.strikeOne(a, night.B, reach, false, target)
		if id != want || hit.eid != want || (want != 0 && hit.dmg <= 0) {
			t.Fatalf("target %d aim %d hit %+v, want %d", target, id, hit, want)
		}
		if want == 0 {
			if aim.x != a.x || aim.y != a.y || hit.dmg != 0 {
				t.Fatalf("redirected miss %d: %+v %+v", target, aim, hit)
			}
		} else if aim.x != s.mobs[want-1].X || aim.y != a.y {
			t.Fatalf("wrong aim %+v", aim)
		}
	}
	check(0, 1)
	check(3, 3)
	before := s.mobs[0].HP
	m := &s.mobs[2]
	m.X = a.x + 6
	check(3, 0)
	m.X = a.x + 3
	m.Zone = "grassland.ravine"
	check(3, 0)
	m.Zone = a.zoneKey
	m.HP = 0
	check(3, 0)
	check(4, 0)
	check(^uint32(0), 0)
	if s.mobs[0].HP != before {
		t.Fatal("redirected to nearest")
	}
	s.mobs[0].HP = 0
	check(0, 2)
	s.mobs = nil
	check(0, 0)
	check(1, 0)
}

func TestNearestFieldTarget(t *testing.T) {
	s, _, players := mazeFixture(t)
	a := players[0].act
	a.job, a.sex, a.x, a.y = 3, 2, 24, 32
	s.mobs = []night.MobActor{
		{X: 27, Y: 35, Zone: a.zoneKey, HP: 10000, Max: 10000},
		{X: 28, Y: 32, Zone: a.zoneKey, HP: 10000, Max: 10000},
		{X: 24, Y: 36, Zone: a.zoneKey, HP: 10000, Max: 10000},
	}
	if aim, ok := s.aim(a, 0, 6000); !ok || aim.x != 28 || aim.y != 32 {
		t.Error("automatic aim should favour four cells over a longer diagonal, then lower EID", aim)
	}
	if hit := s.strikeOne(a, night.B, 6000, false, 0); hit.eid != 2 {
		t.Error("automatic shot diverged from aim", hit.eid)
	}
}

func TestImpactPrimary(t *testing.T) {
	e := &expeditionLab{}
	e.a.x, e.a.y, e.a.job = 20, 20, 2
	mobs := []night.MobActor{
		{X: 21, Y: 20, HP: 100},
		{X: 24, Y: 23, HP: 100},
		{X: 25, Y: 24, HP: 100},
	}
	aim := spellAim{x: 24, y: 23, dir: 1}
	point, _ := night.SkillOf(201)
	area, _ := night.SkillOf(202)
	area.Cap = 1
	for _, row := range []night.Skill{point, area} {
		if got := e.impact(row, aim, mobs, 1, false); len(got) != 1 || got[0].Eid != 2 {
			t.Fatal("preview lost the selected enemy", row.ID, got)
		}
		if got := e.impact(row, aim, mobs, 2, false); len(got) != 0 {
			t.Fatal("accepted out-of-range target", row.ID, got)
		}
	}
	mobs[1].HP = 0
	if got := e.impact(point, aim, mobs, 1, true); len(got) != 0 {
		t.Fatal("point shot changed its target", got)
	}
	if got := e.impact(area, aim, mobs, 1, true); len(got) != 1 || got[0].Eid != 3 {
		t.Fatal("committed ground shot lost its original centre", got)
	}
}
