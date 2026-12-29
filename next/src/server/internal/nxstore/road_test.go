package nxstore

import (
	"errors"
	"testing"

	"reliquia/server/internal/sim/road"
)

func TestRoadOutcomeOnce(t *testing.T) {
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
	cid, other := makeHero("lion"), makeHero("wolf")
	win := road.Outcome{Won: true, Cart: 2}
	db.Hook = func() error { return errors.New("commit failed") }
	if _, err := db.CommitRoadOutcome("expedition", cid, win); err == nil {
		t.Fatal("failed commit was accepted")
	}
	db.Hook = nil
	if got, err := db.LoadRoadOutcome(cid); err != nil || got.Flags != 0 {
		t.Fatal("partial rollback", got, err)
	}
	if _, err := db.ChooseRoadTool(cid, 1); !errors.Is(err, ErrMissing) {
		t.Fatal("ineligible", err)
	}
	for i := 0; i < 2; i++ {
		p, err := db.CommitRoadOutcome("expedition", cid, win)
		if err != nil || p.Flags != road.Campfire {
			t.Fatal(p, err)
		}
	}
	both := road.Outcome{Won: true, Cart: 2, Breaks: 1}
	if _, err := db.CommitRoadOutcome("expedition", cid, both); err == nil {
		t.Fatal("changed replay accepted")
	}
	if _, err := db.CommitRoadOutcome("again", cid, both); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ChooseRoadTool(other, 2); !errors.Is(err, ErrMissing) {
		t.Fatal("bystander", err)
	}
	well := road.Outcome{Won: true, Well: road.WellState{Stage: "echo", Rescue: road.Saved, Open: true}}
	if got, err := db.CommitRoadOutcome("well", other, well); err != nil || got.Flags != road.WellCleared|road.Driver|road.SideDoor {
		t.Fatal(got, err)
	}
	if _, err := db.ChooseRoadTool(other, 2); !errors.Is(err, ErrMissing) {
		t.Fatal("well granted road tools", err)
	}
	ch := make(chan error, 2)
	for _, id := range []byte{1, 2} {
		go func() { _, err := db.ChooseRoadTool(cid, id); ch <- err }()
	}
	a, b := <-ch, <-ch
	if (a == nil) == (b == nil) {
		t.Fatal("competing choices", a, b)
	}
	p, err := db.LoadRoadOutcome(cid)
	if err != nil || p.Tool == 0 || p.Flags != 3 || !p.Equipped {
		t.Fatal(p, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = open()
	if got, err := db.CommitRoadOutcome("well", other, well); err != nil || got.Flags != 28 {
		t.Fatal("well restart", got, err)
	}
	well.Well.Open = false
	if _, err := db.CommitRoadOutcome("well", other, well); !errors.Is(err, ErrRoadConflict) {
		t.Fatal("well replay", err)
	}
	if got, err := db.CommitRoadOutcome("again", cid, both); err != nil || got != p {
		t.Fatal("restart", got, err)
	}
	if got, err := db.ChooseRoadTool(cid, p.Tool); err != nil || got != p {
		t.Fatal("lost reply", got, err)
	}
	if got, err := db.SetRoadTool(cid, false); err != nil || got.Equipped || got.Tool != p.Tool {
		t.Fatal("unequip", got, err)
	}
	if got, err := db.ChooseRoadTool(cid, p.Tool); err != nil || got.Equipped {
		t.Fatal("replay changed equipment", got, err)
	}
	if _, _, err = db.ClaimWellBook(other, 2200014); !errors.Is(err, ErrMissing) {
		t.Fatal("no third book", err)
	}
	if err = db.SaveTrail(other, 0, 0, 5); err != nil {
		t.Fatal(err)
	}
	db.Hook = func() error { return errors.New("fail") }
	if _, _, err = db.ClaimWellBook(other, 2200014); err == nil {
		t.Fatal("failed book commit accepted")
	}
	db.Hook = nil
	if _, _, err = db.ClaimWellBook(other, 2200014); err != nil {
		t.Fatal(err)
	}
	if _, _, err = db.ClaimWellBook(other, 2200014); !errors.Is(err, ErrMissing) {
		t.Fatal("repeat claim", err)
	}
	var count int
	if err = db.sql.QueryRow("SELECT COUNT(*) FROM holding WHERE cid=? AND tpl=2200014", other).Scan(&count); err != nil || count != 1 {
		t.Fatal("books", count, err)
	}

	if err := db.sql.QueryRow("SELECT COUNT(*) FROM road_runs").Scan(&count); err != nil || count != 2 {
		t.Fatal(count, err)
	}
}

func TestWaterworksReceipt(t *testing.T) {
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

	cid := makeHero("river")
	win := road.Outcome{Won: true, Credit: road.Credit{Objectives: 1}, Well: road.WellState{Stage: "echo", Rescue: road.Saved}}
	for _, v := range []road.Vault{{Layout: 3, Plates: 1, Elapsed: 10}, {Layout: 1, Elapsed: 10}, {Layout: 2, Plates: 3}} {
		win.Vault = v
		if _, err := db.CommitRoadOutcome("water", cid, win); !errors.Is(err, ErrRange) {
			t.Fatal("bad route", err)
		}
	}
	win.Vault = road.Vault{Layout: 2, Plates: 3, Elapsed: 870}
	for i := 0; i < 2; i++ {
		a, err := db.CommitRoadOutcome("water", cid, win)
		if err != nil || a.Chapter.Best != 870 || a.Chapter.Bronze != 3 || a.Chapter.Vaults != 1 {
			t.Fatal(a, err)
		}
	}
	win.Vault.Plates = 1
	win.Vault.Elapsed = 890
	if _, err := db.CommitRoadOutcome("water", cid, win); !errors.Is(err, ErrRoadConflict) {
		t.Fatal("stale", err)
	}
	a, err := db.CommitRoadOutcome("other", cid, win)
	if err != nil || a.Chapter.Best != 870 || a.Chapter.Bronze != 5 || a.Chapter.Vaults != 2 {
		t.Fatal(a, err)
	}
}
