package nxstore

import "testing"

func TestWearerInMoveTransaction(t *testing.T) {
	d, _, grid, legacy := mixedBagFixture(t, 1, 1001001)
	for _, cid := range []int64{legacy, grid} {
		issue := func(tpl int) Holding {
			t.Helper()
			if _, err := d.GiveDrop(cid, tpl, 0, 1, 0); err != nil {
				t.Fatal(tpl, err)
			}
			return guardItem(t, d, cid, tpl, 0)
		}
		bow, quiver := issue(SpineBow), issue(1012040)
		w := Wearer{Job: 1, Level: 40}
		equip := func(h Holding, slot int) ItemMove {
			m := satchelMove(t, d, cid, h, 2, BoxEquip, slot)
			m.Wearer = &w
			return m
		}
		reject := func(m ItemMove, want error) {
			t.Helper()
			unchanged := checkUnchanged(t, d, cid)
			if _, err := d.MoveItem(cid, m); err != want {
				t.Fatal(cid, m, err, want)
			}
			unchanged()
		}
		reject(equip(bow, 1), ErrUnmet)
		w.Jobless = true
		w.Level = 39
		reject(equip(bow, 1), ErrUnmet)
		w.Level = 40
		reject(equip(bow, 2), ErrUnmet)
		stale := equip(bow, 1)
		stale.Revision++
		reject(stale, ErrRevision)
		if _, err := d.MoveItem(cid, equip(bow, 1)); err != nil {
			t.Fatal(cid, err)
		}
		got, err := d.CarriedItem(cid, bow.IID)
		if err != nil || got.Bind != BindStarter || got.Rev != bow.Rev+1 || got.Container != BoxEquip || got.Slot != 1 {
			t.Fatal("first equip", got, err)
		}
		reject(equip(quiver, 2), ErrUnmet)
		w.Job, w.Jobless = 3, false
		if _, err := d.MoveItem(cid, equip(quiver, 2)); err != nil {
			t.Fatal("matching off-hand", cid, err)
		}
	}
}
