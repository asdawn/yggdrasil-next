package gate

import (
	"testing"

	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
)

func TestStarterEquipmentAndHunt(t *testing.T) {
	for job, k := range map[int]int{1: 1, 2: 3, 3: 2} {
		a := &actor{job: job, level: 1}
		a.recordBeast()
		got := fieldGear(a, 1, []night.Grant{{Tpl: 2100001, Bind: 1}})
		if len(got) != 2 || got[1].Tpl != night.Gear(k, 1) || got[1].Bind != 0 {
			t.Fatal(job, got)
		}
		h := nxstore.Holding{Container: nxstore.BoxEquip, Slot: 1, Tpl: got[1].Tpl}
		if equippedBonus(a, []nxstore.Holding{h}) != 3 {
			t.Fatal("weapon")
		}
		h.Tpl++
		if equippedBonus(a, []nxstore.Holding{h}) != 0 {
			t.Fatal("above character level")
		}
		for i := 1; i < 10; i++ {
			a.recordBeast()
		}
		got = fieldGear(a, 30, []night.Grant{{Tpl: night.Gear(job, 1)}})
		if len(got) != 1 || got[0].Tpl != night.Gear(k, 2) || !a.hunt.Ready() {
			t.Fatal(got, a.hunt)
		}
		if learnedMask(a) != 1 {
			t.Fatal("early unlock")
		}
		a.level = 20
		a.hunt.Book2, a.hunt.Book3 = true, true
		if learnedMask(a) != 7 || bookMask(a) != 7 {
			t.Fatal("missing learned skills")
		}
	}
}

func TestRestoringKnight(t *testing.T) {
	a := &actor{job: 90, level: 9}
	a.recordBeast()
	if len(fieldGear(a, 9, nil)) != 1 || fieldGear(a, 9, nil)[0].Tpl != 1001009 || learnedMask(a) != 1 {
		t.Fatal("early hero gear or skill")
	}
	a.level = 10
	if learnedMask(a) != 9 {
		t.Fatal("moon arc missing")
	}
	arc, _ := night.SkillOf(9004)
	hits := arc.Shape().Pick(0, 0, 2, []night.Cand{{Eid: 1, X: -10}, {Eid: 2, X: 1000}, {Eid: 3, X: 2501}})
	if len(hits) != 1 || hits[0].Eid != 2 {
		t.Fatal("arc must face east", hits)
	}
	if xp := progress.FieldXP(10, 10, false); xp != 250 {
		t.Fatal(xp)
	}
	if xp := progress.FieldXP(35, 35, false); xp != 450 {
		t.Fatal(xp)
	}
}
