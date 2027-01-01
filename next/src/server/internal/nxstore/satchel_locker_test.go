package nxstore

import (
	"errors"
	"testing"

	"reliquia/server/internal/next/satchel"
)

func checkBlockedClaim(t *testing.T, err error, height int, fitsSorted bool) {
	t.Helper()
	var full *LockerClaimError
	if !errors.Is(err, ErrSpace) || !errors.As(err, &full) || full.Size != (satchel.Size{W: 2, H: height}) || full.FitsSorted != fitsSorted {
		t.Fatal("wrong claim preview", err, full)
	}
}

func pendingSatchel(t *testing.T, d *DB, cid int64, drop FieldDrop) (Holding, ItemMove) {
	t.Helper()
	if _, stored, err := d.PickDrop(cid, drop); err != nil || !stored {
		t.Fatal("expected locker", drop, stored, err)
	}
	rows, count, err := d.LockerItems(cid)
	if err != nil || count != 1 || len(rows) != 1 {
		t.Fatal("locker", rows, count, err)
	}
	return rows[0], satchelMove(t, d, cid, rows[0], 19, BoxBag, 0)
}

// The first twenty kills on the archer route left three 2x3 pieces,
// gloves and six small stacks in the bag. A fourth 2x3 item needs to go
// ahead of the gloves. Tidying the bag alone cannot make that rectangle.
func TestSatchelTidyClaimKeepsIdentities(t *testing.T) {
	d, _, cid, _ := mixedBagFixture(t, 3, 1002001)
	for _, tpl := range []int{1002001, 1002001, 1022006, 1053001} {
		if _, err := d.GiveDrop(cid, tpl, 0, 1, 0); err != nil {
			t.Fatal(err)
		}
	}
	for _, tpl := range []int{2100011, 2000001, 2000008, 2000031, 2100001, 2000032} {
		guardStock(t, d, cid, tpl, BindStarter, 3)
	}
	fillRings(t, d, cid, 43)
	chest, move := pendingSatchel(t, d, cid, FieldDrop{Tpl: 1052006, Grade: 4, Plus: 2, Bind: BindStarter})
	unchanged := checkUnchanged(t, d, cid)
	if d.FitsAfterTidy(cid, satchel.Size{W: 2, H: 3}) {
		t.Fatal("ordinary tidy cannot fit this pickup without including it in the sort")
	}
	if rev, err := d.MoveItem(cid, ItemMove{Verb: 18, CharRev: move.CharRev, BagRev: move.BagRev, From: BoxBag, To: BoxBag}); err != nil || rev != move.BagRev {
		t.Fatal("already tidy", rev, err)
	}
	_, claimErr := d.ClaimLocker(cid, chest.Slot, chest.IID, chest.Rev)
	checkBlockedClaim(t, claimErr, 3, true)
	for _, mutate := range []func(*ItemMove){
		func(m *ItemMove) { m.IID = 0 }, func(m *ItemMove) { m.Revision = 0 },
		func(m *ItemMove) { m.IID++ }, func(m *ItemMove) { m.Revision++ },
		func(m *ItemMove) { m.CharRev++ }, func(m *ItemMove) { m.BagRev++ },
		func(m *ItemMove) { m.From = BoxBag }, func(m *ItemMove) { m.To = BoxEquip },
		func(m *ItemMove) { m.Slot++ }, func(m *ItemMove) { m.Target++ },
	} {
		bad := move
		mutate(&bad)
		if rev, err := d.MoveItem(cid, bad); err == nil || rev != 0 {
			t.Fatal("bad request", bad, rev, err)
		}
	}
	stop := errors.New("cancel before combined claim commits")
	d.Hook = func() error { return stop }
	if rev, err := d.MoveItem(cid, move); err != stop || rev != 0 {
		t.Fatal("rollback", rev, err)
	}
	d.Hook = nil
	unchanged()
	all, err := d.items("cid=?", cid)
	if err != nil {
		t.Fatal(err)
	}
	if rev, err := d.MoveItem(cid, move); err != nil || rev != move.BagRev+1 {
		t.Fatal("tidy claim", rev, err)
	}
	if _, err := d.MoveItem(cid, move); err != ErrRevision {
		t.Fatal("replay", err)
	}
	after, err := d.items("cid=?", cid)
	if err != nil || len(after) != len(all) {
		t.Fatal(len(after), len(all), err)
	}
	for i, h := range all {
		if h.Container == BoxBag || h.IID == chest.IID {
			if h.IID == chest.IID && after[i].Slot != 6 {
				t.Fatal("chest anchor", after[i])
			}
			if after[i].Slot != h.Slot || h.Container != BoxBag {
				h.Rev++
			}
			h.Slot, h.Container = after[i].Slot, BoxBag
		}
		if after[i] != h {
			t.Fatalf("iid %d got %+v want %+v", h.IID, after[i], h)
		}
	}
}

func TestSatchelTidyClaimImpossible(t *testing.T) {
	d, _, cid, _ := mixedBagFixture(t, 3, 1002001)
	// Two layers of five 2x3 items leave two rows with no third layer.
	for range 10 {
		if _, err := d.GiveDrop(cid, 1002001, 0, 1, 0); err != nil {
			t.Fatal(err)
		}
	}
	_, move := pendingSatchel(t, d, cid, FieldDrop{Tpl: 1052006, Grade: 1})
	defer checkUnchanged(t, d, cid)()
	_, err := d.ClaimLocker(cid, move.Slot, move.IID, move.Revision)
	checkBlockedClaim(t, err, 3, false)
	rev, err := d.MoveItem(cid, move)
	checkBlockedClaim(t, err, 3, false)
	if rev != 0 {
		t.Fatal("impossible claim", rev)
	}
}

func TestSatchelTidyClaimPreservesManualLayout(t *testing.T) {
	for _, merge := range []bool{false, true} {
		d, _, cid, _ := mixedBagFixture(t, 1, 1001001)
		guardStock(t, d, cid, 2100001, BindStarter, 99)
		stack := guardItem(t, d, cid, 2100001, BindStarter)
		fillRings(t, d, cid, 79)
		drop := FieldDrop{Tpl: 2100001, Bind: BindStarter}
		if !merge {
			drop.Tpl = 2100011
		}
		held, move := pendingSatchel(t, d, cid, drop)
		if _, err := d.Consume(cid, stack.IID, stack.Rev); err != nil {
			t.Fatal(err)
		}
		if !merge {
			// Make a deliberate gap. The claim should leave the later rings alone.
			rows, err := d.Holdings(cid)
			if err != nil {
				t.Fatal(err)
			}
			for _, h := range rows {
				if h.Container == BoxBag && h.Slot == 7 {
					if _, err := d.Consume(cid, h.IID, h.Rev); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
		move.BagRev, _ = d.BagRev(cid)
		before, err := d.Holdings(cid)
		if err != nil {
			t.Fatal(err)
		}
		if rev, err := d.MoveItem(cid, move); err != nil || rev != move.BagRev+1 {
			t.Fatal("direct claim", rev, err)
		}
		got := guardItem(t, d, cid, drop.Tpl, BindStarter)
		if merge {
			if got.IID != stack.IID || got.Qty != 99 || got.Slot != stack.Slot || got.Rev != stack.Rev+2 {
				t.Fatal("merge", got)
			}
		} else if got.IID != held.IID || got.Slot != 7 || got.Qty != 1 {
			t.Fatal("gap", got)
		}
		after, err := d.Holdings(cid)
		if err != nil {
			t.Fatal(err)
		}
		for i, h := range before {
			if h.Tpl == 1061001 && h != after[i] {
				t.Fatal("moved ring", h, after[i])
			}
		}
	}
}

// Gear alone takes 33 cells. The old two greedy passes both strand a
// glove. A manual claim cannot move the first six pieces to make room.
func TestSatchelTidyClaimGreatsword(t *testing.T) {
	d, _, cid, _ := mixedBagFixture(t, 1, 1001001)
	for _, tpl := range []int{1011108, 1001110, 1043101, 1043102, 1043103, 1043104} {
		if _, err := d.GiveDrop(cid, tpl, 0, 1, 0); err != nil {
			t.Fatal(err)
		}
	}
	fillRings(t, d, cid, 46)
	sword, move := pendingSatchel(t, d, cid, FieldDrop{Tpl: 1021110, Grade: 3, Plus: 5, Bind: BindStarter})
	unchanged := checkUnchanged(t, d, cid)
	_, claimErr := d.ClaimLocker(cid, sword.Slot, sword.IID, sword.Rev)
	checkBlockedClaim(t, claimErr, 4, true)
	unchanged()
	stop := errors.New("interrupt claim")
	d.Hook = func() error { return stop }
	if rev, err := d.MoveItem(cid, move); err != stop || rev != 0 {
		t.Fatal("missed valid arrangement", rev, err)
	}
	d.Hook = nil
	unchanged()
	before, err := d.items("cid=?", cid)
	if err != nil {
		t.Fatal(err)
	}
	if rev, err := d.MoveItem(cid, move); err != nil || rev != move.BagRev+1 {
		t.Fatal("combined claim", rev, err)
	}
	if _, err := d.MoveItem(cid, move); err != ErrRevision {
		t.Fatal("duplicate claim", err)
	}
	after, err := d.items("cid=?", cid)
	if err != nil || len(before) != len(after) {
		t.Fatal("lost item", err)
	}
	for i, old := range before {
		h := after[i]
		if old.Container != BoxEquip {
			if h.Slot != old.Slot || old.Container != BoxBag {
				old.Rev++
			}
			old.Slot, old.Container = h.Slot, BoxBag
		}
		if h != old {
			t.Fatal("metadata or revision", h, old)
		}
		t.Logf("gear=%d container=%d anchor=%d", h.Tpl, h.Container, h.Slot)
	}
	if rows, count, err := d.LockerItems(cid); err != nil || count != 0 || len(rows) != 0 {
		t.Fatal("stale entry", rows, count, err)
	}
	// Repeating the sort after a successful combined claim must be a no-op.
	unchanged = checkUnchanged(t, d, cid)
	tidy := tidyRequest(t, d, cid)
	if rev, err := d.MoveItem(cid, tidy); err != nil || rev != move.BagRev+1 {
		t.Fatal("tidy after claim", rev, err)
	}
	unchanged()

	// Move the last ring to the vacant bottom-right cell. Sorting must restore
	// the packed layout and increment only the moved item's revision.
	var ring Holding
	for _, h := range after {
		if h.Tpl == 1061001 && h.Slot == 78 {
			ring = h
		}
	}
	if _, err := d.MoveItem(cid, satchelMove(t, d, cid, ring, 1, BoxBag, 79)); err != nil {
		t.Fatal("slide", err)
	}
	tidy = tidyRequest(t, d, cid)
	if rev, err := d.MoveItem(cid, tidy); err != nil || rev != tidy.BagRev+1 {
		t.Fatal("restore", rev, err)
	}
	restored, err := d.items("cid=?", cid)
	if err != nil || len(restored) != len(after) {
		t.Fatal("restore count", err)
	}
	for i, h := range after {
		if h.IID == ring.IID {
			h.Rev += 2
		}
		if restored[i] != h {
			t.Fatal("restore layout", h, restored[i])
		}
	}
}
