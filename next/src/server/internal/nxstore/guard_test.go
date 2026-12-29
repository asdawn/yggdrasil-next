package nxstore

import (
	"errors"
	"testing"
	"time"
)

func guardStock(t *testing.T, d *DB, cid int64, tpl, bind, qty int) {
	t.Helper()
	if _, err := d.GiveBound(cid, tpl, bind); err != nil {
		t.Fatal(err)
	}
	if _, err := d.sql.Exec("UPDATE holding SET qty=? WHERE cid=? AND tpl=? AND bind=?", qty, cid, tpl, bind); err != nil {
		t.Fatal(err)
	}
}

func guardItem(t *testing.T, d *DB, cid int64, tpl, bind int) Holding {
	t.Helper()
	rows, err := d.Holdings(cid)
	if err != nil {
		t.Fatal(err)
	}
	var got Holding
	for _, h := range rows {
		if h.Tpl == tpl && h.Bind == bind {
			if got.IID != 0 {
				t.Fatal("duplicate item", tpl, bind)
			}
			got = h
		}
	}
	return got
}

func TestGuardMaterialsAndStorage(t *testing.T) {
	d, aid, _, cid, other, _ := vaultFixture(t, t.TempDir())
	guardStock(t, d, cid, 2000011, 0, 3)
	guardStock(t, d, cid, 2000011, 1, 1)
	guardStock(t, d, cid, 2000008, 0, 10)
	guardStock(t, d, cid, 2000008, 1, 2)
	if _, err := d.QuoteGuard(cid, 532); !errors.Is(err, ErrBalance) {
		t.Fatal(err)
	}
	if _, _, err := d.GrantCoin(cid, GuardFee); err != nil {
		t.Fatal(err)
	}
	q, err := d.QuoteGuard(cid, 532)
	if err != nil || q.Bind != 1 || q.Tpl != 1076110 || q.Costs != ([2]GuardCost{{2000011, 2, 4, 1}, {2000008, 8, 12, 1}}) {
		t.Fatal("wrong plan", q, err)
	}
	until := time.Now().Add(time.Minute).UnixMilli()
	if _, _, _, err = d.ForgeGuard(other, q, until); !errors.Is(err, ErrOwner) {
		t.Fatal(err)
	}
	coin, rev, bag, err := d.ForgeGuard(cid, q, until)
	if err != nil || coin != 0 || rev != q.WalletRev+1 || bag != q.bagRev+1 {
		t.Fatal("wrong debit", coin, rev, bag, err)
	}
	for _, in := range []struct{ tpl, qty int }{{2000011, 2}, {2000008, 4}} {
		if guardItem(t, d, cid, in.tpl, 0).Qty != in.qty || guardItem(t, d, cid, in.tpl, 1).Qty != 0 {
			t.Fatal("wrong consumption", in)
		}
	}
	h := guardItem(t, d, cid, 1076110, 1)
	if h.Grade != GuardGrade || h.Plus != 0 || h.Qty != 1 || h.Dur != 1000 || h.MaxDur != 1000 || h.Container != BoxBag {
		t.Fatal(h)
	}
	move := VaultMove{From: BoxBag, To: BoxShared, Slot: h.Slot, IID: h.IID, Revision: h.Rev}
	if _, err = d.MoveVault(aid, cid, move); !errors.Is(err, ErrBound) {
		t.Fatal("shared", err)
	}
	move.To = BoxPersonal
	if _, err = d.MoveVault(aid, cid, move); err != nil {
		t.Fatal("personal", err)
	}
}

func TestGuardFullBagAndRollback(t *testing.T) {
	d, _, _, cid, _, _ := vaultFixture(t, t.TempDir())
	guardStock(t, d, cid, 2000011, 0, 3)
	guardStock(t, d, cid, 2000008, 0, 9)
	if _, _, err := d.GrantCoin(cid, GuardFee); err != nil {
		t.Fatal(err)
	}
	for i := 2; i < 48; i++ {
		if _, err := d.GiveDrop(cid, 1001002, 0, 1, 0); err != nil {
			t.Fatal(i, err)
		}
	}
	if _, err := d.QuoteGuard(cid, 533); !errors.Is(err, ErrSpace) {
		t.Fatal("missing output slot", err)
	}
	if _, err := d.sql.Exec("UPDATE holding SET qty=2 WHERE cid=? AND tpl=2000011", cid); err != nil {
		t.Fatal(err)
	}
	q, err := d.QuoteGuard(cid, 533)
	if err != nil || q.Bind != 0 {
		t.Fatal("consuming last stack should free space", q, err)
	}
	until := time.Now().Add(time.Minute).UnixMilli()
	stop := errors.New("interrupt before commit")
	d.Hook = func() error { return stop }
	_, _, _, err = d.ForgeGuard(cid, q, until)
	d.Hook = nil
	if !errors.Is(err, stop) {
		t.Fatal(err)
	}
	same, err := d.QuoteGuard(cid, 533)
	if err != nil || same != q || guardItem(t, d, cid, q.Tpl, 0).IID != 0 {
		t.Fatal("partial commit", err)
	}
	if _, _, _, err = d.ForgeGuard(cid, q, until); err != nil {
		t.Fatal(err)
	}
	item := guardItem(t, d, cid, 1077110, 0)
	if item.IID == 0 || item.Slot != 0 || guardItem(t, d, cid, 2000008, 0).Qty != 1 {
		t.Fatal(item)
	}
	if _, err = d.MoveItem(cid, ItemMove{Verb: 2, From: BoxBag, Slot: item.Slot, IID: item.IID, Revision: item.Rev, To: BoxEquip, Target: 4}); err != nil {
		t.Fatal(err)
	}
	if got := guardItem(t, d, cid, 1077110, 1); got.IID != item.IID || got.Slot != 4 || got.Container != BoxEquip {
		t.Fatal("missing wear binding", got)
	}
}

func TestGuardReplayAndConcurrentConfirm(t *testing.T) {
	d, _, _, cid, _, _ := vaultFixture(t, t.TempDir())
	guardStock(t, d, cid, 2000011, 1, 4)
	guardStock(t, d, cid, 2000008, 0, 16)
	if _, _, err := d.GrantCoin(cid, 2*GuardFee); err != nil {
		t.Fatal(err)
	}
	q, err := d.QuoteGuard(cid, 534)
	if err != nil || q.Tpl != 1078110 {
		t.Fatal(err)
	}
	if _, _, _, err = d.ForgeGuard(cid, q, time.Now().UnixMilli()); !errors.Is(err, ErrQuoteExpired) {
		t.Fatal("expired", err)
	}
	until := time.Now().Add(time.Minute).UnixMilli()
	fake := q
	fake.Bind = 0
	if _, _, _, err = d.ForgeGuard(cid, fake, until); !errors.Is(err, ErrRevision) {
		t.Fatal("forged plan", err)
	}
	if _, err := d.sql.Exec("UPDATE holding SET rev=rev+1 WHERE cid=? AND tpl=2000011", cid); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err = d.ForgeGuard(cid, q, until); !errors.Is(err, ErrRevision) {
		t.Fatal("stale stack", err)
	}
	q, err = d.QuoteGuard(cid, 534)
	if err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() { _, _, _, err := d.ForgeGuard(cid, q, until); results <- err }()
	}
	a, b := <-results, <-results
	if a != nil {
		a, b = b, a
	}
	if a != nil || !errors.Is(b, ErrRevision) {
		t.Fatal("concurrent confirm", a, b)
	}
	coin, rev, err := d.Wallet(cid)
	if err != nil || coin != GuardFee || rev != q.WalletRev+1 || guardItem(t, d, cid, 1078110, 1).Qty != 1 || guardItem(t, d, cid, 2000011, 1).Qty != 2 {
		t.Fatal("charged twice", coin, rev, err)
	}
}

func TestGuardOnlyPlainBagMaterials(t *testing.T) {
	d, _, _, cid, alt, _ := vaultFixture(t, t.TempDir())
	guardStock(t, d, cid, 2000011, 1, 2)
	guardStock(t, d, cid, 2000008, 0, 8)
	guardStock(t, d, alt, 2000008, 0, 8)
	if _, _, err := d.GrantCoin(cid, GuardFee); err != nil {
		t.Fatal(err)
	}
	for _, attr := range []string{"container=3", "container=11", "container=12", "grade=1", "plus=2", "bind=2", "rune1=2000031", "qty=7"} {
		if _, err := d.sql.Exec("UPDATE holding SET "+attr+" WHERE cid=? AND tpl=2000008", cid); err != nil {
			t.Fatal(err)
		}
		if _, err := d.QuoteGuard(cid, 532); !errors.Is(err, ErrUnmet) {
			t.Fatal("accepted invalid input", attr, err)
		}
		if _, err := d.sql.Exec("UPDATE holding SET container=1,grade=0,plus=0,bind=0,rune1=0,qty=8 WHERE cid=? AND tpl=2000008", cid); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.QuoteGuard(cid, 535); !errors.Is(err, ErrUnmet) {
		t.Fatal("unreleased recipe", err)
	}
	if _, err := d.sql.Exec("UPDATE roster SET job=90 WHERE cid=?", cid); err != nil {
		t.Fatal(err)
	}
	if _, err := d.QuoteGuard(cid, 532); !errors.Is(err, ErrUnmet) {
		t.Fatal("fixed outfit", err)
	}
}
