package gate

import (
	"testing"

	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
)

func TestObjectiveRespawn(t *testing.T) {
	s, _, players := mazeFixture(t)
	a, b := players[0].act, players[1].act
	count := 0
	for _, original := range s.mobs {
		if !(original.WorldBoss && bossSeal(original.Zone) != 0) && original.Name != "破门兽" {
			continue
		}
		count++
		t.Run(original.Zone, func(t *testing.T) {
			s.mobs = []night.MobActor{original}
			m := &s.mobs[0]
			key, x, y := parentOf(m.Zone), m.BornX, m.BornY
			wait := x - 4
			path, ok := route(s.terrain(key), wait, y, x, y, key)
			if !s.walkable(key, wait, y) || zoneAt(key, wait, y) != m.Zone || !ok || len(path) != 4 {
				t.Fatalf("%s wait (%d,%d) to spawn (%d,%d): %v", m.Name, wait, y, x, y, path)
			}
			for _, step := range path {
				if _, exit := walkExit(key, step.x, step.y); exit {
					t.Fatal("approach crossed a portal", step)
				}
			}
			if m.Name == "破门兽" {
				approach, ok := route(s.terrain(key), 8, 32, wait, y, key)
				if !ok {
					t.Fatal("no approach from entrance")
				}
				for _, step := range approach {
					if _, exit := walkExit(key, step.x, step.y); exit || (step.x-x)*(step.x-x)+(step.y-y)*(step.y-y) <= 9 {
						t.Fatal("approach blocked respawn or crossed a portal", step)
					}
				}
				t.Log("outpost entrance to wait:", len(approach), "steps")
			}
			t.Logf("%s wait (%d,%d) → spawn (%d,%d)", m.Name, wait, y, x, y)
			a.mapKey, a.zoneKey, a.x, a.y = key, m.Zone, wait, y
			b.mapKey, b.zoneKey = "grassland", "grassland.farm"
			now := int(s.cap.Tick())
			m.HP, m.DeadAt = 0, now-899
			s.stepMobs()
			if m.HP > 0 {
				t.Fatal("early revival")
			}
			m.DeadAt--
			a.x = x
			s.stepMobs()
			if m.HP > 0 {
				t.Fatal("standing at spawn must block revival")
			}
			a.x = wait
			s.stepMobs()
			if m.HP != m.Max {
				t.Fatal("solo wait four cells away failed")
			}
			m.HP, m.DeadAt = 0, now-900
			b.mapKey, b.zoneKey = key, m.Zone
			for _, d := range [][2]int{{-3, 0}, {-2, -2}, {-3, -1}} {
				b.x, b.y = x+d[0], y+d[1]
				s.stepMobs()
				if (m.HP > 0) != (d[0]*d[0]+d[1]*d[1] > 9) {
					t.Fatal("incorrect protection radius", d, m.HP)
				}
			}
		})
	}
	if count != 6 {
		t.Fatal("missing objectives", count)
	}
}

func TestOutpostAssist(t *testing.T) {
	s, db, players := mazeFixture(t)
	killer, helper := players[0], players[1]
	a, b := killer.act, helper.act
	advance := func(p *actor, level int) {
		t.Helper()
		xp := progress.Total(level) - progress.Total(p.training.Level) - p.training.XP
		tr, err := db.Train(p.cid, progress.Reward{XP: xp})
		if err != nil || tr.Level != level {
			t.Fatal("level", tr, err)
		}
		p.setTraining(tr)
	}
	for i := range s.mobs {
		m := &s.mobs[i]
		if m.Zone != "elfwood.post" || m.Name != "破门兽" || !m.Elite {
			continue
		}
		advance(a, 140)
		advance(b, 79)
		for _, n := range players {
			p := n.act
			p.mapKey, p.zoneKey, p.x, p.y = parentOf(m.Zone), m.Zone, m.X, m.Y
			n.noteLocked()
		}
		b.advances = 32 // Guardian first must not bypass the outpost proof.
		helper.saveTrail()
		eid := uint32(i + 1)
		m.Name = "木卫"
		side := killer.payKill(landHit{eid: eid, elite: true, level: m.Level, mx: m.X, my: m.Y, hits: attackers{a.cid: {}, b.cid: {}}})
		if a.advances != 0 || len(side.proofs) != 0 {
			t.Fatal("other elites must not grant the outpost proof")
		}
		m.Name = "破门兽"
		joinBossParty(t, s, a, b)
		// Only the Lv79 opener is in range for random materials. The Lv140
		// finisher still gets personal gear, but no first-kill gem.
		opener := *b
		opener.hunt.Beasts = 14 // no personal milestones in the control
		_, control := fieldRewards(&opener, m.Level, true, eid, int(s.cap.Tick()))
		want := map[int]int{}
		for _, g := range control {
			if g.Tpl >= 2000000 {
				want[g.Tpl]++
			}
		}
		before := len(s.ground)
		m.HP = 100000
		attackBoss(t, helper, eid, 0)
		if m.HP >= 100000 || m.HP == 0 {
			t.Fatal("missing helper hit", m.HP)
		}
		s.parties.leave(b.cid)
		if s.parties.partyOf(b.cid) != 0 {
			t.Fatal("helper must be solo when the guardian falls")
		}
		m.HP = 1
		attackBoss(t, killer, eid, 0)
		if m.HP != 0 || !a.knows(105) || a.knows(106) || a.honours() != 0 || b.advances != 48 || b.knows(105) || b.knows(106) {
			t.Fatal("wrong proof or skill gate", m.HP, a.advances, b.advances)
		}
		b.advances = 0
		helper.loadTrail()
		advance(b, 80)
		if !b.knows(105) || b.knows(106) {
			t.Fatal("outpost proof not durable", b.advances)
		}
		advance(b, 140)
		if !b.knows(106) || b.honours() != 4 {
			t.Fatal("sixth skill unavailable", b.advances)
		}
		for _, item := range s.ground[before:] {
			if item.Tpl >= 2000000 {
				if item.Owner != b.cid || want[item.Tpl] == 0 {
					t.Fatal("unexpected boss reward or duplicate", item, want)
				}
				want[item.Tpl]--
				checkRights(t, s, item, b.cid, 0, 1)
				checkRights(t, s, item, a.cid, 0, 4)
			} else if item.Owner != a.cid {
				t.Fatal("lost personal starter gear or coins", item)
			}
		}
		for tpl, n := range want {
			if n != 0 {
				t.Fatal("finisher removed opener's materials", tpl, n)
			}
		}
		return
	}
	t.Fatal("missing outpost guardian")
}
