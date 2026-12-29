package nxstore

import (
	"errors"
	"testing"
)

func TestFullMaterialStackAndLockerClaim(t *testing.T) {
	root := t.TempDir()
	if err := Init(root, "next"); err != nil {
		t.Fatal(err)
	}
	db, err := Open(root, "next")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	account, err := db.Register("pattern", HashPass("local"))
	if err != nil {
		t.Fatal(err)
	}
	op := make([]byte, 16)
	op[0] = 11
	who, err := db.CreatePerson(account.AID, op, op, Person{Name: "Pattern", Track: 1, Look: 1, Sex: 1, Job: 1, Level: 1, MapKey: "royalia"}, 1001001, 1)
	if err != nil {
		t.Fatal(err)
	}
	cid := who.CID
	drop := FieldDrop{Tpl: 2000011, Bind: BindStarter}
	if _, err := db.GiveDrop(cid, drop.Tpl, drop.Bind, 0, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := db.sql.Exec("UPDATE holding SET qty=998 WHERE cid=? AND tpl=?", cid, drop.Tpl); err != nil {
		t.Fatal(err)
	}
	for i := 1; i < 48; i++ {
		if _, err := db.GiveDrop(cid, 1001002, 0, 1, 0); err != nil {
			t.Fatal(err)
		}
	}
	for _, wantStored := range []bool{false, true} {
		if _, stored, err := db.PickDrop(cid, drop); err != nil || stored != wantStored {
			t.Fatal("material overflow", stored, err)
		}
	}
	rows, count, err := db.LockerItems(cid)
	if err != nil || count != 1 || rows[0].Tpl != drop.Tpl || rows[0].Bind != drop.Bind {
		t.Fatal("overflow item", rows, count, err)
	}
	claim := func() error {
		_, err := db.ClaimLocker(cid, rows[0].Slot, rows[0].IID, rows[0].Rev)
		return err
	}
	if err := claim(); err != ErrSpace {
		t.Fatal("claim into full stack", err)
	}
	var id, rev int64
	if err := db.sql.QueryRow("SELECT iid, rev FROM holding WHERE cid=? AND container=? AND tpl=? AND qty=999", cid, BoxBag, drop.Tpl).Scan(&id, &rev); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Consume(cid, id, rev); err != nil {
		t.Fatal(err)
	}
	if err := claim(); err != nil {
		t.Fatal(err)
	}
	if err := claim(); err != ErrMissing {
		t.Fatal("duplicate material", err)
	}
	var qty int
	if err := db.sql.QueryRow("SELECT qty FROM holding WHERE iid=? AND rev=?", id, rev+2).Scan(&qty); err != nil || qty != 999 {
		t.Fatal("claim lost material", qty, err)
	}
}

func TestFieldLockerRecovery(t *testing.T) {
	root := t.TempDir()
	if err := Init(root, "next"); err != nil {
		t.Fatal(err)
	}
	db, err := Open(root, "next")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { db.Close() }()
	restart := func() {
		t.Helper()
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		next, err := Open(root, "next")
		if err != nil {
			t.Fatal(err)
		}
		db = next
	}
	account, err := db.Register("locker", HashPass("local"))
	if err != nil {
		t.Fatal(err)
	}
	person := func(name string) int64 {
		t.Helper()
		op := make([]byte, 16)
		copy(op, name)
		who, err := db.CreatePerson(account.AID, op, op, Person{Name: name, Track: 1, Look: 1, Sex: 1, Job: 1, Level: 1, MapKey: "royalia"}, 1001001, 1)
		if err != nil {
			t.Fatal(err)
		}
		return who.CID
	}
	id, other := person("Keeper"), person("Sibling")
	list := func(count int) []Holding {
		t.Helper()
		rows, total, err := db.LockerItems(id)
		if err != nil || len(rows) != min(count, 48) || total != count {
			t.Fatalf("locker: got %d of %d, want %d, err %v", len(rows), total, count, err)
		}
		return rows
	}
	pick := func(drop FieldDrop, overflow bool) {
		t.Helper()
		before, err := db.BagRev(id)
		if err != nil {
			t.Fatal(err)
		}
		after, stored, err := db.PickDrop(id, drop)
		if err != nil || after != before+1 || stored != overflow {
			t.Fatalf("pickup %+v: rev %d -> %d stored %t err %v", drop, before, after, stored, err)
		}
	}
	potion := FieldDrop{Tpl: 2100001, Bind: BindStarter}
	for i := 0; i < 99; i++ {
		pick(potion, false)
	}
	for i := 1; i < 48; i++ {
		pick(FieldDrop{Tpl: 1001002}, false)
	}
	holds, err := db.Holdings(id)
	if err != nil {
		t.Fatal(err)
	}
	var stack, spare Holding
	for _, h := range holds {
		if h.Tpl == potion.Tpl && h.Qty == 99 {
			stack = h
		}
		if h.Tpl == 1001002 {
			spare = h
		}
	}
	gear := FieldDrop{Tpl: 1021040, Grade: 6, Plus: 13}
	fail := errors.New("simulated write failure")
	db.Hook = func() error { return fail }
	if _, _, err := db.PickDrop(id, gear); !errors.Is(err, fail) {
		t.Fatal(err)
	}
	db.Hook = nil
	list(0)
	pick(gear, true)
	pick(potion, true)
	pick(FieldDrop{Tpl: FieldChart, Bind: BindStarter, Site: DigSite{"grassland", 233, 51}}, true)
	before := list(3)
	restart()
	rows := list(3)
	for i, h := range rows {
		if h != before[i] || h.Container != BoxLocker || h.Slot <= 0 || h.Rev != 1 {
			t.Fatal(h)
		}
	}
	h := rows[0]
	if h.Tpl != gear.Tpl || h.Grade != gear.Grade || h.Plus != gear.Plus || h.Dur != 1000 || h.MaxDur != 1000 {
		t.Fatal(h)
	}
	if _, err := db.ClaimLocker(other, h.Slot, h.IID, h.Rev); !errors.Is(err, ErrMissing) {
		t.Fatal("other character", err)
	}
	if _, err := db.ClaimLocker(id, h.Slot, h.IID+1, h.Rev); !errors.Is(err, ErrRevision) {
		t.Fatal("wrong item", err)
	}
	if _, err := db.ClaimLocker(id, h.Slot, h.IID, h.Rev+1); !errors.Is(err, ErrRevision) {
		t.Fatal("stale item", err)
	}
	if _, err := db.ClaimLocker(id, h.Slot, h.IID, h.Rev); !errors.Is(err, ErrSpace) {
		t.Fatal("full bag", err)
	}
	list(3)
	if _, err := db.Consume(id, stack.IID, stack.Rev); err != nil {
		t.Fatal(err)
	}
	// With no free cells, a bound potion can merge into the existing stack.
	if _, err := db.ClaimLocker(id, rows[1].Slot, 0, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Consume(id, spare.IID, spare.Rev); err != nil {
		t.Fatal(err)
	}
	db.Hook = func() error { return fail }
	if _, err := db.ClaimLocker(id, h.Slot, h.IID, h.Rev); !errors.Is(err, fail) {
		t.Fatal(err)
	}
	db.Hook = nil
	if list(2)[0] != h {
		t.Fatal("rollback changed item")
	}
	// Two callers can never both receive the same equipment.
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() { _, err := db.ClaimLocker(id, h.Slot, h.IID, h.Rev); results <- err }()
	}
	a, b := <-results, <-results
	if a != nil {
		a, b = b, a
	}
	if a != nil || !errors.Is(b, ErrMissing) {
		t.Fatal(a, b)
	}
	restart()
	if _, err := db.ClaimLocker(id, h.Slot, 0, 0); !errors.Is(err, ErrMissing) {
		t.Fatal("replay after restart", err)
	}
	holds, err = db.Holdings(id)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, v := range holds {
		if v.IID == stack.IID && v.Qty == 99 {
			seen++
		}
		if v.IID == h.IID && v.Rev == 2 && v.Tpl == gear.Tpl && v.Grade == 6 && v.Plus == 13 && v.Container == BoxBag && v.Dur == 1000 {
			seen++
		}
	}
	if seen != 2 || list(1)[0] != rows[2] {
		t.Fatal("lost item or wrong stack")
	}
	// A long auto-pickup session cannot make the login snapshot unbounded.
	for i := 1; i < lockerPage; i++ {
		pick(gear, true)
	}
	if _, _, err := db.PickDrop(id, gear); !errors.Is(err, ErrSpace) {
		t.Fatal("both grids full", err)
	}
	pick(FieldDrop{Tpl: FieldChart, Bind: BindStarter, Site: DigSite{"elfwood", 87, 51}, TowerReward: true}, true)
	window := list(49)
	if _, err := db.Consume(id, h.IID, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ClaimLocker(id, window[0].Slot, 0, 0); err != nil {
		t.Fatal(err)
	}
	next := list(48)
	if next[0] != window[1] || next[47].IID <= window[47].IID {
		t.Fatal("older claims did not expose next item")
	}
}
