package gate

import "testing"

func TestArmourDrops(t *testing.T) {
	for _, job := range []int{1, 2, 3, 90} {
		a := &actor{job: job, level: 8}
		for kill := 1; kill <= 30; kill++ {
			a.recordBeast()
			slot := map[int]int{1: 4, 4: 5, 7: 6, 10: 7, 13: 3, 20: 4, 30: 5}[kill]
			grant, ok := armourDrop(a, 13)
			if ok != (slot != 0 && job != 90) || ok && !canEquip(grant.Tpl, job, a.level, slot) {
				t.Fatalf("job %d kill %d unexpected drop %+v", job, kill, grant)
			}
		}
	}
}

func TestArmourSlots(t *testing.T) {
	for slot := 3; slot <= 7; slot++ {
		for _, base := range []int{1030000, 1040000, 1050000} {
			tpl := base + (slot-2)*1000 + 9
			if !canEquip(tpl, 1, 9, slot) || canEquip(tpl, 1, 8, slot) ||
				canEquip(tpl, 1, 9, slot-1) || canEquip(tpl, 2, 9, slot) != (base != 1040000) {
				t.Errorf("incorrect armour requirements for %d", tpl)
			}
		}
	}
	if !canEquip(1077001, 3, 1, 4) || !canEquip(1078001, 2, 1, 5) ||
		!canEquip(1071001, 1, 1, 7) || !canEquip(1002001, 3, 1, 1) ||
		canEquip(1073022, 3, 21, 7) || !canEquip(1073022, 3, 22, 7) ||
		canEquip(2000001, 3, 22, 5) || !canEquip(1090002, 90, 1, 4) ||
		canEquip(1002001, 2, 1, 1) || canEquip(1002001, 3, 1, 4) {
		t.Fatal("special armour, proof or main hand")
	}
}
