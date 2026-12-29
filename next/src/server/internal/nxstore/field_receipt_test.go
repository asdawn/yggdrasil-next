package nxstore

import (
	"errors"
	"strings"
	"testing"
)

func TestDrinkLastDoseRollback(t *testing.T) {
	d, _, multi, legacy := mixedBagFixture(t, 1, 1001001)
	if _, err := d.sql.Exec(`CREATE TRIGGER broken_heal AFTER UPDATE OF hp ON roster
		WHEN OLD.hp=100 AND NEW.hp=232 BEGIN SELECT RAISE(ABORT, 'failed heal'); END`); err != nil {
		t.Fatal(err)
	}
	for _, cid := range []int64{multi, legacy} {
		if err := d.SavePlace(cid, "grassland", 24, 32, 0, 100); err != nil {
			t.Fatal(err)
		}
		guardStock(t, d, cid, 2100001, BindStarter, 1)
		h := guardItem(t, d, cid, 2100001, BindStarter)
		same := checkUnchanged(t, d, cid)
		place := FieldPlace{MapKey: "royalia", X: 48, Y: 46, Layer: 1, HP: 232}
		if _, err := d.ConsumeAt(cid, h.IID, h.Rev, place); err == nil || !strings.Contains(err.Error(), "failed heal") {
			t.Fatal("expected failed heal", err)
		}
		same()
		if hp, _, _, _, err := d.Trail(cid); err != nil || hp != 100 {
			t.Fatal("life changed", hp, err)
		}
		if p, err := d.Person(cid); err != nil || p.MapKey != "grassland" || p.X != 24 || p.Y != 32 || p.Layer != 0 {
			t.Fatal("place changed", p, err)
		}
	}
}

// Simulate lost acknowledgements. A retry after reopening the world has the
// same wallet/item revisions as the first request.
func TestShopLostReplyAfterRestart(t *testing.T) {
	dir := t.TempDir()
	if err := Init(dir, "next"); err != nil {
		t.Fatal(err)
	}
	open := func() *DB {
		db, err := Open(dir, "next")
		if err != nil {
			t.Fatal(err)
		}
		return db
	}
	db := open()
	defer func() { db.Close() }()
	a, err := db.Register("receipt", HashPass("trial"))
	if err != nil {
		t.Fatal(err)
	}
	op := make([]byte, 16)
	hero, err := db.CreatePerson(a.AID, op, op, Person{Name: "trial", Track: 1, Look: 1, Sex: 1, Job: 1, Level: 1, MapKey: "royalia"}, 1001001, 1)
	if err != nil {
		t.Fatal(err)
	}
	cid := hero.CID
	if _, err := db.sql.Exec("UPDATE wallet SET coin=500 WHERE cid=?", cid); err != nil {
		t.Fatal(err)
	}
	var weapon, version int64
	var maximum int
	if err := db.sql.QueryRow("SELECT iid,max_dur FROM holding WHERE cid=? AND tpl=1001001", cid).Scan(&weapon, &maximum); err != nil || maximum < 2 {
		t.Fatal(err, maximum)
	}
	if err := db.SetDur(weapon, maximum-1); err != nil {
		t.Fatal(err)
	}
	if err := db.sql.QueryRow("SELECT rev FROM holding WHERE iid=?", weapon).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := db.Buy(cid, 1, 40, 2000001, 2); err != nil {
		t.Fatal(err)
	}
	var pot, potRev int64
	if err := db.sql.QueryRow("SELECT iid,rev FROM holding WHERE cid=? AND tpl=2000001 AND bind=0", cid).Scan(&pot, &potRev); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Consume(cid, pot, potRev); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("interrupted repair")
	db.Hook = func() error { return failure }
	if _, _, err := db.Mend(cid, 2, weapon, version, 15); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	db.Close()
	db = open()
	if coin, rev, err := db.Mend(cid, 2, weapon, version, 15); err != nil || coin != 445 || rev != 3 {
		t.Fatal(coin, rev, err)
	}
	db.Close()
	db = open()
	if _, _, _, err := db.Buy(cid, 1, 40, 2000001, 2); err != ErrRevision {
		t.Fatal(err)
	}
	if _, err := db.Consume(cid, pot, potRev); err != ErrRevision {
		t.Fatal(err)
	}
	if _, _, err := db.Mend(cid, 2, weapon, version, 15); err != ErrRevision {
		t.Fatal(err)
	}
	if coin, rev, err := db.Wallet(cid); err != nil || coin != 445 || rev != 3 {
		t.Fatal(coin, rev, err)
	}
	var ok bool
	if err := db.sql.QueryRow(`SELECT (SELECT qty FROM holding WHERE iid=?)=1 AND (SELECT dur=max_dur FROM holding WHERE iid=?)`, pot, weapon).Scan(&ok); err != nil || !ok {
		t.Fatal(err, ok)
	}
}
