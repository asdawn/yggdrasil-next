package nxstore

import "testing"

func TestAtlasAutomaticPacking(t *testing.T) {
	d, _, _, cid := mixedBagFixture(t, 1, 1001001)
	for i := 0; i < 12; i++ {
		if _, err := d.GiveDrop(cid, 1021001, 1, 0, 0); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := d.Holdings(cid)
	if err != nil {
		t.Fatal(err)
	}
	m := satchelMove(t, d, cid, Holding{Container: BoxBag}, 23, BoxBag, 0)
	if _, err := d.MoveItem(cid, m); err != nil {
		t.Fatal(err)
	}
	got, err := d.Holdings(cid)
	if err != nil {
		t.Fatal(err)
	}
	locker, total, err := d.LockerItems(cid)
	if err != nil || total != 2 || len(got)+total != len(rows) {
		t.Fatal(err, len(got), total, len(rows))
	}
	if _, err = d.MoveItem(cid, m); err != ErrRevision {
		t.Fatal("duplicate", err)
	}
	set := map[int64]bool{}
	for _, row := range append(got, locker...) {
		set[row.IID] = true
	}
	for _, row := range rows {
		if !set[row.IID] {
			t.Fatal(row.IID)
		}
	}
}
func TestVaultGridCapacity(t *testing.T) {
	table := satchelCatalog(t)
	var slots [VaultSlots]int
	for i := 0; i < 8; i++ {
		slots[i] = 1042001
	}
	if !vaultFits(&table, slots) {
		t.Fatal("eight 2x3 pieces fit")
	}
	slots[8] = 2100001
	if vaultFits(&table, slots) {
		t.Fatal("no square left")
	}
}
