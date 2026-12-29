package nxstore

import (
	"errors"
	"testing"
)

func TestTreasureAtomicPayout(t *testing.T) {
	root := t.TempDir()
	if err := Init(root, "next"); err != nil {
		t.Fatal(err)
	}
	db, err := Open(root, "next")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { db.Close() }()
	account, err := db.Register("finder", HashPass("temporary"))
	if err != nil {
		t.Fatal(err)
	}
	op := make([]byte, 16)
	who, err := db.CreatePerson(account.AID, op, op, Person{Name: "Delver", Track: 1, Look: 1, Sex: 1, Job: 1, Level: 1, MapKey: "royalia"}, 1001001, 1)
	if err != nil {
		t.Fatal(err)
	}
	id := who.CID
	sites := ChartSites{StoneX: 19, StoneY: 32, ChestX: 10, ChestY: 45}
	if _, _, err := db.ApplyTreasure(-1, 0, TreasureTake, 1, sites); !errors.Is(err, ErrMissing) {
		t.Fatal("unknown character", err)
	}
	// Characters created before the feature have no quest row.
	if _, err = db.sql.Exec("DROP TABLE treasure_chart"); err != nil {
		t.Fatal(err)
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
	reopen()
	check := func(want Treasure, gems int) {
		t.Helper()
		got, err := db.LoadTreasure(id)
		if err != nil || got != want {
			t.Fatalf("got %+v, want %+v (%v)", got, want, err)
		}
		var qty int
		if err := db.sql.QueryRow("SELECT COALESCE(SUM(qty),0) FROM holding WHERE cid=? AND container=? AND tpl=? AND bind=?", id, BoxBag, GemSoul, BindStarter).Scan(&qty); err != nil || qty != gems {
			t.Fatal("gem count", qty, gems, err)
		}
	}
	var state Treasure
	for city := byte(1); city <= 3; city++ {
		check(state, int(city-1))
		next, _, err := db.ApplyTreasure(id, state.Rev, TreasureTake, city, sites)
		if err != nil || next.Stage != 1 || next.ChartSites != sites {
			t.Fatal("take", next, err)
		}
		if _, _, err := db.ApplyTreasure(id, next.Rev, TreasureDig, city, sites); !errors.Is(err, ErrRange) {
			t.Fatal("skipped stone", err)
		}
		if _, _, err := db.ApplyTreasure(id, next.Rev, TreasureTrace, city%3+1, sites); !errors.Is(err, ErrRange) {
			t.Fatal("wrong city", err)
		}
		traced, _, err := db.ApplyTreasure(id, next.Rev, TreasureTrace, city, ChartSites{})
		if err != nil || traced.Stage != 2 || traced.ChartSites != sites {
			t.Fatal("trace", traced, err)
		}
		reopen()
		check(traced, int(city-1))
		if city == 1 {
			var count int
			if err := db.sql.QueryRow("SELECT COUNT(*) FROM holding WHERE container=? AND cid=?", BoxBag, id).Scan(&count); err != nil {
				t.Fatal(err)
			}
			for i := count; i < 47; i++ {
				if _, err := db.Give(id, 1001001); err != nil {
					t.Fatal(err)
				}
			}
			// One slot allows the gem, then the rune fails. Both must roll back.
			if _, _, err := db.ApplyTreasure(id, traced.Rev, TreasureDig, city, sites); !errors.Is(err, ErrSpace) {
				t.Fatal("one slot", err)
			}
			check(traced, 0)
			if _, err := db.sql.Exec("DELETE FROM holding WHERE cid=? AND container=? AND tpl=?", id, BoxBag, 1001001); err != nil {
				t.Fatal(err)
			}
		}
		db.Hook = func() error { return errors.New("power cut") }
		_, _, err = db.ApplyTreasure(id, traced.Rev, TreasureDig, city, sites)
		db.Hook = nil
		if err == nil {
			t.Fatal("ignored transaction failure")
		}
		check(traced, int(city-1))
		state, _, err = db.ApplyTreasure(id, traced.Rev, TreasureDig, city, sites)
		if err != nil || state.Done != (1<<city)-1 || state.Stage != 0 || state.ChartSites != (ChartSites{}) {
			t.Fatal("open", state, err)
		}
		if _, _, err := db.ApplyTreasure(id, traced.Rev, TreasureDig, city, sites); !errors.Is(err, ErrRevision) {
			t.Fatal("replay", err)
		}
		if _, _, err := db.ApplyTreasure(id, state.Rev, TreasureTake, city, sites); !errors.Is(err, ErrRange) {
			t.Fatal("repeat", err)
		}
		check(state, int(city))
		var qty int
		if err := db.sql.QueryRow("SELECT qty FROM holding WHERE cid=? AND tpl=? AND bind=?", id, TreasureRune(city), BindStarter).Scan(&qty); err != nil || qty != 1 {
			t.Fatal("rune", qty, err)
		}
	}
	reopen()
	check(state, 3)
}
