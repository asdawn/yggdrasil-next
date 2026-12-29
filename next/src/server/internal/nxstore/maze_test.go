package nxstore

import (
	"errors"
	"testing"
)

func TestMazeAtomicDigAndExchange(t *testing.T) {
	root := t.TempDir()
	if err := Init(root, "next"); err != nil {
		t.Fatal(err)
	}
	db, err := Open(root, "next")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if db != nil {
			db.Close()
		}
	}()
	account, err := db.Register("delver", HashPass("local"))
	if err != nil {
		t.Fatal(err)
	}
	op := make([]byte, 16)
	who, err := db.CreatePerson(account.AID, op, op, Person{Name: "Delver", Track: 1, Look: 1, Sex: 1, Job: 1, Level: 1, MapKey: "royalia"}, 1001001, 1)
	if err != nil {
		t.Fatal(err)
	}
	id := who.CID
	find := func(tpl int) Holding {
		t.Helper()
		holds, err := db.Holdings(id)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range holds {
			if h.Tpl == tpl {
				return h
			}
		}
		return Holding{}
	}
	reopen := func() {
		t.Helper()
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		db, err = Open(root, "next")
		if err != nil {
			t.Fatal(err)
		}
	}
	site := DigSite{Map: "grassland", X: 36, Y: 39}
	for i := 0; i < 3; i++ {
		if _, err := db.GiveChart(id, site); err != nil {
			t.Fatal(err)
		}
	}
	reopen()
	h := find(FieldChart)
	if h.Site != site || h.Qty != 1 {
		t.Fatal(h)
	}
	bad := h
	bad.Site.X++
	payout := DigReward{Tpl: GoldCoin}
	if _, _, err = db.Dig(id, bad, payout); !errors.Is(err, ErrRevision) {
		t.Fatal("forged coordinates", err)
	}
	fault := errors.New("commit aborted")
	db.Hook = func() error { return fault }
	if _, _, err = db.Dig(id, h, payout); !errors.Is(err, fault) {
		t.Fatal(err)
	}
	db.Hook = nil
	if find(FieldChart) != h || find(GoldCoin).IID != 0 {
		t.Fatal("failed dig changed inventory")
	}
	for i := 0; i < 2; i++ {
		h = find(FieldChart)
		if _, _, err = db.Dig(id, h, payout); err != nil {
			t.Fatal(err)
		}
		if _, _, err = db.Dig(id, h, payout); !errors.Is(err, ErrRevision) {
			t.Fatal("replay", err)
		}
	}
	g := find(GoldCoin)
	if g.Qty != 2 {
		t.Fatal(g)
	}
	start, rev, err := db.Wallet(id)
	if err != nil {
		t.Fatal(err)
	}
	db.Hook = func() error { return fault }
	if _, _, _, err = db.ExchangeGold(id, g.IID, g.Rev, g.Slot); !errors.Is(err, fault) {
		t.Fatal(err)
	}
	db.Hook = nil
	if balance, v, err := db.Wallet(id); err != nil || balance != start || v != rev || find(GoldCoin) != g {
		t.Fatal("failed exchange", balance, v, err)
	}
	for i := int64(1); i <= 2; i++ {
		g = find(GoldCoin)
		balance, v, _, err := db.ExchangeGold(id, g.IID, g.Rev, g.Slot)
		if err != nil || balance != start+1000*i || v != rev+i {
			t.Fatal(balance, v, err)
		}
		if _, _, _, err = db.ExchangeGold(id, g.IID, g.Rev, g.Slot); !errors.Is(err, ErrRevision) {
			t.Fatal("stale coin", err)
		}
	}
	if find(GoldCoin).IID != 0 {
		t.Fatal("coin still in bag")
	}

	h = find(FieldChart)
	e := MazeEvent{ID: h.IID, Site: h.Site, Plan: "590", Expires: 1000}
	if _, _, err = db.Dig(id, h, DigReward{Event: e}); err != nil {
		t.Fatal(err)
	}
	if err = db.AdvanceMaze(e.ID, 0, 1); err != nil {
		t.Fatal(err)
	}
	reopen()
	e.Cleared = 1
	if rows, err := db.MazeEvents(999); err != nil || len(rows) != 1 || rows[0] != e {
		t.Fatal("lost event", rows, err)
	}
	if err = db.AdvanceMaze(e.ID, 0, 999); !errors.Is(err, ErrRevision) {
		t.Fatal("duplicate kill", err)
	}
	if err = db.AdvanceMaze(e.ID, 1, 1000); !errors.Is(err, ErrRevision) {
		t.Fatal("expired", err)
	}
	if rows, err := db.MazeEvents(1000); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
}
