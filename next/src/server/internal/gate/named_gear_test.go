package gate

import (
	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/next/attire"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
	"testing"
)

func TestNamedKit(t *testing.T) {
	var grades [8]int
	stock := map[int]bool{}
	for epoch := range 3000 {
		o := cityStock("royalia", int64(epoch), 1)[0]
		if !attire.Named(o.Tpl) || o.Grade != 5 && o.Grade != 7 {
			t.Fatal(o)
		}
		stock[o.Tpl] = true
		grades[o.Grade]++
	}
	if len(stock) != 53 || grades[5] == 0 || grades[7] == 0 {
		t.Fatal(len(stock), grades)
	}
	for i := range 10 {
		var o outfitBonus
		for k := range 5 {
			tpl := attire.Legend(200, i*5+k)
			if !stock[tpl] {
				t.Fatal("missing black market item", tpl)
			}
			o.add(nxstore.Holding{Tpl: tpl, Grade: 5 + 2*(k%2), Plus: 9})
			if k < 4 && o.suit.Special() != (attire.Bonus{}) {
				t.Fatal("premature bonus", o)
			}
		}
		o.activate()
		if o.suit.Bonus() != 15 || o.traits == (traits{}) {
			t.Fatal("no bonus", o)
		}
	}
	t.Log("named pieces", len(stock), "excellent", grades[5], "legendary", grades[7])
}
func TestNamedSources(t *testing.T) {
	a := &actor{level: 200, job: 1, sex: 1, cid: 12, zoneKey: "wasteland.throne"}
	a.hunt.Beasts = 71
	found := map[int]bool{}
	grades := map[int]int{}
	for tick := range 300000 {
		_, loot := (&fieldRoll{source: "魔王"}).rewards(a, 200, false, 4, tick)
		for _, it := range loot {
			if !attire.Named(it.Tpl) {
				continue
			}
			if it.Bind != 0 || it.Grade != 5 && it.Grade != 7 {
				t.Fatal(it)
			}
			grades[it.Grade]++
			found[it.Tpl] = true
		}
	}
	if len(found) != 53 || grades[5] == 0 || grades[7] == 0 {
		t.Fatal(len(found), grades)
	}
	t.Log("field pieces", len(found), grades)
}
func TestNovenUnlock(t *testing.T) {
	a := actor{level: 1, job: 1, sex: 2, mainTemplate: 1090001}
	if _, code := a.fieldSpell(9007, false); code != 0 {
		t.Fatal(code)
	}
	var outfit []nxstore.Holding
	for i, slot := range []int{1, 4, 11} {
		outfit = append(outfit, nxstore.Holding{Tpl: 1090001 + i, Slot: slot, Container: nxstore.BoxEquip, Grade: 5 + 2*(i%2), Dur: 1000, MaxDur: 1000})
	}
	a.loadEquipment(outfit, dataspec.NextRuneRules{})
	if a.gearStats.reduce != 3 || equippedBonus(&a, outfit) == 0 {
		t.Fatal(a.gearStats)
	}
	outfit[1].Dur = 0
	a.loadEquipment(outfit, dataspec.NextRuneRules{})
	if a.gearStats.reduce != 0 {
		t.Fatal("broken piece still active")
	}
	a.sex = 1
	if _, code := a.fieldSpell(9007, false); code == 0 {
		t.Fatal("wrong wearer")
	}
	a.sex = 2
	a.mainTemplate = 1001001
	if _, code := a.fieldSpell(9007, false); code == 0 {
		t.Fatal("ordinary weapon")
	}
}

func TestNovenOrdinarySwordfighter(t *testing.T) {
	n, _ := heroFieldFixture(t)
	a := n.act
	a.legend, a.job, a.sex = 0, 1, 2
	n.s.mobs = []night.MobActor{leapMob(25, 32)}
	n.s.mobs[0].Level = 1
	n.s.mobs[0].Elite = false
	sendFieldAction(t, n, 1, 9007)
	leapFrame(t, n, wire.MsgCast)
	a.castE = 0
	n.step()
	if a.flashUntil != 60*contract.TickHz || n.s.mobs[0].HP != 0 {
		t.Fatal("ordinary swordfighter failed to land flash", a.flashUntil, n.s.mobs[0].HP)
	}
}
