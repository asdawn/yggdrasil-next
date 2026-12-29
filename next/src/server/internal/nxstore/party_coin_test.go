package nxstore

import (
	"errors"
	"slices"
	"testing"
)

func TestPartyCoinBatchOrder(t *testing.T) {
	root := t.TempDir()
	if err := Init(root, "party"); err != nil {
		t.Fatal(err)
	}
	d, err := Open(root, "party")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	const limit int64 = 1 << 62
	before := []PartyWallet{{7, limit - 37, 2}, {1, 25, 5}, {4, limit, 3}, {3, 10, 4}}
	for _, w := range before {
		if _, err = d.sql.Exec("INSERT INTO wallet (cid,coin,rev) VALUES(?,?,?)", w.CID, w.Coins, w.Rev); err != nil {
			t.Fatal(err)
		}
	}
	check := func(rows []PartyWallet) {
		t.Helper()
		for _, w := range rows {
			money, rev, err := d.Wallet(w.CID)
			if err != nil || money != w.Coins || rev != w.Rev {
				t.Fatal("wallet", w, money, rev, err)
			}
		}
	}
	// Members can move or leave between kills. CID 7 cannot accept the
	// middle share, but still has room for the last one. CID 9 is missing.
	cuts := []PartyShare{{[]int64{7, 1, 4}, 30}, {[]int64{3, 7, 9, 4}, 15}, {[]int64{1, 7, 3}, 7}}
	fail := errors.New("commit failed")
	calls := 0
	d.Hook = func() error { calls++; return fail }
	for _, bad := range [][]PartyShare{nil, {cuts[0], {[]int64{1, 1}, 2}}, {cuts[0], {[]int64{1}, 0}}} {
		if got, err := d.GrantPartyCoinBatch(bad); err != ErrRange || len(got) != 0 || calls != 0 {
			t.Fatal(bad, got, err, calls)
		}
	}
	if got, err := d.GrantPartyCoinBatch(cuts); err != fail || len(got) != 0 || calls != 1 {
		t.Fatal("rollback", got, err, calls)
	}
	check(before)
	d.Hook = func() error { calls++; return nil }
	want := []PartyWallet{{7, limit, 4}, {1, 62, 7}, {3, 32, 6}}
	got, err := d.GrantPartyCoinBatch(cuts)
	if err != nil || !slices.Equal(got, want) || calls != 2 {
		t.Fatal(got, want, err, calls)
	}
	check(append(want, before[2]))
}

func TestPartyCoinTransaction(t *testing.T) {
	root := t.TempDir()
	if err := Init(root, "party"); err != nil {
		t.Fatal(err)
	}
	d, err := Open(root, "party")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if d != nil {
			d.Close()
		}
	}()
	const cap int64 = 1 << 62
	before := []PartyWallet{{7, 50, 2}, {1, cap - 1, 4}, {6, cap - 30, 8}, {2, 140, 3}}
	for _, w := range before {
		if _, err = d.sql.Exec("INSERT INTO wallet (cid,coin,rev) VALUES(?,?,?)", w.CID, w.Coins, w.Rev); err != nil {
			t.Fatal(err)
		}
	}
	check := func(all []PartyWallet) {
		t.Helper()
		for _, w := range all {
			money, rev, err := d.Wallet(w.CID)
			if err != nil || money != w.Coins || rev != w.Rev {
				t.Fatalf("want %+v got %d rev %d, %v", w, money, rev, err)
			}
		}
	}
	fail := errors.New("injected commit failure")
	calls := 0
	d.Hook = func() error { calls++; return fail }
	for _, ids := range [][]int64{nil, {7, 7}, {7, 0}, {1, 6, 7, 2, 8}} {
		if got, err := d.GrantPartyCoin(ids, 30); err != ErrRange || len(got) != 0 {
			t.Fatal(ids, got, err)
		}
	}
	if got, err := d.GrantPartyCoin([]int64{7}, 0); err != ErrRange || len(got) != 0 {
		t.Fatal(got, err)
	}
	if got, err := d.GrantPartyCoin([]int64{1, 42}, 30); err != nil || len(got) != 0 || calls != 0 {
		t.Fatal("capped or missing", got, calls, err)
	}
	ids := []int64{7, 1, 6, 2}
	if got, err := d.GrantPartyCoin(ids, 30); err != fail || len(got) != 0 || calls != 1 {
		t.Fatal("rollback", got, err, calls)
	}
	check(before)
	calls = 0
	d.Hook = func() error { calls++; return nil }
	want := []PartyWallet{{7, 80, 3}, {6, cap, 9}, {2, 170, 4}}
	got, err := d.GrantPartyCoin(ids, 30)
	if err != nil || !slices.Equal(got, want) || calls != 1 {
		t.Fatal("award order", got, err, calls)
	}
	check(append(want, before[1]))
	d.Hook = nil
	if err = d.Close(); err != nil {
		t.Fatal(err)
	}
	d, err = Open(root, "party")
	if err != nil {
		t.Fatal(err)
	}
	check(append(want, before[1]))
}
