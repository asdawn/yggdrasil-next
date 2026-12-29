package nxstore

import (
	"errors"
	"testing"

	"reliquia/server/internal/dataspec"
)

func TestWhiteOffhandSalvageRules(t *testing.T) {
	for family := 1011; family <= 1015; family++ {
		for lv := 1; lv <= 200; lv++ {
			h := Holding{Tpl: family*1000 + lv, Grade: 1, Qty: 1}
			if SalvagePowder(h) != 1 || gemGearSlot(h.Tpl) != 0 || BindsOnEquip(h.Tpl, h.Grade) {
				t.Fatal("white", h)
			}
		}
	}
	for _, h := range []Holding{
		{Tpl: 1011000, Grade: 1, Qty: 1}, {Tpl: 1015201, Grade: 1, Qty: 1}, {Tpl: 1016001, Grade: 1, Qty: 1},
		{Tpl: 1011001, Bind: BindStarter, Qty: 1}, {Tpl: 1012001, Bind: BindStarter, Grade: 1, Qty: 1},
		{Tpl: 1013001, Grade: 1, Qty: 2}, {Tpl: 1014001, Grade: 1, Qty: 1, Plus: 1}, {Tpl: 1015001, Grade: 2, Qty: 1},
		{Tpl: 1011001, Grade: 1, Qty: 1, Rune1: 2000031}, {Tpl: 1011001, Grade: 1, Qty: 1, Rune2: 2000033},
	} {
		if SalvagePowder(h) != 0 {
			t.Fatal("not a white natural drop", h)
		}
	}
}

func TestWhiteOffhandRecycling(t *testing.T) {
	d, _, grid, legacy := mixedBagFixture(t, 1, 1001001)
	for _, cid := range []int64{grid, legacy} {
		shield := equipDrop(t, d, cid, 1011025, 2)
		for _, id := range []int{GemLife, 2000031} {
			if _, err := d.GiveDrop(cid, id, 0, 0, 0); err != nil {
				t.Fatal(err)
			}
		}
		gem, rune := guardItem(t, d, cid, GemLife, 0), guardItem(t, d, cid, 2000031, 0)
		unchanged := checkUnchanged(t, d, cid)
		if _, err := d.ApplyGem(cid, GemUpgrade{Source: gem.IID, SourceRev: gem.Rev, Slot: gem.Slot, Target: shield.IID, TargetRev: shield.Rev, Box: BoxEquip, TargetSlot: 2}); !errors.Is(err, ErrUnmet) {
			t.Fatal("gem", err)
		}
		if _, err := d.Engrave(cid, Etch{Source: rune.IID, SourceRev: rune.Rev, Slot: rune.Slot, Weapon: shield.IID, WeaponRev: shield.Rev}, dataspec.NextRuneRules{}); !errors.Is(err, ErrRevision) {
			t.Fatal("engraving", err)
		}
		unchanged()
		if _, err := d.MoveItem(cid, satchelMove(t, d, cid, shield, 3, BoxBag, 2)); err != nil {
			t.Fatal(err)
		}
		shield = guardItem(t, d, cid, shield.Tpl, 0)
		unchanged = checkUnchanged(t, d, cid)
		q := SalvageQuote{IID: shield.IID, Revision: shield.Rev, Slot: shield.Slot, Powder: 1}
		stop := errors.New("rollback")
		d.Hook = func() error { return stop }
		if _, err := d.Salvage(cid, q); !errors.Is(err, stop) {
			t.Fatal("rollback", err)
		}
		d.Hook = nil
		unchanged()
		if _, err := d.Salvage(cid, q); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Salvage(cid, q); !errors.Is(err, ErrMissing) {
			t.Fatal("duplicate", err)
		}
		dust := guardItem(t, d, cid, RunePowder, 0)
		if dust.Qty != 1 || dust.Slot != shield.Slot || dust.Container != BoxBag {
			t.Fatal("salvage", dust)
		}
	}
}
