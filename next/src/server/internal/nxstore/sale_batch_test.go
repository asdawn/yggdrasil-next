package nxstore

import "testing"

func TestDirectSaleAtomic(t *testing.T) {
	db, _, cid, _ := mixedBagFixture(t, 1, 1001001)
	_, rev, err := db.GrantCoin(cid, 1000)
	if err != nil {
		t.Fatal(err)
	}
	for i, tpl := range []int{2000001, 2000008, 2000004} {
		guardStock(t, db, cid, tpl, i/2, 2)
		if _, err = db.sql.Exec("UPDATE holding SET container=3, slot=? WHERE cid=? AND tpl=?", i, cid, tpl); err != nil {
			t.Fatal(err)
		}
	}
	h, _, err := db.LockerItems(cid)
	if err != nil || len(h) != 3 {
		t.Fatal(err, len(h))
	}
	rows := []SaleLine{}
	for _, item := range h {
		rows = append(rows, SaleLine{item.IID, item.Rev, item.Qty})
	}
	unit := func(h Holding) int { return 10 }
	for _, bad := range [][]SaleLine{rows, {rows[0], rows[0]}, {rows[0], {rows[1].IID, rows[1].Rev + 1, 2}}} {
		if _, _, _, err = db.SellBatch(cid, rev, int64(len(bad)*20), bad, unit); err == nil {
			t.Fatal("invalid sale")
		}
	}
	if _, _, _, err = db.SellBatch(cid, rev, 41, rows[:2], unit); err == nil {
		t.Fatal("wrong price")
	}
	coins, next, _, err := db.SellBatch(cid, rev, 40, rows[:2], unit)
	if err != nil || next != rev+1 || coins < 1040 {
		t.Fatal(coins, next, err)
	}
	if _, _, _, err = db.SellBatch(cid, rev, 40, rows[:2], unit); err == nil {
		t.Fatal("replayed sale")
	}
	if h, _, err = db.LockerItems(cid); err != nil || len(h) != 1 || h[0].Bind == 0 {
		t.Fatal("locker", h, err)
	}
}

func TestExpandSatchelOnlyOnce(t *testing.T) {
	db, _, cid, legacy := mixedBagFixture(t, 1, 1001001)
	fillRings(t, db, cid, 40)
	fillRings(t, db, legacy, 40)
	if _, err := db.sql.Exec("UPDATE bag_geometry SET cols=8"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := upgradeBagGeometry(db.sql); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []int64{cid, legacy} {
		rows, err := db.Holdings(id)
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		for _, row := range rows {
			if row.Container != BoxBag {
				continue
			}
			target := count
			if id == cid {
				target = count/8*10 + count%8
			}
			if row.Slot != target {
				t.Fatal(id, row.Slot, target)
			}
			count++
		}
		if count != 40 {
			t.Fatal("count", count)
		}
	}
}
