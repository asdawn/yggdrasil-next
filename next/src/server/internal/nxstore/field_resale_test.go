package nxstore

import (
	"errors"
	"testing"
)

// A 2x3 cloak must free exactly its own footprint. A failed sale should
// never consume the piece, any adjacent stacks or a locker delivery.
func TestFieldResaleFullBags(t *testing.T) {
	db, _, grid, legacy := mixedBagFixture(t, 1, 1001001)
	for _, cid := range []int64{grid, legacy} {
		if _, err := db.GiveDrop(cid, 1064067, 0, 2, 0); err != nil {
			t.Fatal(err)
		}
		cloak := guardItem(t, db, cid, 1064067, 0)
		if cloak.Slot != 0 || cloak.Dur != 1000 {
			t.Fatal("cloak", cloak)
		}
		_, rev, err := db.GrantCoin(cid, 9900)
		if err != nil {
			t.Fatal(err)
		}
		_, rev, _, err = db.Buy(cid, rev, 9900, 2100001, 99)
		if err != nil {
			t.Fatal(err)
		}
		guardStock(t, db, cid, RunePowder, 0, 3)
		pots, powder := guardItem(t, db, cid, 2100001, 0), guardItem(t, db, cid, RunePowder, 0)
		slots := 45
		if cid == grid {
			slots = 72
		}
		fillRings(t, db, cid, slots)
		if _, stored, err := db.PickDrop(cid, FieldDrop{Tpl: 1064050, Grade: 2}); err != nil || !stored {
			t.Fatal("overflow", stored, err)
		}
		pending, total, err := db.LockerItems(cid)
		if err != nil || total != 1 || len(pending) != 1 {
			t.Fatal("locker", pending, total, err)
		}
		locked := pending[0]
		unchanged := checkUnchanged(t, db, cid)
		sell := func(version int64) (int64, int64, int64, error) {
			return db.Sell(cid, version, cloak.IID, cloak.Rev, 1, 700)
		}
		if _, _, _, err = sell(rev - 1); err != ErrRevision {
			t.Fatal("wallet", err)
		}
		interrupted := errors.New("sale interrupted")
		db.Hook = func() error { return interrupted }
		_, _, _, err = sell(rev)
		db.Hook = nil
		if err != interrupted {
			t.Fatal("rollback", err)
		}
		unchanged()
		bag, err := db.BagRev(cid)
		if err != nil {
			t.Fatal(err)
		}
		coin, wallet, next, err := sell(rev)
		if err != nil || coin != 700 || wallet != rev+1 || next != bag+1 {
			t.Fatal("sale", coin, wallet, next, err)
		}
		if _, _, _, err = sell(rev); err != ErrMissing {
			t.Fatal("duplicate", err)
		}
		if _, err = db.ClaimLocker(cid, locked.Slot, locked.IID, locked.Rev); err != nil {
			t.Fatal("claim", err)
		}
		h := guardItem(t, db, cid, 1064050, 0)
		if h.IID != locked.IID || h.Slot != cloak.Slot || h.Container != BoxBag {
			t.Fatal("reused space", h)
		}
		if _, err = db.GiveDrop(cid, 1061002, 0, 1, 0); err != ErrSpace {
			t.Fatal("extra space", err)
		}
		if guardItem(t, db, cid, 2100001, 0) != pots || guardItem(t, db, cid, RunePowder, 0) != powder {
			t.Fatal("changed adjacent stack")
		}
		t.Logf("grid=%t cloak slot %d reclaimed, %d red potions and %d powder unchanged", cid == grid, h.Slot, pots.Qty, powder.Qty)
	}
}
