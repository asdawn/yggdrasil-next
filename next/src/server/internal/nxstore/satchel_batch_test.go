package nxstore

import (
	"errors"
	"slices"
	"testing"
	"time"
)

func tidyRequest(t *testing.T, d *DB, cid int64) ItemMove {
	t.Helper()
	return satchelMove(t, d, cid, Holding{Container: BoxBag}, 18, BoxBag, 0)
}

func TestSatchelTidyAndForge(t *testing.T) {
	d, _, cid, _ := mixedBagFixture(t, 1, 1001001)
	guardStock(t, d, cid, 2000011, 0, 2)
	guardStock(t, d, cid, RunePowder, 0, 8)
	if _, _, err := d.GrantCoin(cid, GuardFee); err != nil {
		t.Fatal(err)
	}
	// A strip of rings in the middle row blocks every height-three result.
	// A quote must not assume the player has already chosen Tidy.
	for i := range 20 {
		if _, err := d.GiveDrop(cid, 1061001+i, 0, 1, 0); err != nil {
			t.Fatal(err)
		}
		ring := guardItem(t, d, cid, 1061001+i, 0)
		if _, err := d.MoveItem(cid, satchelMove(t, d, cid, ring, 1, BoxBag, 20+i%10+30*(i/10))); err != nil {
			t.Fatal(err)
		}
	}
	unchanged := checkUnchanged(t, d, cid)
	if q, err := d.QuoteGuard(cid, 532); err != ErrSpace || !q.FitsAfterTidy || q.BlockedSize.W != 2 || q.BlockedSize.H != 3 {
		t.Fatal("need a manual tidy before forging", q.BlockedSize, q.FitsAfterTidy, err)
	}
	req := tidyRequest(t, d, cid)
	stop := errors.New("layout rollback")
	d.Hook = func() error { return stop }
	if _, err := d.MoveItem(cid, req); !errors.Is(err, stop) {
		t.Fatal(err)
	}
	d.Hook = nil
	unchanged()
	rev, err := d.MoveItem(cid, req)
	if err != nil || rev != req.BagRev+1 {
		t.Fatal("tidy revision", rev, err)
	}
	if _, err = d.MoveItem(cid, req); err != ErrRevision {
		t.Fatal("stale tidy", err)
	}
	unchanged = checkUnchanged(t, d, cid)
	req = tidyRequest(t, d, cid)
	if again, err := d.MoveItem(cid, req); err != nil || again != rev {
		t.Fatal("a no-op tidy must not bump revisions", again, err)
	}
	unchanged()
	q, err := d.QuoteGuard(cid, 532)
	if err != nil {
		t.Fatal("quote after tidy", err)
	}
	coin, _, bag, err := d.ForgeGuard(cid, q, time.Now().Add(time.Minute).UnixMilli())
	if err != nil || coin != 0 || bag != rev+1 {
		t.Fatal("forge", coin, bag, err)
	}
	h := guardItem(t, d, cid, q.Tpl, 0)
	if h.Slot != 22 || h.Grade != GuardGrade {
		t.Fatal("forged piece overlapped a ring", h)
	}
}

func TestSatchelForgeAdviceUsesSpentStacks(t *testing.T) {
	d, _, cid, _ := mixedBagFixture(t, 1, 1001001)
	if _, _, err := d.GrantCoin(cid, GuardFee); err != nil {
		t.Fatal(err)
	}
	// Rings block the middle row even after consuming both ingredients.
	// Tidy alone fills the first six rows. Only then can spending the
	// last two stacks free cells 58 and 59 for the top edge of the result.
	for range 60 {
		if _, err := d.GiveDrop(cid, 1061001, 0, 1, 0); err != nil {
			t.Fatal(err)
		}
	}
	guardStock(t, d, cid, GuardPattern, 1, 2)
	guardStock(t, d, cid, RunePowder, 0, 8)
	if _, err := d.sql.Exec("DELETE FROM holding WHERE cid=? AND container=? AND slot IN (0,1)", cid, BoxBag); err != nil {
		t.Fatal(err)
	}
	unchanged := checkUnchanged(t, d, cid)
	if q, err := d.QuoteGuard(cid, 532); err != ErrSpace || !q.FitsAfterTidy {
		t.Fatal("omitted freed anchors", q, err)
	}
	unchanged()
	if _, err := d.MoveItem(cid, tidyRequest(t, d, cid)); err != nil {
		t.Fatal(err)
	}
	q, err := d.QuoteGuard(cid, 532)
	if err != nil || q.FitsAfterTidy || q.Bind != 1 {
		t.Fatal(q, err)
	}
	if _, _, _, err := d.ForgeGuard(cid, q, time.Now().Add(time.Minute).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if h := guardItem(t, d, cid, q.Tpl, 1); h.Slot != 58 {
		t.Fatal(h)
	}
}

func TestSatchelTidyWingsAfterExpansion(t *testing.T) {
	d, _, cid, _ := mixedBagFixture(t, 1, 1001001)
	for _, tpl := range []int{1021001, 1065140, 1061001, 1064067, 1061002, 1065140, 1061003, 1065140} {
		if _, err := d.GiveDrop(cid, tpl, 0, 1, 0); err != nil {
			t.Fatal(err)
		}
	}
	items, err := d.Holdings(cid)
	if err != nil {
		t.Fatal(err)
	}
	var slots []int
	for _, h := range items {
		if h.Container == BoxBag {
			slots = append(slots, h.Slot)
		}
	}
	if !slices.Equal(slots, []int{0, 2, 5, 6, 8, 22, 9, 35}) {
		t.Fatal("unexpected source layout", slots)
	}
	unchanged := checkUnchanged(t, d, cid)
	if _, err := d.PreviewSatchel(cid, *d.table); err != nil {
		t.Fatal("new bag should fit the wing layout", err)
	}
	unchanged()
	req := tidyRequest(t, d, cid)
	stop := errors.New("interrupt wing sort")
	d.Hook = func() error { return stop }
	if _, err := d.MoveItem(cid, req); err != stop {
		t.Fatal("rollback", err)
	}
	d.Hook = nil
	unchanged()
	rev, err := d.MoveItem(cid, req)
	if err != nil || rev != req.BagRev+1 {
		t.Fatal("valid wing layout", rev, err)
	}
	defer checkUnchanged(t, d, cid)()
	if again, err := d.MoveItem(cid, tidyRequest(t, d, cid)); err != nil || again != rev {
		t.Fatal("repeat wing sort", again, err)
	}
}

func TestSatchelForgePairAndRecheck(t *testing.T) {
	d, aid, cid, _ := mixedBagFixture(t, 1, 1001001)
	guardStock(t, d, cid, 2000021, BindStarter, 1)
	guardStock(t, d, cid, RunePowder, 0, 3)
	if _, _, err := d.GrantCoin(cid, 3000); err != nil {
		t.Fatal(err)
	}
	fillRings(t, d, cid, 78)
	unchanged := checkUnchanged(t, d, cid)
	if _, err := d.QuoteGuard(cid, 521); err != ErrSpace {
		t.Fatal("only one anchor would be released", err)
	}
	unchanged()
	items, err := d.Holdings(cid)
	if err != nil {
		t.Fatal(err)
	}
	ring := items[len(items)-1]
	if _, err = d.MoveVault(aid, cid, VaultMove{BoxBag, BoxPersonal, ring.Slot, ring.IID, ring.Rev}); err != nil {
		t.Fatal(err)
	}
	q, err := d.QuoteGuard(cid, 521)
	if err != nil {
		t.Fatal(err)
	}
	fillRings(t, d, cid, 1)
	until := time.Now().Add(time.Minute).UnixMilli()
	unchanged = checkUnchanged(t, d, cid)
	if _, _, _, err := d.ForgeGuard(cid, q, until); err != ErrRevision {
		t.Fatal("accepted a stale quote", err)
	}
	unchanged()
	// Both stacks will now be exhausted. The two outputs reuse their cells.
	if _, err := d.sql.Exec("UPDATE holding SET qty=2 WHERE cid=? AND tpl=?", cid, RunePowder); err != nil {
		t.Fatal(err)
	}
	q, err = d.QuoteGuard(cid, 521)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, bag, err := d.ForgeGuard(cid, q, until); err != nil || bag != q.bagRev+1 {
		t.Fatal("paired delivery", bag, err)
	}
	for at, tpl := range []int{q.Tpl, q.Second} {
		if h := guardItem(t, d, cid, tpl, BindStarter); h.Slot != at || h.Qty != 1 {
			t.Fatal("wrong output slot or binding", h)
		}
	}
}

func TestSatchelGroupedRewards(t *testing.T) {
	d, aid, cid, _ := mixedBagFixture(t, 1, 1001001)
	sites := ChartSites{StoneX: 19, StoneY: 32, ChestX: 10, ChestY: 45}
	first, _, err := d.ApplyTreasure(cid, 0, TreasureTake, 1, sites)
	if err != nil {
		t.Fatal(err)
	}
	trace, _, err := d.ApplyTreasure(cid, first.Rev, TreasureTrace, 1, ChartSites{})
	if err != nil {
		t.Fatal(err)
	}
	fillRings(t, d, cid, 79)
	unchanged := checkUnchanged(t, d, cid)
	if _, _, err := d.ApplyTreasure(cid, trace.Rev, TreasureDig, 1, sites); err != ErrSpace {
		t.Fatal("one reward fit but the other did not", err)
	}
	unchanged()
	if got, err := d.LoadTreasure(cid); err != nil || got != trace {
		t.Fatal("treasure quest advanced", got, err)
	}
	items, err := d.Holdings(cid)
	if err != nil {
		t.Fatal(err)
	}
	ring := items[1]
	rev, err := d.MoveVault(aid, cid, VaultMove{BoxBag, BoxPersonal, ring.Slot, ring.IID, ring.Rev})
	if err != nil {
		t.Fatal(err)
	}
	done, bag, err := d.ApplyTreasure(cid, trace.Rev, TreasureDig, 1, sites)
	if err != nil || bag != rev+1 || done.Done != 1 {
		t.Fatal("treasure retry", done, bag, err)
	}
	if guardItem(t, d, cid, GemSoul, BindStarter).Slot != 0 || guardItem(t, d, cid, TreasureRune(1), BindStarter).Slot != 79 {
		t.Fatal("whole award did not reuse both anchors")
	}
}

func TestSatchelCharmAndHuntBook(t *testing.T) {
	d, aid, cid, _ := mixedBagFixture(t, 1, 1001001)
	if _, _, err := d.GrantCoin(cid, 1000); err != nil {
		t.Fatal(err)
	}
	var pattern int64
	for _, id := range []int{1, 3, 5, 2, 6, 4} {
		pattern = pattern<<6 | int64(id)
		if _, err := d.GiveBound(cid, 2000030+id, 0); err != nil {
			t.Fatal(err)
		}
	}
	first := guardItem(t, d, cid, 2000031, 0)
	q := ElvenOrder{Source: first.IID, SourceRev: first.Rev, Pattern: pattern, Output: 2100131, Slot: first.Slot, Fee: 1000}
	fillRings(t, d, cid, 74)
	unchanged := checkUnchanged(t, d, cid)
	if _, err := d.ElvenCraft(cid, q); err != ErrSpace {
		t.Fatal("six horizontal cells cannot hold a tall charm", err)
	}
	unchanged()
	if err := d.SaveTrail(cid, 10, 5, 0); err != nil {
		t.Fatal(err)
	}
	if _, stored, err := d.ClaimHuntBook(cid, 2, 2200012); err != nil || !stored {
		t.Fatal("book should go to overflow", stored, err)
	}
	items, err := d.Holdings(cid)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range items {
		if h.Container == BoxBag && (h.Slot == 10 || h.Slot == 20) {
			if _, err := d.MoveVault(aid, cid, VaultMove{BoxBag, BoxPersonal, h.Slot, h.IID, h.Rev}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := d.ElvenCraft(cid, q); err != nil {
		t.Fatal("freed vertical rectangle", err)
	}
	if h := guardItem(t, d, cid, 2100131, 0); h.Qty != 1 || h.Slot != 0 {
		t.Fatal("bad charm placement", h)
	}
	locker, _, err := d.LockerItems(cid)
	if err != nil || len(locker) != 1 || locker[0].Tpl != 2200012 {
		t.Fatal("missing earned book", locker, err)
	}
	unchanged = checkUnchanged(t, d, cid)
	_, err = d.ClaimLocker(cid, locker[0].Slot, locker[0].IID, locker[0].Rev)
	var full *LockerClaimError
	if !errors.Is(err, ErrSpace) || !errors.As(err, &full) || full.Size.W != 1 || full.Size.H != 2 || !full.FitsSorted {
		t.Fatal("book overlapped charm or lost combined claim advice", err, full)
	}
	unchanged()
}

func TestSatchelTransfer(t *testing.T) {
	d, aid, cid, legacy := mixedBagFixture(t, 1, 1001001)
	if _, err := d.GrantHolding(cid, 9000001, 2); err != ErrRange {
		t.Fatal("virtual M0 template accepted", err)
	}
	for i := range 10 {
		if _, err := d.GiveDrop(cid, 1021001+i, 0, 1, 0); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.GiveDrop(legacy, 1064067, 0, 2, 4); err != nil {
		t.Fatal(err)
	}
	h := guardItem(t, d, legacy, 1064067, 0)
	transfer := func() error {
		op := []byte("transfer-grid-01")
		_, err := d.MoveHolding(aid, op, op, h.IID, cid, h.Rev)
		return err
	}
	sender, receiver := checkUnchanged(t, d, legacy), checkUnchanged(t, d, cid)
	if err := transfer(); err != ErrSpace {
		t.Fatal("fragmented transfer", err)
	}
	sender()
	receiver()
	sword := guardItem(t, d, cid, 1021003, 0)
	toRev, err := d.MoveVault(aid, cid, VaultMove{BoxBag, BoxPersonal, sword.Slot, sword.IID, sword.Rev})
	if err != nil {
		t.Fatal(err)
	}
	receiver = checkUnchanged(t, d, cid)
	fromRev, err := d.BagRev(legacy)
	if err != nil {
		t.Fatal(err)
	}
	stop := errors.New("transfer interrupted")
	d.Hook = func() error { return stop }
	if err := transfer(); !errors.Is(err, stop) {
		t.Fatal("transfer rollback", err)
	}
	d.Hook = nil
	sender()
	receiver()
	if err := transfer(); err != nil {
		t.Fatal(err)
	}
	got := guardItem(t, d, cid, h.Tpl, 0)
	h.CID, h.Slot, h.Rev = cid, 4, h.Rev+1
	if got != h {
		t.Fatal("wrong instance or anchor", got, h)
	}
	for id, want := range map[int64]int64{legacy: fromRev + 1, cid: toRev + 1} {
		if rev, err := d.BagRev(id); err != nil || rev != want {
			t.Fatal("transfer revision", id, rev, err)
		}
	}
}
