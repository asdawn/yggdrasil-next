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

func TestPartyCoinContention(t *testing.T) {
	root := t.TempDir()
	if err := Init(root, "party"); err != nil {
		t.Fatal(err)
	}
	d, err := Open(root, "party")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	checkPartyBalances(t, d, concurrentParty(t, d))
}

// Concurrent registrations can queue between kills but never between the two
// wallet updates of a single batch. Each revision pair identifies exactly
// one settlement, even if callers receive the results in a different order.
func concurrentParty(t *testing.T, d *DB) []PartyWallet {
	t.Helper()
	const workers = 24
	ids := []int64{17, 9, 42, 3}
	for _, id := range ids {
		if _, err := d.sql.Exec("INSERT INTO wallet(cid,coin,rev) VALUES(?,0,1)", id); err != nil {
			t.Fatal(err)
		}
	}
	type reply struct {
		ids                         []int64
		paid                        []PartyWallet
		registrationErr, paymentErr error
	}
	start := make(chan struct{})
	done := make(chan reply, workers)
	for i := range workers {
		go func() {
			<-start
			r := reply{ids: append([]int64{}, ids...)}
			r.ids[0], r.ids[i%4] = r.ids[i%4], r.ids[0]
			_, r.registrationErr = d.Register("sameparty", HashPass("fixture"))
			r.paid, r.paymentErr = d.GrantPartyCoinBatch([]PartyShare{
				{Members: r.ids, Amount: 7},
				{Members: ids, Amount: 13},
			})
			done <- r
		}()
	}
	close(start)
	seen := map[int64]bool{}
	won := 0
	for range workers {
		r := <-done
		if r.registrationErr == nil {
			won++
		} else if !errors.Is(r.registrationErr, ErrExists) {
			t.Error("registration", r.registrationErr)
		}
		if r.paymentErr != nil || len(r.paid) != len(ids) {
			t.Error("settlement", r.paid, r.paymentErr)
			continue
		}
		rev := r.paid[0].Rev
		if rev < 3 || rev > 1+workers*2 || rev%2 == 0 || seen[rev] {
			t.Error("duplicate or torn batch", rev)
		}
		seen[rev] = true
		for i, w := range r.paid {
			if w.CID != r.ids[i] || w.Rev != rev || w.Coins != (rev-1)*10 {
				t.Error("order or amount", r.ids, r.paid)
				break
			}
		}
	}
	if won != 1 || len(seen) != workers {
		t.Error("unique registrations, distinct awards", won, len(seen))
	}
	want := make([]PartyWallet, len(ids))
	for i, id := range ids {
		want[i] = PartyWallet{id, workers * 20, 1 + workers*2}
	}
	return want
}

func checkPartyBalances(t *testing.T, d *DB, wallets []PartyWallet) {
	t.Helper()
	for _, w := range wallets {
		coins, rev, err := d.Wallet(w.CID)
		if err != nil || coins != w.Coins || rev != w.Rev {
			t.Error("wallet", w, coins, rev, err)
		}
	}
}
