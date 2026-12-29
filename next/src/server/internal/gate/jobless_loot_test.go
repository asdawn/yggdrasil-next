package gate

import (
	"slices"
	"testing"
	"time"

	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
)

func TestJoblessDigReplacements(t *testing.T) {
	now := time.Date(2026, 12, 29, 5, 0, 0, 0, worldTime)
	chart := nxstore.Holding{IID: 127, Site: nxstore.DigSite{Map: "grassland", X: 24, Y: 31}}
	var gear, matched, total int
	for _, profile := range [][2]int{{1, 1}, {1, 2}, {2, 1}, {3, 2}, {4, 2}, {5, 1}} {
		for _, family := range []int{1, 2, 3, 4, 5, 21, 22, 23, 74} {
			a := actor{job: profile[0], sex: profile[1], level: 174, mainTemplate: night.Gear(family, 170)}
			a.training.Noa = progress.Jobless
			target := family
			if family == 74 {
				a.mainTemplate = nxstore.SpineBow
				target = 23
			}
			school, _, ok := weaponInfo(a.mainTemplate)
			if !ok {
				t.Fatal(a.mainTemplate)
			}
			base := a
			base.mainTemplate = 0
			for i := range night.B {
				total++
				ceiling := []int{12, 165, 200}[i%3]
				draw := func(x *actor) nxstore.DigReward {
					n := 0
					return x.rollDig(chart, ceiling, now, func(limit int) int {
						n++
						return (i + (n-1)*3517) % limit
					})
				}
				want, got := draw(&base), draw(&a)
				if i >= 2000 && i < 4000 {
					gear++
					if school != a.job {
						matched++
						want.Tpl = night.Gear(target, min(ceiling, a.level))
					}
					if got.Grade < 2 || got.Grade > 4 || !canEquip(got.Tpl, a.equipJob(got.Tpl), a.level, 1) {
						t.Fatalf("unusable treasure job=%d hand=%d reward=%+v", a.job, a.mainTemplate, got)
					}
				}
				if got != want {
					t.Fatalf("job=%d hand=%d roll=%d got=%+v want=%+v", a.job, a.mainTemplate, i, got, want)
				}
			}
		}
	}
	t.Logf("charts=%d weapons=%d cross-school=%d", total, gear, matched)
	if total != 540000 || gear != 108000 || matched != 86000 {
		t.Fatal(total, gear, matched)
	}
}

func TestDigHandEligibility(t *testing.T) {
	for _, tc := range []struct {
		job, hand int
		noa       byte
		want      int
	}{
		{1, 1003012, 0, 1001010},
		{1, 1003001, progress.NoaBlessed, 1001010},
		{1, 0, progress.Jobless, 1001010},
		{1, 1003012, progress.Jobless, 1001010},
		{1, 1003001, progress.Jobless, 1003010},
		{1, 1021001, progress.Jobless, 1001010},
		{1, 1012001, progress.Jobless, 1001010},
		{3, 1021001, progress.Jobless, 1021010},
		{90, 1090001, 0, 1031010},
	} {
		a := actor{job: tc.job, level: 10, mainTemplate: tc.hand}
		a.training.Noa = tc.noa
		values := []int{2000, 0, 2}
		got := a.rollDig(nxstore.Holding{}, 30, time.Time{}, func(limit int) int {
			v := values[0]
			values = values[1:]
			return v % limit
		})
		if got.Tpl != tc.want || got.Grade != 4 || len(values) != 0 {
			t.Fatal(tc, got)
		}
	}
}

// Six creation profiles, eight ordinary families and a named bow. Hold all
// loot inputs constant except for the jobless character's current main hand.
func TestJoblessFieldReplacements(t *testing.T) {
	var draws, personal, random, fit, accessories, regional, foreign int
	for _, profile := range [][2]int{{1, 1}, {1, 2}, {2, 1}, {3, 2}, {4, 2}, {5, 1}} {
		for _, family := range []int{1, 2, 3, 4, 5, 21, 22, 23, 74} {
			hand := night.Gear(family, 170)
			target := family
			if family == 74 {
				hand, target = nxstore.SpineBow, 23
			}
			school, _, ok := weaponInfo(hand)
			if !ok {
				t.Fatal("invalid main hand", hand)
			}
			a := actor{cid: int64(110*profile[0] + profile[1]), job: profile[0], sex: profile[1], level: 174, zoneKey: "wasteland.prison", mainTemplate: hand}
			a.training.Noa = progress.Jobless
			a.hunt.Beasts = 100
			for i := range 600 {
				a.recordBeast()
				base := a
				base.mainTemplate = 0
				// Ordinary gear requires Lv175, regional gear Lv174. This keeps
				// the production regional pool visible and separately comparable.
				roll := func(p *actor) (int, []night.Grant) {
					return fieldRewards(p, 180, i%3 == 0, uint32(family), i*41)
				}
				money, want := roll(&base)
				coin, got := roll(&a)
				draws++
				if coin != money || len(got) != len(want) {
					t.Fatal("extra reward", a.job, hand, i)
				}
				for index, it := range want {
					if it.Tpl/1000 == 1061 || it.Tpl/1000 == 1062 {
						accessories++
					}
					if i%3 == 0 && it.Tpl >= 1001001 && it.Tpl < 1020000 && it.Tpl%1000 == 174 {
						regional++
					}
					// Cross-school offhands are not wearable. On an ordinary
					// kill this row must stay a Lv175 replacement weapon.
					if i%3 != 0 && it.Tpl/1000 >= 1011 && it.Tpl/1000 <= 1015 && school != a.job {
						foreign++
						if it.Tpl%1000 != 174 || got[index] != (night.Grant{Tpl: night.Gear(target, 175), Grade: 1}) {
							t.Fatal("unusable foreign offhand", hand, got, want)
						}
						got[index].Tpl = it.Tpl
						continue
					}
					_, lv, weapon := weaponInfo(it.Tpl)
					if !weapon || lv != 175 || school == a.job {
						continue
					}
					if weaponMilestone(a.job, int(a.hunt.Beasts)) {
						personal++
					} else {
						random++
					}
					if got[index].Tpl == night.Gear(target, lv) {
						fit++
					}
					// Normalising the family must recover the exact original row.
					if _, l, weapon := weaponInfo(got[index].Tpl); !weapon || l != lv {
						t.Fatal("lost weapon", got, want)
					}
					got[index].Tpl = it.Tpl
				}
				if !slices.Equal(got, want) {
					t.Fatal("other grant changed", a.job, hand, i, want, got)
				}
			}
		}
	}
	t.Logf("draws=%d personal=%d random=%d matches=%d accessories=%d regional=%d foreign=%d", draws, personal, random, fit, accessories, regional, foreign)
	if personal == 0 || random == 0 || fit != personal+random || accessories == 0 || regional == 0 || foreign == 0 {
		t.Fatal("incomplete weapon fit")
	}
}

func TestJoblessFieldClaims(t *testing.T) {
	s, players, idx := throneFight(t)
	first, last := players[0].act, players[1].act
	m := &s.mobs[idx]
	first.training.Noa, last.training.Noa = progress.Jobless, progress.Jobless
	first.mainTemplate, last.mainTemplate = nxstore.SpineBow, 1003170
	if hit := s.resolveHit(first, m, idx, m.HP/2); hit.killed || hit.dmg == 0 {
		t.Fatal("opener")
	}
	first.mainTemplate = 1005170
	hit := s.resolveHit(last, m, idx, m.HP)
	if !hit.killed || hit.first == nil || hit.first.owner != first.cid {
		t.Fatal("lost claim")
	}
	for _, personal := range []bool{false, true} {
		last.hunt.Beasts = 14
		want := 23
		if personal {
			last.hunt.Beasts = 20
			want = 3
		}
		count := 0
		for tick := range 1000 {
			roll := fieldRoll{first: hit.first}
			_, grants := roll.rewards(last, m.Level, true, 7, tick)
			for i, g := range grants {
				if _, lv, ok := weaponInfo(g.Tpl); ok {
					if g.Tpl != night.Gear(want, lv) || slices.Contains(roll.personal, i) != personal {
						t.Fatal("claim changed", personal, g, roll.personal)
					}
					count++
				}
			}
		}
		if count == 0 || personal && count != 1000 {
			t.Fatal("missing main hand", personal, count)
		}
		t.Logf("personal=%t family=%d count=%d", personal, want, count)
	}
}

func TestJoblessReplacementBoundary(t *testing.T) {
	a := actor{job: 1, level: 170, mainTemplate: 1003160}
	if a.replacementFamily() != 0 {
		t.Fatal("ordinary character")
	}
	a.training.Noa = progress.NoaBlessed
	if a.replacementFamily() != 0 {
		t.Fatal("blessing alone")
	}
	a.training.Noa = progress.Jobless
	for _, tpl := range []int{0, 1001160, 1021160, 1003171, 1006160, 1061160, 1090001} {
		a.mainTemplate = tpl
		if a.replacementFamily() != 0 {
			t.Fatal("unexpected family", tpl)
		}
	}
	a.job, a.mainTemplate = 90, 1003160
	if a.replacementFamily() != 0 {
		t.Fatal("hero")
	}
}
