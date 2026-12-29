package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/wire"
)

func TestJobMasteryReady(t *testing.T) {
	s := &NxServer{world: "next", rules: "beta"}
	for _, caps := range []uint32{contract.RequiredCaps, contract.RequiredCaps | contract.BitTraining, contract.SupportedCaps &^ contract.BitTraining, contract.SupportedCaps} {
		fields, err := wire.Parse(readyBody(s, caps))
		if err != nil {
			t.Fatal(err)
		}
		m := wire.FieldMap(fields)
		v, present := u8(m[24])
		if caps&contract.BitTraining == 0 {
			if _, ok := m[24]; ok {
				t.Fatal("sent training flags without negotiation")
			}
		} else if !present || v&128 == 0 {
			t.Fatal("missing field movement slows", caps, v)
		} else if v&23 != 23 {
			t.Fatal("missing mastery, offhand, accessory or main-hand range flag", caps, v)
		} else if (v&8 != 0) != (caps&contract.BitItems != 0) {
			t.Fatal("field sales require item and training capabilities", caps)
		} else if (v&64 != 0) != (caps&contract.BitItems != 0) {
			t.Fatal("guard salvage requires item and training capabilities", caps, v)
		}
		if _, present := m[23]; present != contract.SupportsSatchel(caps) {
			t.Fatal("satchel flags changed", caps)
		}
	}
}

func TestJobMasteryCommittedFieldHit(t *testing.T) {
	s, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	for i := range 49 {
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
	if !a.knows(104) || a.training.Job != 49 {
		t.Fatal("fixture", a.training)
	}
	var first int
	for i := range 2 {
		before := [2]int{s.mobs[0].HP, s.mobs[1].HP}
		a.castNext, a.busyUntil = 0, 0
		sendFieldAction(t, n, 1, 104)
		if !a.casting {
			t.Fatal("missing cast", i)
		}
		a.castE = 0
		n.step()
		rows, err := wire.Parse(selfBody(n, a, 0))
		if err != nil {
			t.Fatal(err)
		}
		job, _ := wire.U32(wire.FieldMap(rows)[27])
		dmg := before[0] - s.mobs[0].HP
		t.Logf("skill=104 job=%d->%d targets=2 hit=%d second=%d shield=%d", 49+i, job, dmg, before[1]-s.mobs[1].HP, a.barrier)
		if int(job) != 50+i || before[1] <= s.mobs[1].HP || dmg <= 0 {
			t.Fatal("practice or impact")
		}
		if i == 0 {
			first = dmg
		}
		if i > 0 && dmg <= first {
			t.Fatal("earned tier has no effect on the next cast")
		}
		if want := (a.maxHP / 8) * (100 + i) / 100; a.barrier != want {
			t.Fatal("shield", a.barrier, want)
		}
	}
	tr, err := db.Training(a.cid)
	if err != nil || tr.Job != 51 {
		t.Fatal(tr, err)
	}
}

func TestJobMasteryBoundaries(t *testing.T) {
	levels := [...]int{10, 35, 80, 140, 180}
	for k, cut := range []int{50, 250, 1000, 4000, 12000} {
		for _, job := range []int{1, 2, 3, 4, 5, 6, 90} {
			for _, row := range [][3]int{{cut - 1, levels[k], k}, {cut, levels[k] - 1, k}, {cut, levels[k], k + 1}} {
				a := actor{job: job, level: row[1], training: progress.Training{Job: row[0], Level: row[1]}}
				coeff, p := a.commitStrike(job*100+1, 13731)
				p.attack = 627
				m := night.MobActor{Armor: 25, HP: 10000}
				dmg, _ := p.damage(&a, &m, 0, coeff)
				want := night.Strike(627, 13731, 25, row[1], night.B+100*row[2], false, false, false)
				if dmg != want {
					t.Fatalf("job %d tier %d lv %d mastery %d got %d want %d", job, row[2], row[1], row[0], dmg, want)
				}
			}
		}
	}
}

func TestJobMasteryRoundingBeforeCrit(t *testing.T) {
	// 17 * 1.15 rounds down to 19. Adding 5% here still gives 19,
	// then 28 on crit. Boosting the coefficient would produce 30,
	// and applying mastery after the crit would produce 29.
	a := actor{cid: 1, job: 2, level: 180, training: progress.Training{Job: 12000}}
	p := a.skillPower(201)
	p.attack, p.critBonus = 17, 10000
	m := night.MobActor{HP: 100}
	if dmg, crit := p.damage(&a, &m, 1, 11500); !crit || dmg != 28 {
		t.Fatal("rounded base, mastery, crit", dmg, crit)
	}
}

func TestJobMasteryWindStep(t *testing.T) {
	n := windFixture(t)
	a := n.act
	a.training.Job = 50
	before := a.training
	sendWind(t, n, 82, 142, 0, sceneOrigin(t, n))
	if !a.casting || !a.castStep {
		t.Fatal("missing wind step")
	}
	a.castE = 0
	n.step()
	self := leapFrame(t, n, wire.MsgSelf)
	shield, _ := wire.U32(self[58])
	want := (a.maxHP / 8) * 101 / 100
	if want <= a.maxHP/8 || int(shield) != want || a.barrier != want || a.training != before {
		t.Fatal("shield without practice", shield, want, a.training, before)
	}
}

func TestJobMasteryOnlyOnDirectCommittedSkills(t *testing.T) {
	a := actor{job: 2, level: 180, training: progress.Training{Level: 180, Job: 12000}}
	coeff, p := a.commitStrike(201, 13731)
	if coeff != 13731 || p.mastery != 5 || a.strikePower().mastery != 0 || a.skillPower(101).mastery != 0 || a.skillPower(0).mastery != 0 {
		t.Fatal("basic, unrelated skill, or listed coefficient changed", coeff, p)
	}
	p.attack = 627
	m := night.MobActor{Armor: 25, HP: 10000}
	plain := p
	plain.mastery = 0
	a.training.Job = 0
	dmg, _ := p.damage(&a, &m, 0, coeff)
	want := night.Strike(627, coeff, 25, 180, 10500, false, false, false)
	if dmg != want || a.skillPower(201).mastery != 0 {
		t.Fatal("lost snapshot", dmg, want)
	}
	if (ember{power: p}).damage(&a, &m) != (ember{power: plain}).damage(&a, &m) {
		t.Fatal("burn inherited direct gain")
	}
	a.training.Noa = progress.Jobless
	a.training.Job = 250
	if a.skillPower(201).mastery != 2 || a.skillPower(101).mastery != 0 {
		t.Fatal("retained school only")
	}
	// Flat focus and percentage finishers affect the coefficient once,
	// before the separate profession gain.
	a.job, a.charge, a.training.Noa = 5, 5, 0
	base, p := a.commitStrike(506, 17000)
	if base != 22100 || p.mastery != 2 || p.spent != 5 || a.charge != 0 {
		t.Fatal("finisher payment", base, p)
	}
	p.attack = 1000
	a.maxHP, a.hp = 10000, 5000
	a.rally(506, 30, 3, p)
	if a.hp != 5510 || a.shieldTotal(30) != 918 {
		t.Fatal("finisher direct effects", a.hp, a.shieldTotal(30))
	}
	a.charge, a.lastSkill = 0, 0
	a.rally(502, 40, 1, a.skillPower(502))
	if a.charge != 1 || a.barrier != 1275 {
		t.Fatal("resource gain changed", a.charge, a.barrier)
	}
}

func TestJobMasteryBlessingUsesCasterSnapshot(t *testing.T) {
	caster := actor{cid: 1, job: 4, level: 180, training: progress.Training{Level: 180, Job: 12000}, charge: 5, zoneKey: "grassland.farm", maxHP: 10000, hp: 5000}
	friend := actor{cid: 2, job: 1, zoneKey: caster.zoneKey, maxHP: 20000, hp: 10000}
	_, power := caster.commitStrike(406, 10000)
	caster.training.Job = 0
	b := caster.blessingFor(406, power)
	caster.rally(406, 100, 2, power)
	if !b.apply(&friend) || friend.hp != 12520 || friend.barrier != 1050 || caster.hp != 6260 || caster.charge != 0 {
		t.Fatal("blessing", friend.hp, friend.barrier, caster.hp, caster.charge)
	}
	friend.hp = friend.maxHP
	friend.barrier = 2000
	if b.apply(&friend) || friend.hp != friend.maxHP || friend.barrier != 2000 {
		t.Fatal("overheal or shield downgrade")
	}
	// No extra tick of the passive group heal at high mastery.
	caster.job, caster.training.Job = 1, 12000
	caster.hp = 5000
	caster.rally(102, 300, 2, caster.skillPower(102))
	if caster.hp != 5800 {
		t.Fatal("passive affected", caster.hp)
	}
}
