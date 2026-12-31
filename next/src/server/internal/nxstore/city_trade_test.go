package nxstore

import "testing"

func TestCityJewelAndAddition(t *testing.T) {
	d, _, cid, _ := mixedBagFixture(t, 1, 1001001)
	apply := func(tpl int) error {
		_, err := d.GiveDrop(cid, tpl, 0, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		hs, _ := d.Holdings(cid)
		var h, x Holding
		for _, r := range hs {
			if r.Container == BoxEquip && r.Slot == 1 {
				h = r
			}
			if r.Tpl == tpl {
				x = r
			}
		}
		_, err = d.ApplyGem(cid, GemUpgrade{Source: x.IID, SourceRev: x.Rev, Slot: x.Slot, SourceQty: x.Qty, Target: h.IID, TargetRev: h.Rev, Box: BoxEquip, TargetSlot: 1})
		return err
	}
	for _, tpl := range []int{2010005, 2010044, LifeJewel, LifeJewel, LifeJewel, LifeJewel, GemLife} {
		if err := apply(tpl); err != nil {
			t.Fatal(tpl, err)
		}
	}
	for _, tpl := range []int{2010012, LifeJewel} {
		if err := apply(tpl); err != ErrUnmet {
			t.Fatal(err)
		}
	}
	hs, _ := d.Holdings(cid)
	for _, h := range hs {
		if h.Slot == 1 && h.Container == BoxEquip && (h.Jewel1 != 2010005 || h.Jewel2 != 2010044 || h.Addition != 16 || h.Plus != 1 || h.Rune1 != 0) {
			t.Fatal(h)
		}
	}
}
