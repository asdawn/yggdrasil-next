package nxstore

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/next/satchel"
	"reliquia/server/internal/repo"
)

func mixedBagFixture(t *testing.T, job, tpl int) (*DB, int64, int64, int64) {
	t.Helper()
	root := t.TempDir()
	if err := Init(root, "next"); err != nil {
		t.Fatal(err)
	}
	pack, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	d, err := OpenWithItems(root, "next", pack.Items)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	acc, err := d.Register("mixed", HashPass("local"))
	if err != nil {
		t.Fatal(err)
	}
	create := func(name string, multi bool) int64 {
		op := make([]byte, 16)
		copy(op, name)
		p := Person{Name: name, Track: contract.TrackNormal, Satchel: multi, Job: job, Level: 180, Sex: 1, Look: 1, MapKey: "royalia"}
		who, err := d.CreatePerson(acc.AID, op, op, p, tpl, 1)
		if err != nil {
			t.Fatal(err)
		}
		return who.CID
	}
	return d, acc.AID, create("grid", true), create("legacy", false)
}

func satchelMove(t *testing.T, d *DB, cid int64, h Holding, verb, box, slot int) ItemMove {
	t.Helper()
	p, err := d.Person(cid)
	if err != nil {
		t.Fatal(err)
	}
	bag, err := d.BagRev(cid)
	if err != nil {
		t.Fatal(err)
	}
	return ItemMove{Verb: verb, From: int64(h.Container), Slot: h.Slot, To: int64(box), Target: slot,
		IID: h.IID, Revision: h.Rev, CharRev: p.CharRev, BagRev: bag}
}

func TestSatchelMixedLayoutsAndOverflow(t *testing.T) {
	d, aid, cid, legacy := mixedBagFixture(t, 1, 1001001)
	for i := range 9 {
		if _, err := d.GiveDrop(cid, 1021001+i, 0, 1, 0); err != nil {
			t.Fatal(err)
		}
		if h := guardItem(t, d, cid, 1021001+i, 0); h.Slot != 2*(i%5)+40*(i/5) {
			t.Fatal("expected nine 2 by 4 swords", h)
		}
	}
	// Split the final 2x4 rectangle so the cloak cannot fit.
	fillRings(t, d, cid, 3)
	if _, err := d.GiveDrop(cid, 1064067, 0, 2, 0); err != ErrSpace {
		t.Fatal("no rectangle", err)
	}
	if _, stored, err := d.PickDrop(cid, FieldDrop{Tpl: 1064067, Grade: 2, Plus: 3}); err != nil || !stored {
		t.Fatal("pickup did not overflow", stored, err)
	}
	locker, total, err := d.LockerItems(cid)
	if err != nil || total != 1 || len(locker) != 1 {
		t.Fatal("locker", locker, total, err)
	}
	cloak := locker[0]
	claim := func() error {
		_, err := d.ClaimLocker(cid, cloak.Slot, cloak.IID, cloak.Rev)
		return err
	}
	unchanged := checkUnchanged(t, d, cid)
	checkBlockedClaim(t, claim(), 3, false)
	unchanged()
	if _, err := d.GiveChart(cid, DigSite{"grassland", 14, 23}); err != nil {
		t.Fatal(err)
	}
	chart := guardItem(t, d, cid, FieldChart, BindStarter)
	if chart.Slot != 59 {
		t.Fatal("expected first uncovered cell", chart)
	}
	unchanged = checkUnchanged(t, d, cid)
	if _, _, err := d.Dig(cid, chart, DigReward{Tpl: 1064067, Grade: 8}); err != ErrRange {
		t.Fatal("invalid prize consumed chart", err)
	}
	unchanged()
	if _, stored, err := d.Dig(cid, chart, DigReward{Tpl: GoldCoin}); err != nil || stored {
		t.Fatal("expected gold in bag", stored, err)
	}
	if h := guardItem(t, d, cid, GoldCoin, BindStarter); h.Slot != 59 {
		t.Fatal("reward missed released cell", h)
	}
	sword := guardItem(t, d, cid, 1021002, 0)
	if _, err = d.MoveVault(aid, cid, VaultMove{BoxBag, BoxPersonal, sword.Slot, sword.IID, sword.Rev}); err != nil {
		t.Fatal(err)
	}
	if err = claim(); err != nil {
		t.Fatal(err)
	}
	got := guardItem(t, d, cid, cloak.Tpl, 0)
	if got.IID != cloak.IID || got.Rev != cloak.Rev+1 || got.Plus != 3 || got.Grade != 2 || got.Slot != 2 {
		t.Fatal("claim lost metadata or wrong anchor", got)
	}
	unchanged = checkUnchanged(t, d, cid)
	var blocked *VaultSpaceError
	_, err = d.MoveVault(aid, cid, VaultMove{BoxPersonal, BoxBag, 0, sword.IID, sword.Rev + 1})
	if !errors.Is(err, ErrSpace) || !errors.As(err, &blocked) || blocked.Size != (satchel.Size{W: 2, H: 4}) {
		t.Fatal("vault overlapped cloak or lost sword dimensions", err)
	}
	unchanged()
	// Store in shared, then withdraw into a sibling's unmodified 48-slot bag.
	if _, err = d.MoveVault(aid, cid, VaultMove{BoxBag, BoxShared, got.Slot, got.IID, got.Rev}); err != nil {
		t.Fatal(err)
	}
	if _, err = d.MoveVault(aid, cid, VaultMove{BoxPersonal, BoxBag, 0, sword.IID, sword.Rev + 1}); err != nil {
		t.Fatal(err)
	}
	if h := guardItem(t, d, cid, sword.Tpl, 0); h.Slot != 2 {
		t.Fatal("vacated rectangle not reused", h)
	}
	fillRings(t, d, legacy, 47)
	if _, err = d.MoveVault(aid, legacy, VaultMove{BoxShared, BoxBag, 0, got.IID, got.Rev + 1}); err != nil {
		t.Fatal(err)
	}
	if h := guardItem(t, d, legacy, got.Tpl, 0); h.IID != cloak.IID || h.Slot != 47 || h.CID != legacy {
		t.Fatal("legacy stack lost its last slot", h)
	}
	if _, err := d.GiveDrop(legacy, 1061001, 0, 1, 0); err != ErrSpace {
		t.Fatal("legacy overflow", err)
	}
}

func TestSatchelDigAndLocker(t *testing.T) {
	d, _, cid, legacy := mixedBagFixture(t, 1, 1001001)
	site := DigSite{"grassland", 30, 32}
	prize := DigReward{Tpl: 1001010, Grade: 4}
	firstChart := func(cid int64) Holding {
		t.Helper()
		rows, err := d.Holdings(cid)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range rows {
			if v.Tpl == FieldChart && v.Container == BoxBag {
				return v
			}
		}
		t.Fatal("missing chart")
		return Holding{}
	}
	// An old bag still reuses the chart's exact slot, even when full.
	for range 48 {
		if _, err := d.GiveChart(legacy, site); err != nil {
			t.Fatal(err)
		}
	}
	h := firstChart(legacy)
	if _, stored, err := d.Dig(legacy, h, prize); err != nil || stored {
		t.Fatal("legacy", stored, err)
	}
	if sword := guardItem(t, d, legacy, prize.Tpl, BindStarter); sword.Slot != h.Slot || sword.Grade != prize.Grade {
		t.Fatal("slot or grade", sword)
	}

	// One vacated cell cannot hold a 1×3 sword. There is no public ground
	// to return it to, so the prize must survive a full locker page.
	for range 80 {
		if _, err := d.GiveChart(cid, site); err != nil {
			t.Fatal(err)
		}
	}
	ring := FieldDrop{Tpl: 1061001}
	for range lockerPage {
		if _, stored, err := d.PickDrop(cid, ring); err != nil || !stored {
			t.Fatal("fill", stored, err)
		}
	}
	chart := firstChart(cid)
	before, err := d.BagRev(cid)
	if err != nil {
		t.Fatal(err)
	}
	unchanged := checkUnchanged(t, d, cid)
	fault := errors.New("aborted dig commit")
	d.Hook = func() error { return fault }
	if rev, stored, err := d.Dig(cid, chart, prize); err != fault || stored || rev != 0 {
		t.Fatal("commit failure", rev, stored, err)
	}
	d.Hook = nil
	unchanged()
	page, count, err := d.LockerItems(cid)
	if err != nil || count != lockerPage {
		t.Fatal("rollback", count, err)
	}
	if rev, stored, err := d.Dig(cid, chart, prize); err != nil || !stored || rev != before+1 {
		t.Fatal("committed dig", rev, stored, err)
	}
	if _, _, err := d.Dig(cid, chart, prize); err != ErrRevision {
		t.Fatal("chart replay", err)
	}
	pending, total, err := d.LockerItems(cid)
	if err != nil || total != lockerPage+1 || !slices.Equal(pending, page) {
		t.Fatal("visible page", total, err)
	}
	// Public gear still observes the existing limit.
	if _, _, err := d.PickDrop(cid, FieldDrop{Tpl: prize.Tpl}); !errors.Is(err, ErrSpace) {
		t.Fatal("ground overflow", err)
	}
	first := page[0]
	if _, err := d.ClaimLocker(cid, first.Slot, first.IID, first.Rev); err != nil {
		t.Fatal("claim", err)
	}
	page, total, err = d.LockerItems(cid)
	if err != nil || total != lockerPage {
		t.Fatal("expose prize", total, err)
	}
	sword := page[len(page)-1]
	if sword.Tpl != prize.Tpl || sword.Bind != BindStarter || sword.Grade != prize.Grade || sword.Qty != 1 || sword.Dur != 1000 || sword.MaxDur != 1000 || sword.Site != (DigSite{}) {
		t.Fatal("prize", sword)
	}
}

func TestSatchelRejectsInvalidSharedStack(t *testing.T) {
	d, aid, cid, legacy := mixedBagFixture(t, 1, 1001001)
	guardStock(t, d, legacy, GemLife, 0, 1000)
	h := guardItem(t, d, legacy, GemLife, 0)
	if _, err := d.MoveVault(aid, legacy, VaultMove{BoxBag, BoxShared, h.Slot, h.IID, h.Rev}); err != nil {
		t.Fatal(err)
	}
	defer checkUnchanged(t, d, cid)()
	defer checkUnchanged(t, d, legacy)()
	if _, err := d.MoveVault(aid, cid, VaultMove{BoxShared, BoxBag, 0, h.IID, h.Rev + 1}); err != ErrRange {
		t.Fatal("bad legacy stack crossed into the new layout", err)
	}
}

func TestSatchelSwapBothAnchors(t *testing.T) {
	d, _, cid, legacy := mixedBagFixture(t, 1, 1001001)
	if _, err := d.GiveDrop(cid, 1021030, 0, 4, 5); err != nil {
		t.Fatal(err)
	}
	guardStock(t, d, cid, 2100001, BindStarter, 38)
	a := guardItem(t, d, cid, 1021030, 0)
	b := guardItem(t, d, cid, 2100001, BindStarter)
	if a.Slot != 0 || b.Slot != 2 {
		t.Fatal("fixture", a, b)
	}
	move := satchelMove(t, d, cid, b, 1, BoxBag, a.Slot)
	before := checkUnchanged(t, d, cid)
	if _, err := d.MoveItem(cid, move); err != ErrSpace {
		t.Fatal("implicit swap", err)
	}
	move.TargetIID, move.TargetRevision = a.IID, a.Rev
	for _, change := range []func(*ItemMove){
		func(m *ItemMove) { m.TargetIID = 0 }, func(m *ItemMove) { m.TargetRevision = 0 },
		func(m *ItemMove) { m.TargetIID = b.IID }, func(m *ItemMove) { m.TargetRevision++ },
		func(m *ItemMove) { m.Target = 1 }, func(m *ItemMove) { m.Target = 3 },
		func(m *ItemMove) { m.Slot++ }, func(m *ItemMove) { m.Revision++ },
		func(m *ItemMove) { m.CharRev++ }, func(m *ItemMove) { m.BagRev++ },
	} {
		bad := move
		change(&bad)
		if rev, err := d.MoveItem(cid, bad); err != ErrRevision || rev != 0 {
			t.Fatal("stale", bad, rev, err)
		}
	}
	stop := errors.New("before swap commit")
	d.Hook = func() error { return stop }
	if rev, err := d.MoveItem(cid, move); err != stop || rev != 0 {
		t.Fatal("commit failure", rev, err)
	}
	d.Hook = nil
	before()
	if rev, err := d.MoveItem(cid, move); err != nil || rev != move.BagRev+1 {
		t.Fatal("swap", rev, err)
	}
	a.Slot, b.Slot = b.Slot, a.Slot
	a.Rev++
	b.Rev++
	if got := guardItem(t, d, cid, a.Tpl, a.Bind); got != a {
		t.Fatal("weapon", got, a)
	}
	if got := guardItem(t, d, cid, b.Tpl, b.Bind); got != b {
		t.Fatal("bound stack", got, b)
	}
	if _, err := d.MoveItem(cid, move); err != ErrRevision {
		t.Fatal("replayed", err)
	}
	// Legacy verb 1 still swaps two occupied slots with no target token.
	guardStock(t, d, legacy, 2100001, 0, 2)
	guardStock(t, d, legacy, 2100011, 0, 3)
	if _, err := d.MoveItem(legacy, ItemMove{Verb: 1, From: BoxBag, Slot: 0, To: BoxBag, Target: 1}); err != nil {
		t.Fatal(err)
	}
	if got := guardItem(t, d, legacy, 2100001, 0); got.Slot != 1 || got.Qty != 2 {
		t.Fatal("legacy bag", got)
	}
}

func TestSatchelMoveRevisionAndBind(t *testing.T) {
	d, _, cid, _ := mixedBagFixture(t, 3, 1002001)
	if _, err := d.GiveDrop(cid, SpineBow, 0, 1, 0); err != nil {
		t.Fatal(err)
	}
	bow := guardItem(t, d, cid, SpineBow, 0)
	equip := satchelMove(t, d, cid, bow, 2, BoxEquip, 1)
	unchanged := checkUnchanged(t, d, cid)
	for _, field := range []string{"char", "bag", "item", "legacy"} {
		bad := equip
		switch field {
		case "char":
			bad.CharRev++
		case "bag":
			bad.BagRev++
		case "item":
			bad.Revision++
		case "legacy":
			bad.IID, bad.Revision = 0, 0
		}
		if _, err := d.MoveItem(cid, bad); err != ErrRevision {
			t.Fatal("accepted stale move", field, err)
		}
	}
	stop := errors.New("rollback before bind")
	d.Hook = func() error { return stop }
	if rev, err := d.MoveItem(cid, equip); !errors.Is(err, stop) || rev != 0 {
		t.Fatal("bind rollback", rev, err)
	}
	d.Hook = nil
	unchanged()
	if rev, err := d.MoveItem(cid, equip); err != nil || rev != equip.BagRev+1 {
		t.Fatal("expected one bag version", err, rev)
	}
	if _, err := d.MoveItem(cid, equip); err != ErrRevision {
		t.Fatal("replay", err)
	}
	now := guardItem(t, d, cid, SpineBow, BindStarter)
	old := guardItem(t, d, cid, 1002001, BindStarter)
	if now.IID != bow.IID || now.Rev != bow.Rev+1 || now.Container != BoxEquip || old.Container != BoxBag || old.Slot != 0 {
		t.Fatal("swap and bind", now, old)
	}
	take := satchelMove(t, d, cid, now, 3, BoxBag, 0)
	if _, err := d.MoveItem(cid, take); err != ErrSpace {
		t.Fatal("explicit zero is occupied", err)
	}
	take.Target = satchel.Auto
	if _, err := d.MoveItem(cid, take); err != nil {
		t.Fatal("auto unequip", err)
	}
	now = guardItem(t, d, cid, SpineBow, BindStarter)
	if now.Slot != 2 {
		t.Fatal("automatic placement ignored width", now)
	}
	move := satchelMove(t, d, cid, now, 1, BoxBag, 1)
	if _, err := d.MoveItem(cid, move); err != ErrSpace {
		t.Fatal("covered non-anchor accepted", err)
	}
	move.Target = 3
	if _, err := d.MoveItem(cid, move); err != nil {
		t.Fatal("move across own cells", err)
	}
	if _, err := d.MoveItem(cid, satchelMove(t, d, cid, old, 1, BoxBag, 5)); err != nil {
		t.Fatal("vacate zero", err)
	}
	now = guardItem(t, d, cid, SpineBow, BindStarter)
	if _, err := d.MoveItem(cid, satchelMove(t, d, cid, now, 1, BoxBag, 0)); err != nil {
		t.Fatal("explicit first anchor", err)
	}
}

func TestSatchelShopSpillRollback(t *testing.T) {
	d, _, cid, _ := mixedBagFixture(t, 1, 1001001)
	_, wallet, err := d.GrantCoin(cid, 5000)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 9 {
		if _, err := d.GiveDrop(cid, 1021001+i, 0, 1, 0); err != nil {
			t.Fatal(err)
		}
	}
	_, wallet, _, err = d.Buy(cid, wallet, 1, 2100001, 98)
	if err != nil {
		t.Fatal(err)
	}
	fillRings(t, d, cid, 7)
	defer checkUnchanged(t, d, cid)()
	if _, _, _, err := d.Buy(cid, wallet, 1, 2100001, 2); err != ErrSpace {
		t.Fatal("partial stack accepted", err)
	}
	h := guardItem(t, d, cid, 2100001, 0)
	if h.Slot != 48 || h.Qty != 98 {
		t.Fatal("partial fill survived rollback", h)
	}
}

func TestSatchelNovenUnbound(t *testing.T) {
	d, aid, _, _ := mixedBagFixture(t, 1, 1001001)
	op := []byte("preset-hero-0001")
	p := Person{Name: "Hero", Satchel: true, Track: contract.TrackHero, Look: 16, Sex: 2, Job: 90, Level: 1, MapKey: "royalia"}
	r, err := d.CreatePerson(aid, op, op, p, 1090001, 1)
	if err != nil {
		t.Fatal(err)
	}
	items, err := d.Holdings(r.CID)
	if err != nil || len(items) != 3 {
		t.Fatal(items, err)
	}
	for _, h := range items {
		if _, err := d.MoveItem(r.CID, satchelMove(t, d, r.CID, h, 3, BoxBag, satchel.Auto)); err != nil {
			t.Fatal(err)
		}
		rows, err := d.Holdings(r.CID)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(rows, func(now Holding) bool { return now.IID == h.IID })
		if i < 0 || rows[i].Container != BoxBag || rows[i].Bind != 0 || !storable(h.Tpl, h.Bind, h.Grade, false) || !storable(h.Tpl, h.Bind, h.Grade, true) {
			t.Fatal(rows)
		}
		m := satchelMove(t, d, r.CID, rows[i], 2, BoxEquip, h.Slot)
		m.Wearer = &Wearer{Job: 90, Sex: 2, Level: 1}
		if _, err := d.MoveItem(r.CID, m); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSatchelConversionIsAtomic(t *testing.T) {
	for _, count := range []int{0, 3, 10, 11} {
		d, _, _, old := mixedBagFixture(t, 1, 1001001)
		for i := 0; i < count; i++ {
			if _, err := d.GiveDrop(old, 1021001+i, 0, 1, 0); err != nil {
				t.Fatal(err)
			}
		}
		move := satchelMove(t, d, old, Holding{Container: BoxBag}, 21, BoxBag, 0)
		before, _ := d.Holdings(old)
		stale := move
		stale.BagRev++
		if _, err := d.MoveItem(old, stale); !errors.Is(err, ErrRevision) {
			t.Fatal("stale", err)
		}
		rev, err := d.MoveItem(old, move)
		p, _ := d.Person(old)
		after, _ := d.Holdings(old)
		if count > 10 {
			if !errors.Is(err, ErrSpace) || p.Satchel || !slices.Equal(before, after) {
				t.Fatal("overflow must preserve all items", err)
			}
			continue
		}
		if err != nil || !p.Satchel || rev != move.BagRev+1 || len(before) != len(after) {
			t.Fatal(count, err, p.Satchel, rev, move.BagRev)
		}
		for _, item := range before {
			found := false
			for _, changed := range after {
				if changed.IID == item.IID {
					changed.Rev, changed.Slot = item.Rev, item.Slot
					if changed != item {
						t.Fatal("item changed", changed, item)
					}
					found = true
				}
			}
			if !found {
				t.Fatal(item.IID)
			}
		}
		if _, err = d.MoveItem(old, move); !errors.Is(err, ErrRevision) {
			t.Fatal("duplicate", err)
		}
	}
}
