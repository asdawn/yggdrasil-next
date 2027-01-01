package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/attire"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func TestLegendFlash(t *testing.T) {
	p := strikePower{attack: 123, level: 100}
	m := night.MobActor{HP: 10001, Armor: 1000000}
	if flashDamage(&m, p, 9999) != m.HP {
		t.Fatal("ordinary enemy survived")
	}
	m.Elite = true
	double := 2 * night.ResolveStrike(123, 0, 100, night.B, true, false, false)
	counts := map[int]int{}
	for r := range 10000 {
		counts[flashDamage(&m, p, r)]++
	}
	if counts[10001] != 100 || counts[5000] != 2000 || counts[double] != 7900 {
		t.Fatal(counts)
	}
	n, _ := heroFieldFixture(t)
	a := n.act
	a.legend = 16
	n.s.mobs = []night.MobActor{leapMob(25, 32)}
	n.s.mobs[0].Level = 1
	n.s.mobs[0].Elite = false
	if a.mainTemplate != 1090001 {
		t.Fatal(a.mainTemplate)
	}
	a.mainTemplate = 1001001
	if _, code := a.fieldSpell(9007, false); code == 0 {
		t.Fatal("ordinary sword unlocked flash")
	}
	a.mainTemplate = 1090001
	sendFieldAction(t, n, 1, 9007)
	leapFrame(t, n, wire.MsgCast)
	a.castE = 0
	n.step()
	if a.flashUntil != 60*contract.TickHz || n.s.mobs[0].HP != 0 || a.castNext > 20 {
		t.Fatal(a.flashUntil, a.castNext, n.s.mobs[0].HP)
	}
	n.s.fieldHolds.store(a, 1)
	copy := &actor{cid: a.cid, level: a.level}
	n.s.fieldHolds.restore(copy, 22)
	if copy.flashUntil != a.flashUntil {
		t.Fatal("lost cooldown")
	}
	a.busyUntil = 0
	a.castNext = 0
	sendFieldAction(t, n, 1, 9007)
	leapFrame(t, n, wire.MsgReject)
}
func TestLegendRevive(t *testing.T) {
	s, _, ps := mazeFixture(t)
	c, v := ps[0], ps[1]
	c.act.legend, c.act.job = 38, 4
	v.act.hp = 2
	v.hurt(9000)
	if v.act.hp != 0 || v.act.downUntil != int(s.cap.Tick())+60 {
		t.Fatal(v.act.hp, v.act.downUntil)
	}
	r := reviveRequest{cid: c.act.cid, zone: c.act.zoneKey, x: c.act.x, y: c.act.y}
	if !r.eligible(v.act, v.act.downUntil-1) || r.eligible(v.act, v.act.downUntil) {
		t.Fatal("wrong countdown boundary")
	}
	sendFieldAction(t, c, 0, 407)
	if v.act.hp != v.act.maxHP || v.act.downUntil != 0 || v.act.returns != 0 {
		t.Fatal(v.act.hp, v.act.maxHP, v.act.downUntil)
	}
	v.hurt(9000)
	v.resolveDown()
	if v.act.hp != v.act.maxHP || v.act.returns != 1 || v.act.downUntil != 0 {
		t.Fatal("normal respawn did not run")
	}
}
func TestLegendMagic(t *testing.T) {
	a := actor{job: 2, legend: 35, level: 1, hp: 10, maxHP: 100}
	eagle, code := a.fieldSpell(207, false)
	if code != 0 || eagle.Coeff != 24000 || eagle.R1 == 0 || eagle.Cap < 2 {
		t.Fatal(eagle, code)
	}
	a.rally(207, 1, 3, strikePower{})
	if a.hp != 22 || a.blessingFor(207, strikePower{}).heal != 12 {
		t.Fatal(a.hp)
	}
	a.legend = 0
	if _, code := a.fieldSpell(207, false); code == 0 {
		t.Fatal("eagle is exclusive")
	}
	a.job, a.legend = 4, 38
	row, code := a.fieldSpell(401, false)
	base, _ := night.SkillOf(401)
	if code != 0 || row.Coeff != base.Coeff*2 {
		t.Fatal(row)
	}
	a.rally(401, 2, 1, strikePower{})
	if a.hp != 26 || a.luckScale(20) != 10 || !(mobSnap{aqua: true}.elemental("潮巫", 100) == 50) {
		t.Fatal("water")
	}
	p := strikePower{attack: 100, level: 1}
	m := leapMob(25, 32)
	m.Name = "骷髅怪"
	high, _ := p.damage(&a, &m, 1, night.B)
	a.legend = 39
	low, _ := p.damage(&a, &m, 1, night.B)
	if high != low*2 || a.luckScale(20) != 40 {
		t.Fatal(high, low)
	}
	a.level, a.cid, a.zoneKey, a.hunt.Beasts = 20, 1, "grassland.farm", 15
	coins, items := 0, 0
	for i := range 500 {
		a.legend = 0
		gold, one := fieldRewards(&a, 20, false, 1, i)
		a.legend = 39
		rich, two := fieldRewards(&a, 20, false, 1, i)
		if rich != 2*gold || len(two) != 2*len(one) {
			t.Fatal(gold, rich, one, two)
		}
		coins += gold
		items += len(one)
	}
	if coins*items == 0 {
		t.Fatal("missing reward")
	}
}
func TestOutfitBonuses(t *testing.T) {
	_, _, ps := mazeFixture(t)
	n := ps[0]
	a := n.act
	a.job, a.sex, a.level = 1, 1, 20
	var gear []nxstore.Holding
	for i := range 5 {
		tpl := attire.Standard(1, 1, 20, i)
		w := a.wearer()
		if w.CanEquip(tpl, 3+i) {
			t.Fatal("should need an investment")
		}
		gear = append(gear, nxstore.Holding{IID: int64(i + 1), Tpl: tpl, Slot: 3 + i, Qty: 1, Container: nxstore.BoxEquip, Grade: 1, MaxDur: 1000, Dur: 1000, Plain: true})
	}
	a.invested[0] = 10
	for _, test := range []struct{ low, want int }{{0, 5}, {8, 5}, {9, 15}, {14, 15}, {15, 20}} {
		for i := range gear {
			gear[i].Plus = 15
		}
		gear[2].Plus = test.low
		n.prepareEquipment(gear)
		if a.gearStats.suit.Bonus() != test.want || a.strikePower().critBonus != 100*test.want {
			t.Fatal(a.gearStats, test)
		}
	}
	gear[1].Dur = 0
	n.prepareEquipment(gear)
	if a.gearStats.suit.Bonus() != 0 {
		t.Fatal("broken")
	}
	gear[1].Dur = 1000
	gear[1].Tpl = attire.Standard(1, 1, 1, 1)
	n.prepareEquipment(gear)
	if a.gearStats.suit.Bonus() != 0 {
		t.Fatal("mixed")
	}
	for _, tpl := range []int{1001001, 1061120, 1101020, 1202068, 1090001} {
		var got uint32
		for i := int64(1); i < 3000; i++ {
			h := nxstore.Holding{IID: i, Tpl: tpl}
			v := traitsFor(h).packed()
			h.Plus, h.CID = 15, 800
			if v != traitsFor(h).packed() {
				t.Fatal("rerolled")
			}
			for j := range 7 {
				if (v>>(3*j))&7 > 5 {
					t.Fatal(v)
				}
			}
			got |= v
		}
		for j := range 7 {
			if (got>>(3*j))&7 == 0 {
				t.Fatal(tpl, j)
			}
		}
	}
}
func TestAttireMarket(t *testing.T) {
	for _, pair := range [][2]int{{1, 1}, {1, 2}, {2, 1}, {3, 2}, {4, 2}, {5, 1}} {
		for _, lv := range []int{1, 20, 40, 60, 80, 100, 120, 140, 160, 180, 200} {
			for slot := range 5 {
				tpl := attire.Standard(pair[0], pair[1], lv, slot)
				p, ok := attire.Get(tpl)
				w := nxstore.Wearer{Job: pair[0], Sex: pair[1], Level: lv, Stats: p.Need}
				if !ok || !w.CanEquip(tpl, slot+3) || w.CanEquip(tpl, slot+4) {
					t.Fatal(tpl, p, w)
				}
				w.Sex = 3 - w.Sex
				if w.CanEquip(tpl, slot+3) {
					t.Fatal("sex restriction", tpl)
				}
				if price, sold := nxstore.SmithPrice(tpl); sold != (lv <= 60) || sold && price <= 50+20*lv {
					t.Fatal(tpl, price)
				}
			}
		}
	}
}

func TestAttireOriginOdds(t *testing.T) {
	a := &actor{level: 200, job: 1, sex: 1, cid: 12, zoneKey: "wasteland.throne"}
	a.hunt.Beasts = 71
	var rare, other, equip int
	for i := range 20000 {
		for _, name := range []string{"禁军", "魔王"} {
			money, loot := (&fieldRoll{source: name}).rewards(a, 200, false, 4, i)
			if (money == 0) == (len(loot) == 0) {
				t.Fatal(money, loot)
			}
			for _, it := range loot {
				if name == "禁军" && it.Tpl < 2000000 {
					equip++
				}
				if it.Tpl == 1212200 {
					if name == "禁军" {
						rare++
					} else {
						other++
					}
				}
			}
		}
	}
	t.Logf("20000 kills per group, on-source %d, off-source %d, total gear %d", rare, other, equip)
	if rare < 20 || other >= rare || equip > 600 {
		t.Fatal(rare, other, equip)
	}
}

func TestLegendSharedDropAtMilestone(t *testing.T) {
	a := actor{legend: 39, job: 4, sex: 2, level: 10, cid: 17, zoneKey: "grassland.farm"}
	a.hunt.Beasts = 10
	for tick := range 100 {
		direct := fieldRoll{}
		// Marking a first hit and killing in a single hit both keep
		// personal milestone rewards singular and double other items.
		claim := &huntClaim{owner: a.cid, job: a.job, sex: a.sex, level: a.level, luck: fieldLuck(&a), legend: 39}
		live := fieldRoll{first: claim}
		b := a
		c := a
		gold, one := direct.rewards(&b, 10, false, 1, tick)
		money, two := live.rewards(&c, 10, false, 1, tick)
		if gold != money || len(one) != len(two) || len(direct.personal) == 0 {
			t.Fatal(tick, gold, money, one, two)
		}
		for i := range one {
			if one[i] != two[i] {
				t.Fatal(tick, one, two)
			}
		}
	}
}

func TestLegendMageProfile(t *testing.T) {
	a := actor{legend: 35, job: 2, sex: 2, level: 1}
	for slot := 3; slot <= 7; slot++ {
		tpl := attire.Standard(a.job, a.sex, 1, slot-3)
		if !a.wearer().CanEquip(tpl, slot) {
			t.Fatal("Stella failed to equip her own drop", tpl, a.wearer())
		}
	}
	if a.sex != 2 {
		t.Fatal("equipment profile changed appearance")
	}
}
