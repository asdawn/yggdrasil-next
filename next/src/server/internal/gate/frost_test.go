package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/wire"
)

func TestFrostNovaCapability(t *testing.T) {
	_, _, players := mazeFixture(t)
	n := players[0]
	a := n.act
	for _, tc := range []struct {
		job, level, proof int
		drop              uint32
		want, learned     bool
	}{
		{2, 1, 0, 0, true, false},
		{2, 140, 16, 0, true, false},
		{2, 140, 48, 0, true, true},
		{2, 140, 48, contract.BitTraining, true, true},
		{2, 140, 48, contract.BitFieldUI, false, false},
		{3, 140, 48, 0, false, true},
	} {
		a.job, a.level, a.advances = tc.job, tc.level, tc.proof
		n.offered = contract.SupportedCaps &^ tc.drop
		fields, err := wire.Parse(selfBody(n, a, 0))
		if err != nil {
			t.Fatal(err)
		}
		f := wire.FieldMap(fields)
		caps, _ := u8(f[63])
		mask, _ := u8(f[32])
		if (caps&128 != 0) != tc.want || (caps&64 != 0) != (tc.drop == 0) || (mask&32 != 0) != tc.learned {
			t.Fatal(tc, caps, mask)
		}
	}
}

func TestFrostNovaProofAndScriptImmunity(t *testing.T) {
	s, _, players := mazeFixture(t)
	a := players[0].act
	a.job, a.mapKey, a.zoneKey, a.x, a.y = 2, "elfwood", "elfwood.post", 69, 32
	a.level, a.advances = 140, 48
	m := leapMob(72, 32)
	m.Zone, m.Name, m.Elite, m.Acc = a.zoneKey, "破门兽", true, 900
	guard := night.Encounter(a.zoneKey, "守卫", 'M', 140, 0, false, 72, 32)
	guard.Acc = 900
	s.mobs = []night.MobActor{m, guard}
	row, _ := night.SkillOf(night.FrostNova)
	seg := pendSeg{skill: row.ID, coeff: row.Coeff, reach: row.TargetReach(), power: strikePower{attack: 350, level: 140}}
	if hits := s.strikeArea(a, seg, row.Shape(), false); len(hits) != 2 {
		t.Fatal(hits)
	}
	for i := range s.mobs {
		foe := &s.mobs[i]
		foe.Tick(1, 69, 32, 0, false, nil)
		if foe.HP == foe.Max || foe.X != 71 {
			t.Fatal("damage and movement expected", foe)
		}
	}
}

func TestFrostNovaCommit(t *testing.T) {
	s, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	tr, err := db.Train(a.cid, progress.Reward{XP: progress.Total(140)})
	if err != nil {
		t.Fatal(err)
	}
	a.job, a.advances, a.x, a.y = 2, 48, 24, 32
	a.setTraining(tr)
	a.hp, a.mp = a.maxHP, a.maxMP
	row, code := a.fieldSpell(night.FrostNova, false)
	if code != 0 || row.LocksArea() || row.TargetReach() != 3500 || row.Cap != 8 {
		t.Fatal(code, row)
	}
	// The ninth foe is selected. Targets behind the caster and inside
	// the radius are eligible, the tenth enemy at four cells is not.
	s.mobs = nil
	for i := 0; i < 10; i++ {
		x := 27
		if i == 0 {
			x = 21
		} else if i == 9 {
			x = 28
		}
		m := leapMob(x, 32)
		m.Acc, m.Level = 900, 140
		s.mobs = append(s.mobs, m)
	}
	mp := a.mp
	sendFieldAction(t, n, 9, night.FrostNova)
	if !a.casting || a.mp != mp {
		t.Fatal("windup")
	}
	n.stepCastLocked(a.castE)
	if mp-a.mp != a.skillCost(row) || a.castNext != a.castE+row.CD || a.training.Skills[5] != 1 {
		t.Fatal("cost, cooldown or practice", mp-a.mp, a.castNext, a.training)
	}
	count := 0
	for i := range s.mobs {
		m := &s.mobs[i]
		hit := m.HP < m.Max
		if hit {
			count++
		}
		x := m.X
		m.Tick(a.castE, 24, 32, 0, false, nil)
		if (m.X == x) != hit || i == 9 && hit || (i == 0 || i == 8) && !hit {
			t.Fatal("wrong targets or binding", i, hit, m)
		}
	}
	if count != 8 {
		t.Fatal(count)
	}
}
