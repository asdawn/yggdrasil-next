package gate

import (
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"testing"
)

func TestFieldSlowCommit(t *testing.T) {
	for _, skill := range []int{night.LeapStrike, night.IceFall} {
		s, db, players := mazeFixture(t)
		n := players[0]
		a := n.act
		tr, err := db.Train(a.cid, progress.Reward{XP: progress.Total(140)})
		if err != nil {
			t.Fatal(err)
		}
		row, _ := night.SkillOf(skill)
		a.job, a.advances, a.x, a.y = row.Job, 48, 24, 32
		a.hunt.Book2, a.hunt.Book3, a.hunt.Book4 = true, true, true
		a.setTraining(tr)
		updateLimits(a)
		a.mp, a.hp = a.maxMP, a.maxHP
		gain := 80
		if skill == night.IceFall {
			gain = 70
		}
		s.mobs = nil
		for i := 0; i < row.Cap+2; i++ {
			x := 28
			if i == row.Cap+1 {
				x = 31
			}
			m := leapMob(x, 32)
			m.Level, m.Elite = 140, i%2 == 0
			s.mobs = append(s.mobs, m)
		}
		mp := a.mp
		sendFieldAction(t, n, uint32(row.Cap+1), uint32(skill))
		if !a.casting || a.mp != mp {
			t.Fatal("windup", skill)
		}
		n.stepCastLocked(a.castE)
		if mp-a.mp != a.skillCost(row) || a.castNext != a.castE+row.CD || a.training.Skills[row.No-1] != 1 {
			t.Fatal("mana, cooldown or training", skill, mp-a.mp, a.castNext, a.training)
		}
		if (a.x != 24) != (skill == night.LeapStrike) {
			t.Fatal("landing", skill, a.x, a.y)
		}
		count := 0
		for i := range s.mobs {
			m := &s.mobs[i]
			hit := m.HP < m.Max
			want := 100
			if hit {
				want = gain
				count++
			}
			m.Tick(a.castE, m.X-4, m.Y, 0, false, nil)
			if m.Acc != want || i == row.Cap && !hit || i > row.Cap && hit {
				t.Fatal("slowed targets", skill, i, hit, m)
			}
		}
		if count != row.Cap {
			t.Fatal(skill, count, row.Cap)
		}
	}
}

func TestFieldSlowObjectives(t *testing.T) {
	s, _, players := mazeFixture(t)
	a := players[0].act
	a.job, a.level = 2, 140
	a.mapKey, a.zoneKey, a.x, a.y = "elfwood", "elfwood.post", 69, 32
	beast := leapMob(72, 32)
	beast.Zone, beast.Name, beast.Elite = a.zoneKey, "破门兽", true
	elite := beast
	elite.Name = "猎物"
	guard := night.Encounter(a.zoneKey, "守卫", 'M', 140, 0, true, 72, 32)
	s.mobs = []night.MobActor{beast, elite, guard}
	row, _ := night.SkillOf(night.IceFall)
	seg := pendSeg{skill: row.ID, coeff: row.Coeff, reach: row.TargetReach(), power: strikePower{attack: 350, level: 140}, aim: spellAim{x: 72, y: 32}}
	if hits := s.strikeArea(a, seg, row.Shape(), true); len(hits) != 3 {
		t.Fatal(hits)
	}
	for i, want := range []int{85, 70, 100} {
		m := &s.mobs[i]
		m.Tick(1, 69, 32, 0, false, nil)
		if m.HP == m.Max || m.Acc != want {
			t.Fatal(i, want, m)
		}
	}
	for _, spec := range atlas.Bosses {
		for _, skill := range []int{night.LeapStrike, night.IceFall} {
			m := spec.spawnWild()
			m.SlowField(10, skill, respawnObjective(&m))
			m.Next = 200
			m.Tick(11, m.X-6, m.Y, 0, false, nil)
			want := 93
			if m.Kind == 'R' {
				want = 76
			}
			if m.Acc != want {
				t.Fatal("wild boss limit", skill, want, m)
			}
		}
	}
}
