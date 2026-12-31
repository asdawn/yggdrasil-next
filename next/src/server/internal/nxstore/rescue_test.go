package nxstore

import (
	"errors"
	"testing"
)

func TestRescueDurableAward(t *testing.T) {
	root := t.TempDir()
	if err := Init(root, "next"); err != nil {
		t.Fatal(err)
	}
	db, err := Open(root, "next")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { db.Close() }()
	a, err := db.Register("rescuer", HashPass("temporary"))
	if err != nil {
		t.Fatal(err)
	}
	op := make([]byte, 16)
	who, err := db.CreatePerson(a.AID, op, op, Person{Name: "Medic", Track: 1, Look: 1, Sex: 1, Job: 1, Level: 1, MapKey: "royalia"}, 1001001, 1)
	if err != nil {
		t.Fatal(err)
	}
	id := who.CID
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
	// A kill each for two characters. The same character can finish more
	// than one guard but receives a single chart for this convoy.
	op[0] = 2
	other, err := db.CreatePerson(a.AID, op, op, Person{Name: "Helper", Track: 1, Look: 1, Sex: 1, Job: 1, Level: 1, MapKey: "royalia"}, 1001001, 2)
	if err != nil {
		t.Fatal(err)
	}
	site := DigSite{Map: "grassland", X: 23, Y: 18}
	r := RescueRound{Started: 500}
	r.Cars[0] = Convoy{Phase: RescueHome, Killers: [4]int64{id, id, other.CID, id}, Gift: site}
	db.Hook = func() error { return errors.New("power loss") }
	if err = db.SaveRescue(r); err == nil {
		t.Fatal("save should roll back")
	}
	db.Hook = nil
	if c, _, err := db.DeliverRescue(id); err != nil || c != 0 {
		t.Fatal("gift before commit", c, err)
	}
	if err = db.SaveRescue(r); err != nil {
		t.Fatal(err)
	}
	reopen()
	if got, err := db.LoadRescue(); err != nil || got != r {
		t.Fatal(got, err)
	}
	db.Hook = func() error { return errors.New("power loss") }
	if _, _, err = db.DeliverRescue(id); err == nil {
		t.Fatal("delivery should roll back")
	}
	db.Hook = nil
	if c, _, err := db.DeliverRescue(id); err != nil || c != 1 {
		t.Fatal(c, err)
	}
	if err = db.SaveRescue(r); err != nil {
		t.Fatal(err)
	}
	if c, _, err := db.DeliverRescue(id); err != nil || c != 0 {
		t.Fatal("duplicate gift", c, err)
	}
	var count int
	holdings, err := db.Holdings(id)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range holdings {
		if h.Tpl == FieldChart {
			if h.Site != site || h.Bind != BindStarter {
				t.Fatal(h)
			}
			count++
		}
	}
	if count != 1 {
		t.Fatal(count)
	}
	for {
		_, err = db.Give(other.CID, 1001001)
		if errors.Is(err, ErrSpace) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err = db.DeliverRescue(other.CID); !errors.Is(err, ErrSpace) {
		t.Fatal(err)
	}
	r.Started += 3600
	if err = db.SaveRescue(r); err != nil {
		t.Fatal(err)
	}
	reopen()
	if _, err = db.sql.Exec("DELETE FROM holding WHERE cid=? AND container=?", other.CID, BoxBag); err != nil {
		t.Fatal(err)
	}
	for _, want := range []int{1, 1, 0} {
		if c, _, err := db.DeliverRescue(other.CID); err != nil || c != want {
			t.Fatal(c, want, err)
		}
	}
}

func TestRescueHandoff(t *testing.T) {
	d, _, id, other := mixedBagFixture(t, 1, 1001001)
	r := RescueRound{Started: 500}
	r.Cars[0] = Convoy{Phase: RescueWaiting, X: 23, Y: 18, Killers: [4]int64{id, id, other, id}}
	if err := d.SaveRescue(r); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ClaimRescue(id, 499, 1, 1, 10); !errors.Is(err, ErrRevision) {
		t.Fatal(err)
	}
	d.Hook = func() error { return errors.New("rollback") }
	if _, err := d.ClaimRescue(id, 500, 1, 1, 10); err == nil {
		t.Fatal("rollback")
	}
	d.Hook = nil
	if _, err := d.ClaimRescue(id, 500, 1, 1, 10); err != nil {
		t.Fatal(err)
	}
	if got, err := d.LoadRescue(); err != nil || got.Cars[0].Phase != RescueHome {
		t.Fatal(got, err)
	}
	if err := d.SaveRescue(r); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ClaimRescue(id, 500, 1, 1, 10); !errors.Is(err, ErrRevision) {
		t.Fatal(err)
	}
	if o, err := d.RescueOffers(other, 500); err != nil || o[0].X != 23 {
		t.Fatal(o, err)
	}
	if err := d.SaveRescue(RescueRound{Started: 4100}); err != nil {
		t.Fatal(err)
	}
	if o, err := d.RescueOffers(other, 4100); err != nil || o[0].Older != 500 {
		t.Fatal(o, err)
	}
	if _, err := d.ClaimRescue(other, 500, 1, 1, 10); err != nil {
		t.Fatal(err)
	}
}
