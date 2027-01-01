package gate

import (
	"testing"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/nxstore"
)

func TestGemRewardsAndEquipment(t *testing.T) {
	for _, job := range []int{1, 2, 3, 4, 5, 6, 90} {
		fresh := &actor{job: job, cid: int64(job), level: 1, sex: 1}
		fresh.recordBeast()
		_, items := fieldRewards(fresh, 1, false, 1, 1)
		count := 0
		for _, item := range items {
			if item.Tpl == nxstore.GemLife {
				count++
			}
		}
		if count != 1 {
			t.Fatal("first kill", job, items)
		}
	}
	for _, test := range []struct {
		level, k, roll int
		elite          bool
		want           int
	}{
		{1, 1, 9999, false, nxstore.GemLife},
		{8, 2, 199, false, nxstore.GemLife},
		{8, 2, 200, false, 0},
		{10, 2, 0, false, nxstore.GemSoul},
		{39, 2, 1999, true, nxstore.GemSoul},
		{40, 2, 0, true, nxstore.GemHarmony},
		{40, 2, 2000, true, 0},
	} {
		got := gemRewards(test.level, test.elite, test.k == 1, func(string) int { return test.roll })
		if test.want == 0 && len(got) != 0 || test.want != 0 && (len(got) != 1 || got[0].Tpl != test.want) {
			t.Fatal(test, got)
		}
	}
	for _, tpl := range []int{nxstore.GemLife, nxstore.GemSoul, nxstore.GemHarmony} {
		for slot := 1; slot <= 11; slot++ {
			if canEquip(tpl, 1, 100, slot) {
				t.Fatal("gem equipped directly as gear", tpl, slot)
			}
		}
	}
	a := &actor{job: 90, sex: 2, level: 1}
	gear := []nxstore.Holding{
		{Tpl: 1090001, Slot: 1, Grade: 5, Container: nxstore.BoxEquip, MaxDur: 1000, Dur: 1000, Plus: 1},
		{Tpl: 1090002, Slot: 4, Grade: 5, Container: nxstore.BoxEquip, MaxDur: 1000, Dur: 1000, Plus: 15},
	}
	a.loadEquipment(gear, dataspec.NextRuneRules{})
	if equippedBonus(a, gear) != 7 || a.gearArmour != 71 {
		t.Fatal("hero attack/armour", equippedBonus(a, gear), a.gearArmour)
	}
	gear[0].Dur, gear[1].Dur = 0, 0
	a.loadEquipment(gear, dataspec.NextRuneRules{})
	if equippedBonus(a, gear) != 0 || a.gearArmour != 0 {
		t.Fatal("broken gear still applies")
	}
}
