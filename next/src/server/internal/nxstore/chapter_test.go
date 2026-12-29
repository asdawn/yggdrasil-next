package nxstore

import (
	"errors"
	"reliquia/server/internal/sim/road"
	"testing"
)

func TestBellRecovery(t *testing.T) {
	root := t.TempDir()
	if err := Init(root, "next"); err != nil {
		t.Fatal(err)
	}
	db, err := Open(root, "next")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { db.Close() }()
	a, err := db.Register("bell", HashPass("temporary"))
	if err != nil {
		t.Fatal(err)
	}
	op := make([]byte, 16)
	r, err := db.CreatePerson(a.AID, op, op, Person{Name: "bell", Track: 1, Look: 1, Sex: 1, Job: 1, Level: 1, MapKey: "royalia"}, 1001001, 1)
	if err != nil {
		t.Fatal(err)
	}
	// A PC save written before chapter data must still load.
	if _, err = db.sql.Exec("DROP TABLE bell_chapter"); err != nil {
		t.Fatal(err)
	}
	reopen := func() {
		db.Close()
		db, err = Open(root, "next")
		if err != nil {
			t.Fatal(err)
		}
	}
	reopen()
	id := r.CID
	p, err := db.ChapterAction(id, road.AcceptLetter, 0)
	if err != nil || p.Chapter.Bronze != 1 {
		t.Fatal(p, err)
	}
	if _, err = db.ChapterAction(id, road.AcceptLetter, 1); err == nil {
		t.Fatal("duplicate")
	}
	if _, err = db.ChapterAction(id, road.FileReport, 1); err == nil {
		t.Fatal("early report")
	}
	db.Hook = func() error { return errors.New("power loss") }
	if _, err = db.ChapterAction(id, road.BuyBlue, 1); err == nil {
		t.Fatal("failed transaction")
	}
	db.Hook = nil
	q, err := db.LoadRoadOutcome(id)
	if err != nil || p != q {
		t.Fatal("inventory/metal torn")
	}
	q, err = db.ChapterAction(id, road.BuyBlue, 1)
	if err != nil || q.Chapter.Bronze != 0 || q.BagRev <= p.BagRev {
		t.Fatal(q, err)
	}
	if _, err = db.ChapterAction(id, road.BuyBlue, 1); !errors.Is(err, ErrRoadConflict) {
		t.Fatal("replay", err)
	}
	for _, site := range []byte{0, 0, 1, 2} {
		q, err = db.Discover(id, site)
		if err != nil {
			t.Fatal(err)
		}
	}
	if q.Chapter.Bronze != 3 {
		t.Fatal("repeated investigation")
	}
	for _, action := range []byte{road.AskInn, road.Dig, road.Bake, road.ReturnBell, road.MendAxle, road.Deliver} {
		q, err = db.ChapterAction(id, action, int64(q.Chapter.Revision))
		if err != nil {
			t.Fatal(action, err)
		}
	}
	out := road.Outcome{Won: true, Well: road.WellState{Stage: "echo", Rescue: road.Saved}, Credit: road.Credit{Counters: 1}}
	q, err = db.CommitRoadOutcome("well", id, out)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := db.CommitRoadOutcome("well", id, out); got != q {
		t.Fatal("double bronze")
	}
	for _, action := range []byte{road.Reunion, road.FileReport} {
		q, err = db.ChapterAction(id, action, int64(q.Chapter.Revision))
		if err != nil {
			t.Fatal(action, err)
		}
	}
	reopen()
	if got, err := db.LoadRoadOutcome(id); err != nil || got != q {
		t.Fatal("restart", got, err)
	}
}
