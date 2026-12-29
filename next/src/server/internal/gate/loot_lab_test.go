package gate

import (
	"os"
	"testing"

	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
)

func TestAllGradeRolls(t *testing.T) {
	for _, elite := range []bool{false, true} {
		plus := [12]int{}
		for roll := 0; roll < night.B; roll++ {
			k := fieldEnhancement(200, elite, roll)
			if k < 0 || k > 11 || elite && k == 0 || fieldEnhancement(1, elite, roll) > 1 {
				t.Fatal("illegal enhancement", elite, k, roll)
			}
			plus[k]++
		}
		for i, n := range plus {
			if n == 0 && (i > 0 || !elite) {
				t.Fatal("missing step", i)
			}
		}
		for _, luck := range []int{0, 100, 1000} {
			counts := [7]int{}
			for i := 0; i < night.B; i++ {
				g, ok := night.RollGrade(0, i, elite, luck)
				if !ok || g < 1 || g > 7 {
					t.Fatal("grade", g, i)
				}
				counts[g-1]++
			}
			expected := night.FinalBP(night.QualityRowBP(elite), luck)
			for bucket, grade := range []int{7, 5, 6, 4, 3, 2, 1} {
				if counts[grade-1] != expected[bucket] {
					t.Fatal("grade split", elite, luck, grade, counts, expected)
				}
			}
		}
	}
	for g := 1; g <= 7; g++ {
		prev := -1
		for p := 0; p <= 15; p++ {
			bonus := gearBoost(nxstore.Holding{Tpl: 1001040, Grade: g, Plus: p})
			if bonus <= prev {
				t.Fatal("non-increasing enhancement", g, p)
			}
			prev = bonus
		}
		if prev != 66+2*(g-1) {
			t.Fatal("grade scale", g, prev)
		}
	}
}

func TestLootLab(t *testing.T) {
	out := os.Getenv("BALANCE_OUT")
	if out == "" {
		t.Skip("offline only")
	}
	if err := os.MkdirAll(out, 0755); err != nil {
		t.Fatal(err)
	}
	write := labCSV(t, "quality", "level", "elite", "airRune", "luck", "kills", "coins", "gear", "white", "green", "blue", "gold", "excellent", "set", "amber", "enhanced", "plus7", "plus11", "runes", "powder")
	const n = 100000
	for _, lv := range []int{20, 80, 140, 200} {
		for _, elite := range []bool{false, true} {
			type lootRow struct {
				coins, gear, enhanced, plus7, plus11, runes, powder int
				count                                               [8]int
			}
			var rows [2]lootRow
			for mode := range rows {
				a := actor{cid: 792301, job: 3, sex: 2, level: lv}
				a.hunt.Beasts = 100
				if mode == 1 {
					a.runes = inscription{second: 2000032, luck: 80, hit: 100}
				}
				luck, _ := progress.Luck(a.job, a.sex, lv)
				r := &rows[mode]
				for i := 1; i <= n; i++ {
					a.recordBeast()
					gold, items := fieldRewards(&a, lv, elite, uint32(lv), i)
					r.coins += gold
					for _, h := range items {
						switch {
						case h.Tpl < 2000000:
							if h.Grade < 1 || h.Grade > 7 || h.Plus > min(11, 1+lv/18) {
								t.Fatal(h)
							}
							r.count[h.Grade]++
							r.gear++
							if h.Plus > 0 {
								r.enhanced++
							}
							if h.Plus >= 7 {
								r.plus7++
							}
							if h.Plus == 11 {
								r.plus11++
							}
						case h.Tpl >= 2000031 && h.Tpl <= 2000036:
							r.runes++
						case h.Tpl == 2000008:
							r.powder++
						}
					}
				}
				write(lv, elite, mode, luck+a.runes.luck, n, r.coins, r.gear, r.count[1], r.count[2], r.count[3], r.count[4], r.count[5], r.count[6], r.count[7], r.enhanced, r.plus7, r.plus11, r.runes, r.powder)
			}
			a, b := rows[0], rows[1]
			if a.count[1] <= b.count[1] {
				t.Fatal("luck failed to improve the white share", lv, elite)
			}
			a.count, b.count = [8]int{}, [8]int{}
			if a != b {
				t.Fatal("luck changed a separate roll", a, b)
			}
		}
	}
}

func TestCoinTaper(t *testing.T) {
	last := 10000
	for gap := -199; gap < 200; gap++ {
		got := fieldCoin(10000, 1+max(gap, 0), 1+max(0, -gap))
		if got > last || got < 6500 || gap <= 15 && got != 10000 || gap >= 25 && got != 6500 {
			t.Fatal("taper", gap, got)
		}
		last = got
	}
	a := actor{cid: 42, job: 1, level: 120, sex: 1}
	for k := 1; k <= 100; k++ {
		a.recordBeast()
		gold, items := fieldRewards(&a, 80, false, 1, k)
		if gold != 715 {
			t.Fatal("base 1,100", gold)
		}
		for _, item := range items {
			if item.Tpl == 2000008 || (item.Tpl >= 2000031 && item.Tpl <= 2000036) {
				t.Fatal("trivial rune", item)
			}
		}
	}
}
