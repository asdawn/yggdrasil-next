package nxstore

import (
	"errors"
	"testing"
)

func TestFieldAccessoryRange(t *testing.T) {
	for family := 1061; family <= 1062; family++ {
		for lv := 1; lv <= 200; lv++ {
			for grade := 1; grade <= 2; grade++ {
				h := Holding{Tpl: family*1000 + lv, Grade: grade, Qty: 1}
				if SalvagePowder(h) != grade || gemGearSlot(h.Tpl) != 0 || BindsOnEquip(h.Tpl, grade) || gearDurability(h.Tpl) != 1000 {
					t.Fatal("ordinary accessory", h)
				}
			}
		}
	}
	for _, h := range []Holding{
		{Tpl: 1061000, Grade: 1, Qty: 1}, {Tpl: 1062201, Grade: 1, Qty: 1}, {Tpl: 1075135, Grade: 1, Qty: 1},
		{Tpl: 1061001, Grade: 0, Qty: 1}, {Tpl: 1061001, Grade: 3, Qty: 1}, {Tpl: 1062001, Grade: 6, Qty: 1},
		{Tpl: 1061001, Grade: 1, Qty: 2}, {Tpl: 1061001, Grade: 2, Qty: 1, Plus: 1}, {Tpl: 1062001, Grade: 1, Qty: 1, Bind: BindStarter},
		{Tpl: 1061001, Grade: 1, Qty: 1, Rune1: 2000031}, {Tpl: 1062001, Grade: 2, Qty: 1, Rune2: 2000034},
	} {
		if FieldAccessory(h) || SalvagePowder(h) != 0 {
			t.Fatal("unreleased accessory", h)
		}
	}
}

func TestFieldAccessoryTransferAndSalvage(t *testing.T) {
	d, aid, grid, legacy := mixedBagFixture(t, 1, 1001001)
	for _, cid := range []int64{grid, legacy} {
		for _, piece := range []struct{ tpl, grade, slot int }{{1061088, 2, 8}, {1061089, 1, 9}, {1062090, 2, 10}} {
			if _, err := d.GiveDrop(cid, piece.tpl, 0, piece.grade, 0); err != nil {
				t.Fatal(err)
			}
			h := guardItem(t, d, cid, piece.tpl, 0)
			if _, err := d.MoveItem(cid, satchelMove(t, d, cid, h, 2, BoxEquip, piece.slot)); err != nil {
				t.Fatal("wear", err)
			}
			h = guardItem(t, d, cid, piece.tpl, 0)
			if h.Container != BoxEquip || h.Slot != piece.slot || h.Bind != 0 || h.Dur != 1000 {
				t.Fatal("invalid worn item", h)
			}
		}
		// Both rings remain independently identified even in a multi-cell bag.
		target := 0
		if cid == grid {
			target = -1 // automatic placement, zero can already hold powder
		}
		for _, tpl := range []int{1061088, 1061089, 1062090} {
			worn := guardItem(t, d, cid, tpl, 0)
			if _, err := d.MoveItem(cid, satchelMove(t, d, cid, worn, 3, BoxBag, target)); err != nil {
				t.Fatal("remove", err)
			}
			h := guardItem(t, d, cid, tpl, 0)
			for _, box := range []int64{BoxShared, BoxPersonal} {
				if _, err := d.MoveVault(aid, cid, VaultMove{From: BoxBag, To: box, Slot: h.Slot, IID: h.IID, Revision: h.Rev}); err != nil {
					t.Fatal("store", err)
				}
				v, err := d.VaultItems(cid)
				if err != nil || len(v) != 1 || v[0].IID != h.IID || v[0].Grade != h.Grade || v[0].Dur != h.Dur {
					t.Fatal("vault", v, err)
				}
				if _, err := d.MoveVault(aid, cid, VaultMove{From: box, To: BoxBag, Slot: v[0].Slot, IID: h.IID, Revision: v[0].Rev}); err != nil {
					t.Fatal("retrieve", err)
				}
				h = guardItem(t, d, cid, tpl, 0)
			}
			if worn.IID != h.IID || worn.Rev+5 != h.Rev || h.Bind != 0 || h.Container != BoxBag {
				t.Fatal(worn, h)
			}
			q := SalvageQuote{IID: h.IID, Revision: h.Rev, Slot: h.Slot, Powder: h.Grade + 1}
			unchanged := checkUnchanged(t, d, cid)
			if _, err := d.Salvage(cid, q); err != ErrUnmet {
				t.Fatal("wrong yield", err)
			}
			q.Powder = h.Grade
			interrupted := errors.New("could not commit")
			d.Hook = func() error { return interrupted }
			if _, err := d.Salvage(cid, q); err != interrupted {
				t.Fatal("interruption", err)
			}
			d.Hook = nil
			unchanged()
			if _, err := d.Salvage(cid, q); err != nil {
				t.Fatal("salvage", err)
			}
			if _, err := d.Salvage(cid, q); err != ErrMissing {
				t.Fatal("repeat", err)
			}
		}
		if dust := guardItem(t, d, cid, RunePowder, 0); dust.Qty != 5 {
			t.Fatal("expected five unbound powders", dust)
		}
	}
}
