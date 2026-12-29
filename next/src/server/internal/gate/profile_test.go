package gate

import "testing"

func TestFieldWeaponVariants(t *testing.T) {
	for _, v := range [][3]int{{1, 20, 1021004}, {3, 20, 1022004}, {3, 30, 1023004}} {
		a := actor{job: v[0], level: 4}
		if v[1] == 20 {
			a.hunt.Beasts = 20
		} else {
			a.hunt.Beasts = 30
		}
		drops := fieldGear(&a, 4, nil)
		if len(drops) != 1 || drops[0].Tpl != v[2] || !canEquip(v[2], a.job, 4, 1) || canEquip(v[2], a.job, 3, 1) || canEquip(v[2], 2, 4, 1) {
			t.Fatal(v, drops)
		}
	}
}
