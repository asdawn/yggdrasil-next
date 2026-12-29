package nxstore

import (
	"errors"
	"reflect"
	"testing"
)

func TestShopBuyUsesPartialStacks(t *testing.T) {
	root := t.TempDir()
	if err := Init(root, "next"); err != nil {
		t.Fatal(err)
	}
	db, err := Open(root, "next")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a, err := db.Register("refill", HashPass("trial"))
	if err != nil {
		t.Fatal(err)
	}
	op := make([]byte, 16)
	op[0] = 11
	p, err := db.CreatePerson(a.AID, op, op, Person{Name: "refill", Track: 1, Look: 1, Sex: 1, Job: 1, Level: 1, MapKey: "royalia"}, 1001001, 1)
	if err != nil {
		t.Fatal(err)
	}
	cid := p.CID
	coins, rev, err := db.GrantCoin(cid, 50000)
	if err != nil {
		t.Fatal(err)
	}
	const hp, mp = 2100001, 2100011
	for _, grant := range [][2]int{{hp, BindStarter}, {mp, 0}} {
		if _, err := db.GiveBound(cid, grant[0], grant[1]); err != nil {
			t.Fatal(err)
		}
	}
	load := func() []Holding {
		t.Helper()
		rows, err := db.Holdings(cid)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	// Three orders of 60 need two stacks, not three. Never use a matching
	// bound stack or another potion's slot, even if they come first.
	var bag int64
	for i := 0; i < 3; i++ {
		coins, rev, bag, err = db.Buy(cid, rev, 6000, hp, 60)
		if err != nil {
			t.Fatal(err)
		}
	}
	check := func(want []Holding) {
		t.Helper()
		if c, r, err := db.Wallet(cid); err != nil || c != coins || r != rev {
			t.Fatal("wallet", c, r, err)
		}
		if b, err := db.BagRev(cid); err != nil || b != bag {
			t.Fatal("bag revision", b, err)
		}
		if got := load(); !reflect.DeepEqual(got, want) {
			t.Fatal("unexpected inventory change", got[:min(5, len(got))])
		}
	}
	rows := load()
	if len(rows) != 5 || rows[1].Qty != 1 || rows[2].Qty != 1 || rows[3].Qty != 99 || rows[4].Qty != 81 {
		t.Fatalf("unexpected stacks %+v", rows)
	}
	for i := 4; i < 48; i++ {
		if bag, err = db.GiveDrop(cid, 1042011, 0, 1, 0); err != nil {
			t.Fatal(err)
		}
	}
	// Fill the second stack to 94, then sell seven from the first. All 48
	// slots are occupied, but 92 + 94 still leaves room for twelve.
	coins, rev, bag, err = db.Buy(cid, rev, 1300, hp, 13)
	if err != nil {
		t.Fatal(err)
	}
	coins, rev, bag, err = db.Sell(cid, rev, rows[3].IID, rows[3].Rev, 7, 175)
	if err != nil {
		t.Fatal(err)
	}
	rows = load()
	if _, _, _, err := db.Buy(cid, rev, 1300, hp, 13); err != ErrSpace {
		t.Fatal("insufficient space", err)
	}
	check(rows)
	failed := errors.New("interrupted refill")
	db.Hook = func() error { return failed }
	if _, _, _, err := db.Buy(cid, rev, 1200, hp, 12); err != failed {
		t.Fatal("interruption", err)
	}
	db.Hook = nil
	check(rows)
	c, r, b, err := db.Buy(cid, rev, 1200, hp, 12)
	if err != nil || c != coins-1200 || r != rev+1 || b != bag+1 {
		t.Fatal(c, r, b, err)
	}
	coins, rev, bag = c, r, b
	for i := 3; i <= 4; i++ {
		rows[i].Qty = 99
		rows[i].Rev++
	}
	check(rows)
	if _, _, _, err := db.Buy(cid, rev-1, 1200, hp, 12); err != ErrRevision {
		t.Fatal("stale quote", err)
	}
	check(rows)
}
