package nxstore

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestGuardSalvagePowder(t *testing.T) {
	for tpl, base := range map[int]int{1076110: 7, 1077110: 7, 1078110: 7, 1077155: 6, 1078195: 7} {
		for p := 0; p <= 15; p++ {
			for _, b := range []int{0, BindStarter} {
				h := Holding{Tpl: tpl, Qty: 1, Grade: GuardGrade, Plus: p, Bind: b, Dur: 0, MaxDur: 1000}
				if got := SalvagePowder(h); got != base+p/3 {
					t.Fatal("guard yield", h, got)
				}
			}
		}
	}
	h := Holding{Tpl: 1078195, Grade: GuardGrade, Qty: 1, Dur: 1000, MaxDur: 1000}
	for _, bad := range []func(*Holding){
		func(h *Holding) { h.Tpl = 1076050 },
		func(h *Holding) { h.Tpl = 1078111 },
		func(h *Holding) { h.Tpl = 1077140 },
		func(h *Holding) { h.Tpl = 1077155; h.Grade = 2 },
		func(h *Holding) { h.Grade = 3 },
		func(h *Holding) { h.Rune1 = 2000031 },
		func(h *Holding) { h.Rune2 = 2000035 },
		func(h *Holding) { h.Plus = -1 },
		func(h *Holding) { h.Plus = 16 },
		func(h *Holding) { h.Bind = 2 },
		func(h *Holding) { h.Bind = 3 },
		func(h *Holding) { h.Qty = 2 },
		func(h *Holding) { h.MaxDur = 0 },
		func(h *Holding) { h.Dur = 1001 },
		func(h *Holding) { h.Dur = -1 },
	} {
		x := h
		bad(&x)
		if got := SalvagePowder(x); got != 0 {
			t.Fatal("unsafe guard salvage", x, got)
		}
	}
}

func TestGuardForgeAndSalvage(t *testing.T) {
	for recipe := int64(532); recipe <= 534; recipe++ {
		d, _, grid, legacy := mixedBagFixture(t, 1, 1001001)
		for name, cid := range map[string]int64{"grid": grid, "legacy": legacy} {
			t.Run(fmt.Sprintf("%s-%d", name, recipe), func(t *testing.T) {
				bind := int(recipe % 2)
				guardStock(t, d, cid, 2000011, bind, 2)
				guardStock(t, d, cid, RunePowder, 0, 8)
				if _, _, err := d.GrantCoin(cid, GuardFee); err != nil {
					t.Fatal(err)
				}
				quote, err := d.QuoteGuard(cid, recipe)
				if err != nil {
					t.Fatal(err)
				}
				coin, _, bag, err := d.ForgeGuard(cid, quote, time.Now().Add(time.Minute).UnixMilli())
				if err != nil || coin != 0 {
					t.Fatal(recipe, coin, err)
				}
				h := guardItem(t, d, cid, GuardTpl(recipe), bind)
				q := SalvageQuote{IID: h.IID, Revision: h.Rev, Slot: h.Slot, Bind: bind, Powder: 7, AllowGuard: true}
				next, err := d.Salvage(cid, q)
				if err != nil || next != bag+1 {
					t.Fatal("salvage", recipe, next, err)
				}
				if _, err = d.Salvage(cid, q); !errors.Is(err, ErrMissing) {
					t.Fatal("retry", err)
				}
				if guardItem(t, d, cid, 2000011, bind).Qty != 0 || guardItem(t, d, cid, RunePowder, bind).Qty != 7 || guardItem(t, d, cid, GuardTpl(recipe), bind).Qty != 0 {
					t.Fatal("recipe or origin", recipe)
				}
				if guardItem(t, d, cid, RunePowder, 1-bind).Qty != 0 {
					t.Fatal("wrong bind")
				}
			})
		}
	}
}

func TestGuardSalvageOverflow(t *testing.T) {
	d, _, grid, legacy := mixedBagFixture(t, 1, 1001001)
	for name, cid := range map[string]int64{"grid": grid, "legacy": legacy} {
		t.Run(name, func(t *testing.T) {
			guardStock(t, d, cid, RunePowder, 1, 998)
			guardStock(t, d, cid, RunePowder, 0, 2)
			unbound := guardItem(t, d, cid, RunePowder, 0)
			if _, err := d.GiveDrop(cid, 1078195, 1, GuardGrade, 15); err != nil {
				t.Fatal(err)
			}
			h := guardItem(t, d, cid, 1078195, 1)
			for i := 0; i <= 48; i++ {
				_, err := d.GiveDrop(cid, 1061001, 0, 1, 0)
				if errors.Is(err, ErrSpace) {
					break
				}
				if err != nil || i == 48 {
					t.Fatal("fill", err)
				}
			}
			q := SalvageQuote{IID: h.IID, Revision: h.Rev, Slot: h.Slot, Bind: h.Bind, Powder: 12, AllowGuard: true}
			stop := errors.New("commit failed")
			d.Hook = func() error { return stop }
			if _, err := d.Salvage(cid, q); !errors.Is(err, stop) {
				t.Fatal(err)
			}
			d.Hook = nil
			if guardItem(t, d, cid, 1078195, 1) != h || guardItem(t, d, cid, RunePowder, 1).Qty != 998 {
				t.Fatal("rollback")
			}
			if _, err := d.Salvage(cid, q); err != nil {
				t.Fatal(err)
			}
			if guardItem(t, d, cid, RunePowder, 0) != unbound {
				t.Fatal("changed unbound stack")
			}
			got, err := d.Holdings(cid)
			if err != nil {
				t.Fatal(err)
			}
			var full, partial int
			for _, v := range got {
				if v.IID == h.IID {
					t.Fatal("consumed twice", v)
				}
				if v.Tpl == RunePowder && v.Bind == 1 {
					switch {
					case v.Qty == 999:
						full++
					case v.Slot == h.Slot && v.Qty == 11:
						partial++
					default:
						t.Fatal("unexpected stack", v)
					}
				}
			}
			if full != 1 || partial != 1 {
				t.Fatal("lost powder", full, partial)
			}
		})
	}
}
