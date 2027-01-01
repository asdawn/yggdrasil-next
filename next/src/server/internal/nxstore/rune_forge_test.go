package nxstore

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/repo"
)

func TestRuneForgeRecipesAndHeroWeapon(t *testing.T) {
	p, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	d, aid, _, _, _, _ := vaultFixture(t, t.TempDir())
	key := []byte("runeforgehero001")
	who, err := d.CreatePerson(aid, key, key, Person{Name: "Runes", Track: contract.TrackHero, Look: 16, Sex: 2, Job: contract.HeroJob, Level: 1, MapKey: "royalia"}, 1090001, 1)
	if err != nil {
		t.Fatal(err)
	}
	cid := who.CID
	guardStock(t, d, cid, RecipeScrap, 0, 9)
	guardStock(t, d, cid, RunePowder, 0, 14)
	if _, err = d.QuoteGuard(cid, 511); !errors.Is(err, ErrBalance) {
		t.Fatal("free ticket", err)
	}
	if _, _, err = d.GrantCoin(cid, 16040); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{501, 510, 514, 520, 524, 525, 532, 534} {
		if _, err = d.QuoteGuard(cid, id); !errors.Is(err, ErrUnmet) {
			t.Fatal("invalid hero recipe", id, err)
		}
	}
	confirm := func(q GuardQuote) {
		t.Helper()
		coin, rev, bag, err := d.ForgeGuard(cid, q, time.Now().Add(time.Minute).UnixMilli())
		if err != nil || coin != q.balance-q.Fee || bag != q.bagRev+1 || rev != q.WalletRev+1 {
			t.Fatal("payment", q.Recipe, coin, rev, bag, err)
		}
	}
	for _, r := range p.Runes.Recipe {
		q, err := d.QuoteGuard(cid, int64(r.ID-10))
		if err != nil || q.Tpl != r.Coupon || q.Second != 0 || q.Bind != 0 || q.Fee != 2000 || q.Costs[0].Qty != 3 || q.Costs[1].Qty != 2 {
			t.Fatal("ticket", q, err)
		}
		confirm(q)
		q, err = d.QuoteGuard(cid, int64(r.ID))
		if err != nil || q.Tpl != r.Out[0] || q.Second != r.Out[1] || q.Bind != 0 || q.Fee != int64(r.Coin) || q.Costs[0].Tpl != r.Coupon || q.Costs[0].Qty != 1 || q.Costs[1].Qty != r.Powder || q.Costs[1].Tpl != p.Runes.Rule.Powder {
			t.Fatal("pair", r.ID, q, err)
		}
		confirm(q)
		if guardItem(t, d, cid, r.Coupon, 0).Qty != 0 {
			t.Fatal("unused coupon", r.ID)
		}
		for _, tpl := range r.Out {
			if h := guardItem(t, d, cid, tpl, 0); h.Qty != 1 || h.Plus != 0 || h.Grade != 0 || h.Container != BoxBag || h.Dur != 0 || h.MaxDur != 0 {
				t.Fatal("result", h)
			}
		}
	}
	for index, tpl := range []int{2000035, 2000036} {
		h := guardItem(t, d, cid, tpl, 0)
		// The first inscription binds the previously transferable weapon.
		w := guardItem(t, d, cid, 1090001, index)
		op := Etch{Source: h.IID, SourceRev: h.Rev, Slot: h.Slot, Weapon: w.IID, WeaponRev: w.Rev}
		if _, err = d.Engrave(cid, op, p.Runes); err != nil {
			t.Fatal("hero socket", tpl, err)
		}
	}
	w := guardItem(t, d, cid, 1090001, 1)
	coin, _, err := d.Wallet(cid)
	if err != nil || coin != 0 || w.Rune1 != 2000035 || w.Rune2 != 2000036 || guardItem(t, d, cid, RunePowder, 0).Qty != 0 {
		t.Fatal("end state", w, coin, err)
	}
}

func TestRuneForgeCapacityAndRollback(t *testing.T) {
	d, _, _, cid, _, _ := vaultFixture(t, t.TempDir())
	guardStock(t, d, cid, 2000021, 0, 1)
	guardStock(t, d, cid, RunePowder, 1, 3)
	guardStock(t, d, cid, 2000032, 1, 999)
	guardStock(t, d, cid, 2000031, 0, 998)
	for i := 4; i < 48; i++ {
		if _, err := d.GiveDrop(cid, 1001002, 0, 1, 0); err != nil {
			t.Fatal(i, err)
		}
	}
	if _, _, err := d.GrantCoin(cid, 3000); err != nil {
		t.Fatal(err)
	}
	// One stack is full, the other has different binding. The coupon alone
	// frees a single slot, which is not enough to deliver both pieces.
	if _, err := d.QuoteGuard(cid, 521); !errors.Is(err, ErrSpace) {
		t.Fatal("one slot short", err)
	}
	exec := func(set string) {
		t.Helper()
		if _, err := d.sql.Exec("UPDATE holding SET "+set+" WHERE cid=? AND tpl=2000032", cid); err != nil {
			t.Fatal(err)
		}
	}
	exec("qty=998,plus=1")
	if _, err := d.QuoteGuard(cid, 521); !errors.Is(err, ErrSpace) {
		t.Fatal("would merge into modified stack", err)
	}
	exec("plus=0")
	q, err := d.QuoteGuard(cid, 521)
	if err != nil || q.Bind != 1 || q.Costs[0].Bind != 0 || q.Costs[1].Bind != 1 {
		t.Fatal(q, err)
	}
	until := time.Now().Add(time.Minute).UnixMilli()
	tampered := q
	tampered.Second = 2000036
	if _, _, _, err = d.ForgeGuard(cid, tampered, until); !errors.Is(err, ErrRevision) {
		t.Fatal("modified output", err)
	}
	if _, _, _, err = d.ForgeGuard(cid, q, time.Now().UnixMilli()); !errors.Is(err, ErrQuoteExpired) {
		t.Fatal("expiry", err)
	}
	stop := errors.New("reject pair commit")
	d.Hook = func() error { return stop }
	_, _, _, err = d.ForgeGuard(cid, q, until)
	d.Hook = nil
	if !errors.Is(err, stop) {
		t.Fatal(err)
	}
	if same, err := d.QuoteGuard(cid, 521); err != nil || q != same || guardItem(t, d, cid, 2000031, 1).IID != 0 || guardItem(t, d, cid, 2000032, 1).Qty != 998 {
		t.Fatal("partial write", err)
	}
	results := make(chan error, 2)
	for range 2 {
		go func() { _, _, _, e := d.ForgeGuard(cid, q, until); results <- e }()
	}
	x, y := <-results, <-results
	if !(x == nil && errors.Is(y, ErrRevision) || y == nil && errors.Is(x, ErrRevision)) {
		t.Fatal("repeat payment", x, y)
	}
	first := guardItem(t, d, cid, 2000031, 1)
	if first.Qty != 1 || first.Slot != 0 || guardItem(t, d, cid, 2000032, 1).Qty != 999 || guardItem(t, d, cid, 2000031, 0).Qty != 998 || guardItem(t, d, cid, RunePowder, 1).Qty != 1 {
		t.Fatal("unexpected stack merge", first)
	}
}

func TestRuneForgeTwoFreedSlotsAndStorage(t *testing.T) {
	d, aid, _, cid, _, _ := vaultFixture(t, t.TempDir())
	guardStock(t, d, cid, 2000023, 1, 1)
	guardStock(t, d, cid, RunePowder, 0, 2)
	for i := 2; i < 48; i++ {
		if _, err := d.GiveDrop(cid, 1001002, 0, 1, 0); err != nil {
			t.Fatal(i, err)
		}
	}
	if _, _, err := d.GrantCoin(cid, 3000); err != nil {
		t.Fatal(err)
	}
	q, err := d.QuoteGuard(cid, 523)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err = d.ForgeGuard(cid, q, time.Now().Add(time.Minute).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	for i, tpl := range []int{2000035, 2000036} {
		h := guardItem(t, d, cid, tpl, 1)
		if h.Slot != i || h.Qty != 1 {
			t.Fatal("wrong output", h)
		}
		m := VaultMove{From: BoxBag, To: BoxShared, Slot: h.Slot, IID: h.IID, Revision: h.Rev}
		if _, err = d.MoveVault(aid, cid, m); !errors.Is(err, ErrBound) {
			t.Fatal("shared", err)
		}
		m.To = BoxPersonal
		if _, err = d.MoveVault(aid, cid, m); err != nil {
			t.Fatal("personal", err)
		}
	}
	for _, tpl := range []int{2000009, 2000021, 2000022, 2000023, 2000031, 2000032, 2000033, 2000034, 2000035, 2000036} {
		if !storable(tpl, 0, 0, true) || !storable(tpl, 1, 0, false) || storable(tpl, 1, 0, true) || storable(tpl, 2, 0, false) || storable(tpl, 1, 1, false) {
			t.Fatal("scope", tpl)
		}
	}
}
