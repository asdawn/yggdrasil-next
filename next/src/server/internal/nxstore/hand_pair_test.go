package nxstore

import (
	"errors"
	"testing"

	"reliquia/server/internal/next/satchel"
)

func equipDrop(t *testing.T, d *DB, cid int64, tpl, slot int) Holding {
	t.Helper()
	if _, err := d.GiveDrop(cid, tpl, 0, 1, 0); err != nil {
		t.Fatal(err)
	}
	h := guardItem(t, d, cid, tpl, 0)
	op := satchelMove(t, d, cid, h, 2, BoxEquip, slot)
	if rev, err := d.MoveItem(cid, op); err != nil || rev != op.BagRev+1 {
		t.Fatal("equip", tpl, err, rev)
	}
	bind := 0
	if BindsOnEquip(tpl, 1) {
		bind = BindStarter
	}
	return guardItem(t, d, cid, tpl, bind)
}

func TestHandPairGreatsword(t *testing.T) {
	d, _, grid, legacy := mixedBagFixture(t, 1, 1001001)
	for name, cid := range map[string]int64{"grid": grid, "legacy": legacy} {
		t.Run(name, func(t *testing.T) {
			sword := guardItem(t, d, cid, 1001001, BindStarter)
			shield := equipDrop(t, d, cid, 1011010, 2)
			if _, err := d.GiveDrop(cid, 1021010, 0, 1, 0); err != nil {
				t.Fatal(err)
			}
			heavy := guardItem(t, d, cid, 1021010, 0)
			op := satchelMove(t, d, cid, heavy, 2, BoxEquip, 1)
			unchanged := checkUnchanged(t, d, cid)
			stop := errors.New("interrupt replacement")
			d.Hook = func() error { return stop }
			if rev, err := d.MoveItem(cid, op); !errors.Is(err, stop) || rev != 0 {
				t.Fatal("rollback", rev, err)
			}
			d.Hook = nil
			unchanged()
			if rev, err := d.MoveItem(cid, op); err != nil || rev != op.BagRev+1 {
				t.Fatal(err, rev)
			}
			for _, h := range []Holding{sword, shield, heavy} {
				h.Rev++
				switch h.Tpl {
				case sword.Tpl:
					h.Container, h.Slot = BoxBag, heavy.Slot
				case shield.Tpl:
					h.Container, h.Slot = BoxBag, 1
				case heavy.Tpl:
					h.Container, h.Slot = BoxEquip, 1
				}
				if got := guardItem(t, d, cid, h.Tpl, h.Bind); got != h {
					t.Fatalf("got %+v, want %+v", got, h)
				}
			}
			carried := guardItem(t, d, cid, shield.Tpl, 0)
			if _, err := d.MoveItem(cid, satchelMove(t, d, cid, carried, 2, BoxEquip, 2)); !errors.Is(err, ErrUnmet) {
				t.Fatal("shield over greatsword", err)
			}
		})
	}
}

func TestHandPairQuiver(t *testing.T) {
	d, aid, grid, legacy := mixedBagFixture(t, 3, 1002001)
	for _, cid := range []int64{grid, legacy} {
		q := equipDrop(t, d, cid, 1012040, 2)
		for _, tpl := range []int{1022040, 1023040, SpineBow} {
			equipDrop(t, d, cid, tpl, 1)
			if cur := guardItem(t, d, cid, q.Tpl, q.Bind); cur != q {
				t.Fatal("quiver moved on bow change", cur)
			}
		}
		bow := guardItem(t, d, cid, SpineBow, BindStarter)
		auto := 0
		if cid == grid {
			auto = satchel.Auto
			// Limit this fixture to the first eight columns of four rows.
			for i := 0; i < 6; i++ {
				if _, err := d.GiveDrop(cid, 1021001, 0, 1, 0); err != nil {
					t.Fatal(err)
				}
			}
			unchanged := checkUnchanged(t, d, cid)
			if _, err := d.MoveItem(cid, satchelMove(t, d, cid, bow, 3, BoxBag, auto)); !errors.Is(err, ErrSpace) {
				t.Fatal("crowded bows", err)
			}
			unchanged()
			spare := guardItem(t, d, cid, 1022040, 0)
			if _, err := d.MoveVault(aid, cid, VaultMove{BoxBag, BoxPersonal, spare.Slot, spare.IID, spare.Rev}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := d.MoveItem(cid, satchelMove(t, d, cid, bow, 3, BoxBag, auto)); err != nil {
			t.Fatal(err)
		}
		cur := guardItem(t, d, cid, q.Tpl, q.Bind)
		if cur.Container != BoxBag || cur.IID != q.IID || cur.Rev != q.Rev+1 {
			t.Fatal("bow removal left quiver", cur)
		}
		if _, err := d.MoveItem(cid, satchelMove(t, d, cid, cur, 2, BoxEquip, 2)); !errors.Is(err, ErrUnmet) {
			t.Fatal("quiver without bow", err)
		}
	}
}

func TestHandPairRemoveOffOnly(t *testing.T) {
	d, _, grid, legacy := mixedBagFixture(t, 4, 1004001)
	for _, cid := range []int64{grid, legacy} {
		main := guardItem(t, d, cid, 1004001, BindStarter)
		book := equipDrop(t, d, cid, 1014010, 2)
		if _, err := d.MoveItem(cid, satchelMove(t, d, cid, book, 3, BoxBag, 0)); err != nil {
			t.Fatal(err)
		}
		if cur := guardItem(t, d, cid, main.Tpl, main.Bind); cur != main || main.Container != BoxEquip {
			t.Fatal("main changed", cur)
		}
		if cur := guardItem(t, d, cid, book.Tpl, book.Bind); cur.Container != BoxBag || cur.Rev != book.Rev+1 {
			t.Fatal("offhand not stowed", cur)
		}
	}
}

func TestHandPairFullLegacy(t *testing.T) {
	d, aid, _, cid := mixedBagFixture(t, 1, 1001001)
	shield := equipDrop(t, d, cid, 1011001, 2)
	for i := 0; i < 48; i++ {
		if _, err := d.GiveDrop(cid, 1021001+i, 0, 1, 0); err != nil {
			t.Fatal(err)
		}
	}
	heavy := guardItem(t, d, cid, 1021001, 0)
	unchanged := checkUnchanged(t, d, cid)
	if _, err := d.MoveItem(cid, satchelMove(t, d, cid, heavy, 2, BoxEquip, 1)); !errors.Is(err, ErrSpace) {
		t.Fatal("full bag", err)
	}
	unchanged()
	spare := guardItem(t, d, cid, 1021033, 0)
	if _, err := d.MoveVault(aid, cid, VaultMove{BoxBag, BoxPersonal, spare.Slot, spare.IID, spare.Rev}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.MoveItem(cid, satchelMove(t, d, cid, heavy, 2, BoxEquip, 1)); err != nil {
		t.Fatal(err)
	}
	shield.Slot, shield.Container, shield.Rev = spare.Slot, BoxBag, shield.Rev+1
	if got := guardItem(t, d, cid, shield.Tpl, 0); got != shield {
		t.Fatal("wrong space for shield", got)
	}
}

func TestHandPairFragmentedGrid(t *testing.T) {
	d, _, cid, _ := mixedBagFixture(t, 1, 1001001)
	shield := equipDrop(t, d, cid, 1011001, 2)
	sword := guardItem(t, d, cid, 1001001, BindStarter)
	// Free columns 0, 1, 7. A sword in 0 blocks the only shield anchor.
	for i, tpl := range []int{1021002, 1021003, 1001010} {
		if _, err := d.GiveDrop(cid, tpl, 0, 1, 0); err != nil {
			t.Fatal(err)
		}
		h := guardItem(t, d, cid, tpl, 0)
		if _, err := d.MoveItem(cid, satchelMove(t, d, cid, h, 1, BoxBag, 2+i*2)); err != nil {
			t.Fatal(err)
		}
	}
	for i, at := range []int{8, 40, 42, 44, 46, 48} {
		tpl := 1021011 + i
		if _, err := d.GiveDrop(cid, tpl, 0, 1, 0); err != nil {
			t.Fatal(err)
		}
		h := guardItem(t, d, cid, tpl, 0)
		if h.Slot != at {
			if _, err := d.MoveItem(cid, satchelMove(t, d, cid, h, 1, BoxBag, at)); err != nil {
				t.Fatal(err)
			}
		}
	}
	unchanged := checkUnchanged(t, d, cid)
	op := satchelMove(t, d, cid, sword, 3, BoxBag, 0)
	if _, err := d.MoveItem(cid, op); !errors.Is(err, ErrSpace) {
		t.Fatal("forced anchor", err)
	}
	unchanged()
	op.Target = satchel.Auto
	if rev, err := d.MoveItem(cid, op); err != nil || rev != op.BagRev+1 {
		t.Fatal("missed valid pair", err, rev)
	}
	for _, h := range []Holding{sword, shield} {
		h.Container = BoxBag
		h.Rev++
		h.Slot = 0
		if h.IID == sword.IID {
			h.Slot = 7
		}
		if got := guardItem(t, d, cid, h.Tpl, h.Bind); got != h {
			t.Fatal("unexpected change", got, h)
		}
	}
	if _, err := d.MoveItem(cid, op); !errors.Is(err, ErrRevision) {
		t.Fatal("stale removal", err)
	}
}

func TestHandPairFamilies(t *testing.T) {
	if !MatchingHands(1090001, 1011001) || MatchingHands(1090001, 1012001) {
		t.Fatal("hero sword/shield")
	}

	for j := 1; j <= 6; j++ {
		for k := 1; k <= 6; k++ {
			if MatchingHands(1000001+j*1000, 1010200+k*1000) != (j == k) {
				t.Fatal("school", j, k)
			}
		}
	}
	for _, tpl := range []int{1002001, 1022001, 1023200, SpineBow} {
		if !MatchingHands(tpl, 1012001) || MatchingHands(tpl, 1011001) {
			t.Fatal("bow", tpl)
		}
	}
	for _, tpl := range []int{0, 1001000, 1001201, 1021001, 1074039, 1090002} {
		for k := 1; k <= 6; k++ {
			if MatchingHands(tpl, 1010001+k*1000) {
				t.Fatal("invalid pair", tpl, k)
			}
		}
	}
}
