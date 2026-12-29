package gate

import (
	"testing"

	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
)

func TestWarCryFocus(t *testing.T) {
	s, db, players := mazeFixture(t)
	n := players[0]
	a, b := n.act, players[1].act
	tr, err := db.Train(a.cid, progress.Reward{XP: progress.Total(30)})
	if err != nil {
		t.Fatal(err)
	}
	a.setTraining(tr)
	a.hunt.Book2, a.hunt.Book3, a.hunt.Book4 = true, true, true
	a.x, a.y, b.x, b.y = 24, 8, 27, 8
	for _, name := range []string{"normal", "elite", "world_boss", "locked"} {
		t.Run(name, func(t *testing.T) {
			a.castNext, a.busyUntil, a.barrier = 0, 0, 0
			a.mp = a.maxMP
			s.mobs = []night.MobActor{{
				Name: "hunter", Kind: 'R', Zone: a.zoneKey, X: 26, Y: 8, HomeX: 26, HomeY: 8, BornX: 26, BornY: 8,
				Level: 30, HP: 10000, Max: 10000, Atk: 30, Elite: name == "elite", WorldBoss: name == "world_boss",
			}}
			m := &s.mobs[0]
			delete(s.windTarget, 0)
			delete(s.threat, 0)
			if hit := s.resolveHit(b, m, 0, 4000); hit.dmg != 4000 {
				t.Fatal("initial damage", hit.dmg)
			}
			if name == "locked" {
				s.stepMobs()
			}
			sendFieldAction(t, n, 1, 104)
			if !a.casting || a.castE != 3 || m.HP != 6000 || a.barrier != 0 {
				t.Fatal("unexpected starting state", a.casting, a.castE, m.HP, a.barrier)
			}
			a.castE = 0 // stopped fixture clock
			n.step()
			if m.HP >= 6000 || a.barrier != a.maxHP/8 || a.castNext != 140 {
				t.Fatal("lost damage, shield or cooldown", m.HP, a.barrier, a.maxHP, a.castNext)
			}
			s.stepMobs()
			want := b.cid
			if name == "normal" {
				want = a.cid
			}
			if s.windTarget[0] != want {
				t.Fatalf("warrior=%d rival=%d locked=%d want=%d", a.cid, b.cid, s.windTarget[0], want)
			}
		})
	}
}

func TestWarCryTiming(t *testing.T) {
	s := &NxServer{mobs: []night.MobActor{{Kind: 'R', Zone: "cave.well", HP: 100, Chasing: true}}}
	m := &s.mobs[0]
	a, b := &actor{cid: 1}, &actor{cid: 2}
	view := []mobSnap{{cid: 1, x: 3, zone: m.Zone}, {cid: 2, x: 1, zone: m.Zone}}
	check := func(tick uint64, want int64) {
		t.Helper()
		w := s.recentThreat(0, tick, m.Zone, view)
		got, ok := mobFocus(m, view, 0, false, nil, w)
		if !ok || got.cid != want {
			t.Fatalf("tick=%d got %d want %d", tick, got.cid, want)
		}
	}
	s.noteThreat(0, b, 100, 50, false)
	s.noteThreat(0, a, 100, 5, false)
	check(100, 2)
	s.threat[0].warCry(1)
	check(100, 1)
	s.noteThreat(0, b, 120, 5, false)
	check(139, 1)
	check(140, 2)
	s.noteThreat(0, a, 141, 5, false)
	s.threat[0].warCry(1)
	check(141, 1)
	s.noteThreat(0, b, 142, 5, false)
	s.threat[0].warCry(2)
	check(142, 2)
	if s.threat[0].tauntedBy(1) {
		t.Fatal("overlapping war cries stacked")
	}
	view[1].x = 15
	check(143, 1)
	if s.threat[0].tauntedBy(2) {
		t.Fatal("target left pursuit area")
	}
}

func TestWarCryTargetCap(t *testing.T) {
	s, _, players := mazeFixture(t)
	a := players[0].act
	a.x, a.y = 24, 8
	s.mobs = nil
	for _, delta := range [][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}, {2, 0}, {-2, 0}, {3, 0}, {4, 0}} {
		x, y := a.x+delta[0], a.y+delta[1]
		s.mobs = append(s.mobs, night.MobActor{Kind: 'M', Level: 10, Zone: a.zoneKey, X: x, Y: y, HomeX: x, HomeY: y, HP: 10000, Max: 10000})
	}
	r, _ := night.SkillOf(104)
	hits := s.strikeArea(a, pendSeg{coeff: r.Coeff, reach: r.Reach, skill: r.ID}, r.Shape(), false)
	if len(hits) != 6 {
		t.Fatal("target count", len(hits))
	}
	for i := range s.mobs {
		if got := s.threat[i].tauntedBy(a.cid); got != (i < 6) {
			t.Fatalf("target %d taunted=%t", i, got)
		}
	}
	delete(s.threat, 0)
	s.strikeSet(a, r.Coeff, r.Reach, r.Shape(), 0)
	if s.threat[0].tauntedBy(a.cid) {
		t.Fatal("unrelated area reused war cry")
	}
}
