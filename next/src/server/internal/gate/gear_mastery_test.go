package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func TestGearMasteryCapability(t *testing.T) {
	_, _, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.pots.HPUntil, a.pots.MPUntil, a.lockerTotal = 12, 32, 1
	a.runes.first = 2000033
	a.hunt.Book3, a.advances = true, 48
	a.level = 180
	for _, job := range []int{1, 2, 3, 4, 5, 6, 90} {
		a.job = job
		original := a.fieldSkillCaps()
		for _, drop := range []uint32{0, contract.BitTraining, contract.BitFieldUI, contract.BitTraining | contract.BitFieldUI} {
			n.offered = contract.SupportedCaps &^ drop
			fields, err := wire.Parse(selfBody(n, a, 0))
			if err != nil || len(fields) > 64 {
				t.Fatal("SELF field budget", job, len(fields), err)
			}
			body := wire.FieldMap(fields)
			got, present := u8(body[63])
			_, trained := wire.U32(body[29])
			want := original
			if drop == 0 {
				want |= 64
			}
			if drop&contract.BitFieldUI != 0 {
				want = 0
			}
			if got != want || present != (want != 0) || trained != (drop&contract.BitTraining == 0) {
				t.Fatal("SELF capability", job, drop, got, want, present, trained)
			}
		}
	}
}

func TestGearMasteryGates(t *testing.T) {
	// A 200-tick probe separates all five tiers at 20 Hz. Live spells
	// are shorter, so consecutive tiers may round to the same duration.
	probe := night.Skill{Job: 1, ID: 104, No: 4, CD: 200}
	a := actor{job: 1, sex: 1, mainTemplate: 1001001}
	for i, tc := range []struct{ level, points int }{
		{10, 25}, {35, 100}, {80, 400}, {140, 1200}, {180, 3000},
	} {
		for _, edge := range []struct{ level, points, want int }{
			{tc.level - 1, 3000, 200 - i},
			{200, tc.points - 1, 200 - i},
			{tc.level, tc.points, 199 - i},
		} {
			a.level, a.training.Gear = edge.level, edge.points
			if got := a.empowered(probe).CD; got != edge.want {
				t.Errorf("Lv%d gear %d: got %d want %d", edge.level, edge.points, got, edge.want)
			}
		}
	}
	a.mainTemplate = 0
	if got := a.empowered(probe).CD; got != probe.CD {
		t.Fatal("empty hand", got)
	}
}

func TestGearMasteryWindRuneAndHero(t *testing.T) {
	row, _ := night.SkillOf(104)
	a := actor{job: 1, sex: 1, mainTemplate: 1001001, level: 180}
	a.runes = inscription{first: 2000031, haste: 100}
	for _, tc := range []struct{ points, second, want int }{
		{0, 0, 138}, {3000, 0, 135}, {0, 2000032, 127}, {3000, 2000032, 124},
	} {
		a.training.Gear, a.runes.second = tc.points, tc.second
		if got := a.empowered(row); got.CD != tc.want || got.MP != row.MP || got.Wind != row.Wind || got.Rec != row.Rec || got.Coeff != row.Coeff {
			t.Errorf("mastery %+v: %+v", tc, got)
		}
	}
	hero := actor{job: 90, sex: 2, level: 180, mainTemplate: 1090001}
	hero.training = progress.Training{Level: 180, Gear: 2998}.Earn(progress.Reward{Practice: true}, true)
	moon, _ := night.SkillOf(9004)
	if hero.training.Gear != 3000 || hero.empowered(moon).CD != 59 {
		t.Fatal("hero weapon", hero.training, hero.empowered(moon))
	}
}

func TestGearMasteryOnNextCast(t *testing.T) {
	s, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	for i := 0; i < 24; i++ {
		r := progress.Reward{Practice: true}
		if i == 0 {
			r.XP = progress.Total(40)
		}
		tr, err := db.Train(a.cid, r)
		if err != nil {
			t.Fatal(err)
		}
		a.setTraining(tr)
	}
	a.hunt.Book4 = true
	a.x, a.y, a.hp, a.mp = 24, 32, a.maxHP, a.maxMP
	n.writeSnapshot()
	s.mobs = []night.MobActor{leapMob(25, 32), leapMob(25, 33)}
	if a.training.Gear != 24 || !a.knows(104) || a.mainTemplate == 0 {
		t.Fatal("unexpected kit", a.training, a.mainTemplate)
	}
	for i, want := range []int{140, 139} {
		before := [2]int{s.mobs[0].HP, s.mobs[1].HP}
		a.castNext, a.busyUntil = 0, 0 // only the fixture clock is stopped
		sendFieldAction(t, n, 1, 104)
		if !a.casting {
			t.Fatal("start", i)
		}
		a.castE = 0
		n.step()
		fs, err := wire.Parse(selfBody(n, a, 0))
		if err != nil {
			t.Fatal(err)
		}
		row := wire.FieldMap(fs)
		value, _ := wire.U32(row[29])
		remaining, _ := wire.U16(row[41])
		total, _ := wire.U16(row[42])
		t.Logf("skill=104 mastery=%d->%d deadline=%d remaining=%d total=%d", 24+i, value, a.castNext, remaining, total)
		if s.mobs[0].HP >= before[0] || s.mobs[1].HP >= before[1] || int(value) != 25+i || a.castNext != want || int(remaining) != want || int(total) != want {
			t.Fatal("multiple targets must grant one practice and only change the next cooldown")
		}
	}
	broken := []nxstore.Holding{{Tpl: a.mainTemplate, Container: nxstore.BoxEquip, Slot: 1, MaxDur: 1000, Dur: 0}}
	n.prepareEquipment(broken)
	n.writeEquippedSnapshot(broken)
	row, _ := night.SkillOf(104)
	if a.mainTemplate != 0 || a.empowered(row).CD != 140 || a.castNext != 139 || a.castCD != 139 {
		t.Fatal("weapon break must affect future casts only")
	}
}
