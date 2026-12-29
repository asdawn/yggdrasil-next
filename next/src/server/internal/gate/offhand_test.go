package gate

import (
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
	"testing"
)

func TestOffhandEffectiveStats(t *testing.T) {
	rules := atlasPack(t).Runes
	for _, tc := range []struct {
		job, main, off int
		bonus          handBonus
	}{
		{1, 1001080, 1011080, handBonus{armour: 25, skill: 104}},
		{3, 1002080, 1012080, handBonus{crit: 200, skill: 301}},
		{3, nxstore.SpineBow, 1012080, handBonus{crit: 200, skill: 301}},
		{2, 1003080, 1013080, handBonus{mana: 90, skill: 202}},
		{4, 1004080, 1014080, handBonus{mana: 90, skill: 402}},
		{5, 1005080, 1015080, handBonus{crit: 150, skill: 501}},
	} {
		a := actor{job: tc.job, level: 80, sex: 1, training: progress.Training{Level: 80, Job: 12000}}
		if tc.job == 3 || tc.job == 4 {
			a.sex = 2
		}
		main := nxstore.Holding{Tpl: tc.main, Container: nxstore.BoxEquip, Slot: 1, Dur: 1, MaxDur: 1000}
		off := nxstore.Holding{Tpl: tc.off, Container: nxstore.BoxEquip, Slot: 2, Dur: 1, MaxDur: 1000, Grade: 1}
		a.loadEquipment([]nxstore.Holding{main}, rules)
		mp, arm, mask, before := a.maxMP, a.arm, learnedMask(&a), a.training
		row, _ := night.SkillOf(tc.bonus.skill)
		cost := a.skillCost(row)
		a.mp = mp
		a.loadEquipment([]nxstore.Holding{off, main}, rules)
		if a.skillCost(row) != cost {
			t.Fatal("extra mana raised skill cost", tc.off, cost, a.skillCost(row))
		}
		power := a.skillPower(tc.bonus.skill)
		if a.offhand != tc.bonus || a.arm != arm+tc.bonus.armour || a.maxMP != mp+tc.bonus.mana || a.mp != mp || power.critBonus != tc.bonus.crit || power.mastery != 11 {
			t.Fatalf("%d stats %+v, power %+v, arm %d, MP %d/%d", tc.off, a.offhand, power, a.arm, a.mp, a.maxMP)
		}
		if a.training != before || mask != learnedMask(&a) || a.skillPower(100*tc.job+3).mastery != 3 || a.strikePower().mastery != 0 {
			t.Fatal("unrelated skill, book or practice changed", tc.off)
		}
		a.training.Noa = progress.Jobless
		a.loadEquipment([]nxstore.Holding{main, off}, rules)
		if a.offhand != tc.bonus {
			t.Fatal("same school on jobless path", tc.off)
		}
		a.training = before
		for _, i := range []int{0, 1} {
			gear := []nxstore.Holding{main, off}
			gear[i].Dur = 0
			a.mp = a.maxMP
			a.loadEquipment(gear, rules)
			if a.offhand != (handBonus{}) || a.arm != arm || a.maxMP != mp || a.mp != mp || a.skillPower(tc.bonus.skill).mastery != 3 {
				t.Fatal("broken hand", i, tc.off, a.offhand, a.mp)
			}
		}
		if power.mastery != 11 || power.critBonus != tc.bonus.crit {
			t.Fatal("lost committed bonus", tc.off)
		}
		off.Tpl += 1
		a.loadEquipment([]nxstore.Holding{main, off}, rules)
		if a.offhand != (handBonus{}) {
			t.Fatal("overlevel offhand", off)
		}
	}
}

func TestOffhandShieldField(t *testing.T) {
	s, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	tr, err := db.Train(a.cid, progress.Reward{XP: progress.Total(40)})
	if err != nil {
		t.Fatal(err)
	}
	a.setTraining(tr)
	a.hunt.Book4 = true
	a.x, a.y = 24, 32
	n.writeSnapshot()
	arm := a.arm
	if _, err := db.GiveDrop(a.cid, 1011022, 0, 1, 0); err != nil {
		t.Fatal(err)
	}
	holds, err := db.Holdings(a.cid)
	if err != nil {
		t.Fatal(err)
	}
	var shield nxstore.Holding
	for _, h := range holds {
		if h.Tpl == 1011022 {
			shield = h
		}
	}
	n.onItem(itemMoveRequest(t, a, shield, 2, nxstore.BoxEquip, 2))
	if a.arm != arm+8 || a.hands[1] != shield.IID || a.offhand.skill != 104 {
		t.Fatal("shield equip", a.arm, arm, a.hands, shield)
	}
	s.mobs = []night.MobActor{leapMob(25, 32), leapMob(25, 33)}
	sendFieldAction(t, n, 1, 104)
	if !a.casting {
		t.Fatal("missing cast")
	}
	a.castE = 0
	n.step()
	current, ok := n.holding(shield.IID)
	if !ok || current.Dur != 999 || a.barrier != (a.maxHP/8)*108/100 {
		t.Fatal("cast", current, a.barrier, a.maxHP)
	}
	t.Logf("shield L22 armor %d -> %d shout %d -> %d durability %d", arm, a.arm, a.maxHP/8, a.barrier, current.Dur)
	n.onItem(itemMoveRequest(t, a, current, 3, nxstore.BoxBag, 0))
	if a.arm != arm || a.offhand != (handBonus{}) || a.hands[1] != 0 || a.skillPower(104).mastery != 0 {
		t.Fatal("leftover after stow", a.offhand, a.hands)
	}
	a.mapKey, a.zoneKey, a.x, a.y = "royalia", "royalia.city", 27, 35
	n.noteLocked()
	const price = 5 // One durability on a level 22 shield costs ceil(22/5).
	if _, _, err := db.GrantCoin(a.cid, price); err != nil {
		t.Fatal(err)
	}
	n.loadPurse(a.cid)
	current, ok = n.holding(shield.IID)
	if !ok {
		t.Fatal("lost shield")
	}
	n.onPrice(mendPeerRequest(a, current))
	leapFrame(t, n, wire.MsgQuote)
	if a.quoteTotal != price {
		t.Fatal("Lv22 shield quote", a.quoteTotal, price)
	}
	before := a.coins
	n.onConfirm(forgeAccept(a))
	current, ok = n.holding(shield.IID)
	if !ok || current.Dur != 1000 || before-a.coins != price {
		t.Fatal("repair", current, before, a.coins)
	}
	t.Logf("shield L22 repair %d AQUA", before-a.coins)
}

func TestOffhandRepairRates(t *testing.T) {
	for _, tc := range []struct {
		tpl  int
		want int64
	}{
		{1011001, 1}, {1012020, 4}, {1012021, 5}, {1012025, 5}, {1012026, 6},
		{1013050, 6}, {1013061, 7}, {1014085, 14}, {1014180, 14}, {1015200, 14},
		{1001020, 20}, {1034050, 30}, {1063080, 60}, {1074040, 30},
	} {
		h := nxstore.Holding{Tpl: tc.tpl, Grade: 1, Dur: 975, MaxDur: 1000}
		if cost, ok := repairFee(h); !ok || cost != 25*tc.want {
			t.Fatal("rate", tc, cost, ok)
		}
	}
}

func TestOffhandInactivePairWear(t *testing.T) {
	s, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.x, a.y = 24, 32
	for i := 0; i < 50; i++ {
		if _, err := db.SaveImpact(a.cid, nxstore.FieldImpact{MapKey: a.mapKey, X: a.x, Y: a.y, HP: 240, CampPenalty: true}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.GiveDrop(a.cid, 1011001, 0, 1, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Relocate(a.cid, 2, nxstore.BoxBag, 0, nxstore.BoxEquip, 2); err != nil {
		t.Fatal(err)
	}
	n.loadPurse(a.cid)
	n.writeSnapshot()
	a.mp = a.maxMP
	if a.mainTemplate != 0 || a.offhand.skill != 0 {
		t.Fatal("broken pair enabled")
	}
	s.mobs = []night.MobActor{leapMob(25, 32)}
	before := s.mobs[0].HP
	for _, id := range []uint32{0, 101} {
		a.busyUntil = 0
		sendFieldAction(t, n, 1, id)
		if id != 0 {
			if !a.casting {
				t.Fatal("missing skill")
			}
			a.castE = 0
			n.step()
		}
		current := s.mobs[0].HP
		if current >= before {
			t.Fatal("no actual damage", id, before, current)
		}
		before = current
		items, err := db.Holdings(a.cid)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range items {
			if h.Slot == 2 && h.Container == nxstore.BoxEquip && h.Dur != 1000 {
				t.Errorf("action %d wore an inactive shield: %d", id, h.Dur)
			}
		}
	}
}

func TestOffhandCommittedBlessing(t *testing.T) {
	a := actor{cid: 1, job: 4, level: 80, zoneKey: "grassland.farm", hp: 5000, maxHP: 10000}
	if a.offhandBonus(1004080, 1013080) != (handBonus{}) || a.offhandBonus(1003080, 1013080) != (handBonus{}) {
		t.Fatal("foreign pair")
	}
	a.offhand = a.offhandBonus(1004080, 1014080)
	_, power := a.commitStrike(402, 16900)
	a.offhand = handBonus{}
	b := a.blessingFor(402, power)
	a.rally(402, 100, 1, power)
	friend := actor{cid: 2, zoneKey: a.zoneKey, hp: 10000, maxHP: 20000}
	if !b.apply(&friend) || friend.hp != 10432 || friend.barrier != 1080 || a.hp != 5216 || a.barrier != 1080 || a.charge != 1 {
		t.Fatal("snapshot", a.hp, a.barrier, friend.hp, friend.barrier, a.charge)
	}
}
