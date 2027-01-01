package gate

import "testing"

func TestOrdinaryKillAlwaysGivesOneRewardKind(t *testing.T) {
	a := &actor{cid: 27, level: 30, job: 1, zoneKey: "cave.gallery"}
	a.hunt.Beasts = 101
	money := 0
	for i := 0; i < 10000; i++ {
		coins, items := fieldRewards(a, 30, false, 3, i)
		if (coins > 0) == (len(items) > 0) {
			t.Fatalf("tick %d: %d coins, %v", i, coins, items)
		}
		if coins > 0 {
			money++
		}
	}
	t.Logf("coins %d, items %d", money, 10000-money)
	if money < 7750 || money > 8250 {
		t.Fatal(money)
	}
	a.hunt.Beasts = 1
	if coins, items := fieldRewards(a, 30, false, 3, 1); coins != 0 || len(items) == 0 {
		t.Fatal("starter", coins, items)
	}
}
