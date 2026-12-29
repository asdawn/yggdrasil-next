package nxstore

import (
	"errors"
	"testing"
	"time"

	"reliquia/server/internal/sim/road"
)

func TestSatchelExpeditionSupplies(t *testing.T) {
	db, _, _, legacy := mixedBagFixture(t, 1, 1001001)
	acc, err := db.Register("fieldkit", HashPass("temporary"))
	if err != nil {
		t.Fatal(err)
	}
	op := []byte("starter-exped-01")
	who, err := db.CreatePerson(acc.AID, op, op, Person{Name: "fieldkit", Satchel: true, Track: 1, Look: 1, Job: 1, Sex: 1, Level: 1, MapKey: "royalia"}, 1001001, 1)
	if err != nil {
		t.Fatal(err)
	}
	cid := who.CID
	rev, ok, err := db.ClaimStarterSupplies(cid)
	if !ok || err != nil {
		t.Fatal(ok, err)
	}
	red := guardItem(t, db, cid, supplies, BindStarter)
	blue := guardItem(t, db, cid, 2100011, BindStarter)
	guardStock(t, db, legacy, supplies, BindStarter, 5)
	fillRings(t, db, legacy, 47)
	team := road.State{Done: true, Cart: 2, Players: []road.Actor{
		{ID: int(cid), Credit: road.Credit{Damage: 240}},
		{ID: int(legacy), Credit: road.Credit{Counters: 1}},
	}}
	assertItem := func(want Holding) {
		t.Helper()
		if h := guardItem(t, db, cid, want.Tpl, BindStarter); h != want {
			t.Fatalf("stack %+v want %+v", h, want)
		}
	}
	fail := errors.New("precommit")
	db.Hook = func() error { return fail }
	if _, err := db.CommitExpedition("satchel-1", team); !errors.Is(err, fail) {
		t.Fatal(err)
	}
	db.Hook = nil
	assertItem(red)
	for range 2 {
		out, err := db.CommitExpedition("satchel-1", team)
		if err != nil || out[int(cid)].BagRev != rev+1 || out[int(cid)].Pending != 0 || out[int(legacy)].Pending != 1 {
			t.Fatal("mixed award", out, err)
		}
	}
	red.Rev++
	red.Qty++
	assertItem(red)
	fillRings(t, db, cid, 38)
	before, err := db.BagRev(cid)
	if err != nil {
		t.Fatal(err)
	}
	out, err := db.CommitExpedition("satchel-2", team)
	p := out[int(cid)]
	if err != nil || p.Pending != 0 || p.BagRev != before+1 || out[int(legacy)].Pending != 2 {
		t.Fatal("full satchel", out, err)
	}
	red.Rev++
	red.Qty++
	assertItem(red)
	for _, action := range []byte{road.BuyRed, road.BuyBlue} {
		prior := int64(p.Chapter.Revision)
		next, err := db.ChapterAction(cid, action, prior)
		if err != nil || next.BagRev != p.BagRev+1 || next.Chapter.Bronze+1 != p.Chapter.Bronze {
			t.Fatal("chapter shop", p, next, err)
		}
		if _, err := db.ChapterAction(cid, action, prior); !errors.Is(err, ErrRoadConflict) {
			t.Fatal("replay", err)
		}
		p = next
	}
	red.Rev++
	red.Qty++
	blue.Rev++
	blue.Qty++
	assertItem(red)
	assertItem(blue)
}

func TestSatchelExpeditionPendingClaim(t *testing.T) {
	db, _, cid, _ := mixedBagFixture(t, 1, 1001001)
	guardStock(t, db, cid, supplies, 0, 1)
	unbound := guardItem(t, db, cid, supplies, 0)
	guardStock(t, db, cid, supplies, BindStarter, shopStack)
	h := guardItem(t, db, cid, supplies, BindStarter)
	fillRings(t, db, cid, 38)
	win := road.State{Done: true, Cart: 2, Players: []road.Actor{{ID: int(cid), Credit: road.Credit{Damage: 240}}}}
	out, err := db.CommitExpedition("pending", win)
	p := out[int(cid)]
	if err != nil || p.Pending != 1 {
		t.Fatal("expected pending", p, err)
	}
	if _, err := db.ClaimSupplies(cid, p.BagRev); !errors.Is(err, ErrSpace) {
		t.Fatal("merged into wrong stack", err)
	}
	rev, err := db.Consume(cid, h.IID, h.Rev)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ClaimSupplies(cid, p.BagRev); !errors.Is(err, ErrRoadConflict) {
		t.Fatal("stale", err)
	}
	fail := errors.New("interruption")
	db.Hook = func() error { return fail }
	if _, err := db.ClaimSupplies(cid, rev); !errors.Is(err, fail) {
		t.Fatal("failed delivery", err)
	}
	db.Hook = nil
	if after, err := db.LoadRoadOutcome(cid); err != nil || after.Pending != 1 || after.BagRev != rev {
		t.Fatal("lost receipt", after, err)
	}
	if got := guardItem(t, db, cid, supplies, BindStarter); got.Qty != shopStack-1 || got.Rev != h.Rev+1 {
		t.Fatal("partial grant", got)
	}
	got, err := db.ClaimSupplies(cid, rev)
	if err != nil || got.Pending != 0 || got.BagRev != rev+1 {
		t.Fatal(got, err)
	}
	if _, err := db.ClaimSupplies(cid, rev); !errors.Is(err, ErrRoadConflict) {
		t.Fatal("replay", err)
	}
	if _, err := db.CommitExpedition("pending", win); err != nil {
		t.Fatal("replayed award", err)
	}
	h.Rev += 2
	if guardItem(t, db, cid, supplies, BindStarter) != h || guardItem(t, db, cid, supplies, 0) != unbound {
		t.Fatal("stack identity changed")
	}
}

func TestSatchelExpeditionDoseBoundaries(t *testing.T) {
	db, _, cid, _ := mixedBagFixture(t, 1, 1001001)
	guardStock(t, db, cid, supplies, BindStarter, shopStack)
	full := guardItem(t, db, cid, supplies, BindStarter)
	guardStock(t, db, cid, 2100011, BindStarter, 1)
	if _, err := db.sql.Exec("UPDATE holding SET rune1=2000031 WHERE cid=? AND tpl=2100011", cid); err != nil {
		t.Fatal(err)
	}
	special := guardItem(t, db, cid, 2100011, BindStarter)
	fillRings(t, db, cid, 37)
	win := road.State{Done: true, Cart: 2, Players: []road.Actor{{ID: int(cid), Credit: road.Credit{Damage: 240}}}}
	out, err := db.CommitExpedition("cap", win)
	p := out[int(cid)]
	if err != nil || p.Pending != 0 || p.Chapter.Bronze != 1 {
		t.Fatal(p, err)
	}
	items, err := db.Holdings(cid)
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, h := range items {
		if h.IID == full.IID {
			if h != full {
				t.Fatal("overfilled stack", h)
			}
			found++
		} else if h.Tpl == supplies {
			if h.Qty != 1 || h.Bind != BindStarter || h.Container != BoxBag || h.Slot != 39 {
				t.Fatal("new stack", h)
			}
			found++
		}
	}
	if found != 2 {
		t.Fatal("missing stack", found)
	}
	if _, err := db.ChapterAction(cid, road.BuyBlue, int64(p.Chapter.Revision)); !errors.Is(err, ErrSpace) {
		t.Fatal("merged into special item", err)
	}
	if after, err := db.LoadRoadOutcome(cid); err != nil || after != p || guardItem(t, db, cid, 2100011, BindStarter) != special {
		t.Fatal("debited failed order", after, err)
	}
}

func TestExpeditionRecovery(t *testing.T) {
	root := t.TempDir()
	if err := Init(root, "next"); err != nil {
		t.Fatal(err)
	}
	open := func() *DB {
		db, err := Open(root, "next")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		return db
	}
	db := open()
	makeHero := func(name string) int64 {
		a, err := db.Register(name, HashPass("test"))
		if err != nil {
			t.Fatal(err)
		}
		op := make([]byte, 16)
		r, err := db.CreatePerson(a.AID, op, op, Person{Name: name, Track: 1, Look: 1, Sex: 1, Job: 1, Level: 1, MapKey: "royalia"}, 1001001, 1)
		if err != nil {
			t.Fatal(err)
		}
		return r.CID
	}
	a, b, idle := makeHero("hero"), makeHero("rescuer"), makeHero("idle")
	for i := 0; i < 49; i++ {
		if _, err := db.Give(b, supplies); errors.Is(err, ErrSpace) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
	}
	read := func(id int64) road.Progress {
		p, err := db.LoadRoadOutcome(id)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	v := road.State{Done: true, Cart: 2, Breaks: 1, Players: []road.Actor{
		{ID: int(a), Credit: road.Credit{Damage: 240}},
		{ID: int(b), HP: 0, Credit: road.Credit{Counters: 1}},
		{ID: int(idle)},
	}}
	start := read(a)
	fail := func() error { return errors.New("power loss") }
	db.Hook = fail
	if _, err := db.CommitExpedition("team", v); err == nil {
		t.Fatal("commit survived fault")
	}
	db.Hook = nil
	if read(a) != start || read(b).Pending != 0 || read(idle).SharedUntil != 0 {
		t.Fatal("partial transaction")
	}
	if _, err := db.CommitExpedition("team", v); err != nil {
		t.Fatal(err)
	}
	win, full, away := read(a), read(b), read(idle)
	if win.Owned != 7 || win.Pending != 0 || win.BagRev != start.BagRev+1 || full.Pending != 1 || full.Owned != 7 || away.Flags != 0 || away.Owned != 0 || away.Pending != 0 || away.SharedUntil <= time.Now().Unix() {
		t.Fatal(win, full, away)
	}
	if _, err := db.EquipRelic(idle, 1); !errors.Is(err, ErrMissing) {
		t.Fatal("free gear")
	}
	if _, err := db.EquipRelic(b, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ClaimSupplies(b, full.BagRev); !errors.Is(err, ErrSpace) {
		t.Fatal("full claim", err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = open()
	if _, err := db.CommitExpedition("team", v); err != nil {
		t.Fatal(err)
	}
	if read(a) != win || read(b).Pending != 1 || read(b).Relic != 2 || read(idle) != away {
		t.Fatal("replay changed state")
	}
	items, err := db.Holdings(b)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range items {
		if h.Container == BoxBag && h.Tpl == supplies {
			if _, err := db.Consume(b, h.IID, h.Rev); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	rev := read(b).BagRev
	db.Hook = fail
	if _, err := db.ClaimSupplies(b, rev); err == nil {
		t.Fatal("failed claim")
	}
	db.Hook = nil
	if p := read(b); p.Pending != 1 || p.BagRev != rev {
		t.Fatal(p)
	}
	ch := make(chan error, 2)
	for range 2 {
		go func() { _, err := db.ClaimSupplies(b, rev); ch <- err }()
	}
	first, second := <-ch, <-ch
	if (first == nil) == (second == nil) || !errors.Is(errors.Join(first, second), ErrRoadConflict) {
		t.Fatal(first, second)
	}
	if p := read(b); p.Pending != 0 || p.BagRev != rev+1 {
		t.Fatal(p)
	}
	if _, err := db.CommitExpedition("team", v); err != nil || read(b).Pending != 0 {
		t.Fatal("recredited", err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = open()
	if p := read(b); p.Pending != 0 || p.BagRev != rev+1 || p.Relic != 2 {
		t.Fatal("restart", p)
	}
}
