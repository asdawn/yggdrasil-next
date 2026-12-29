package nxstore

import (
	"errors"
	"testing"
)

func TestStarterSuppliesAtomic(t *testing.T) {
	d, aid, _, _ := mixedBagFixture(t, 1, 1001001)
	for _, tc := range []struct {
		name  string
		cells int
	}{{"satchel", 40}, {"plain", 48}} {
		t.Run(tc.name, func(t *testing.T) {
			op := make([]byte, 16)
			copy(op, tc.name)
			who, err := d.CreatePerson(aid, op, op, Person{Name: tc.name, Satchel: tc.cells == 40,
				Track: 1, Look: 1, Job: 1, Sex: 1, Level: 1, MapKey: "royalia"}, 1001001, 1)
			if err != nil {
				t.Fatal(err)
			}
			cid := who.CID
			check := func(want int64, pending bool) {
				t.Helper()
				if rev, flag, err := d.BagStatus(cid); err != nil || flag != pending || rev != want {
					t.Fatal("bag", rev, flag, err)
				}
			}
			check(1, true)
			// Each partial stack needs a second cell. No spill into unbound
			// stock, equipment, storage or a half-paid bundle.
			guardStock(t, d, cid, 2100001, BindStarter, 95)
			guardStock(t, d, cid, 2100011, BindStarter, 98)
			guardStock(t, d, cid, 2100001, 0, 8)
			unbound := guardItem(t, d, cid, 2100001, 0)
			guardStock(t, d, cid, 2100002, BindStarter, 1)
			filler := guardItem(t, d, cid, 2100002, BindStarter)
			fillRings(t, d, cid, tc.cells-5)
			before, err := d.BagRev(cid)
			if err != nil {
				t.Fatal(err)
			}
			same := checkUnchanged(t, d, cid)
			if _, ok, err := d.ClaimStarterSupplies(cid); ok || !errors.Is(err, ErrSpace) {
				t.Fatal("one free cell", ok, err)
			}
			same()
			check(before, true)
			before, err = d.Consume(cid, filler.IID, filler.Rev)
			if err != nil {
				t.Fatal(err)
			}
			same = checkUnchanged(t, d, cid)
			stop := errors.New("interrupted starter grant")
			d.Hook = func() error { return stop }
			if _, ok, err := d.ClaimStarterSupplies(cid); ok || err != stop {
				t.Fatal("uncommitted", ok, err)
			}
			d.Hook = nil
			same()
			check(before, true)
			if rev, ok, err := d.ClaimStarterSupplies(cid); !ok || err != nil || rev != before+1 {
				t.Fatal("grant", rev, ok, err)
			}
			check(before+1, false)
			rows, err := d.Holdings(cid)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []struct{ tpl, extra int }{{2100001, 1}, {2100011, 2}} {
				seen := []int{}
				for _, h := range rows {
					if h.Tpl == want.tpl && h.Bind == BindStarter && h.Container == BoxBag {
						seen = append(seen, h.Qty)
					}
				}
				if len(seen) != 2 || seen[0] != 99 || seen[1] != want.extra {
					t.Fatal("split", want.tpl, seen)
				}
			}
			if got := guardItem(t, d, cid, 2100001, 0); got != unbound {
				t.Fatal("unbound stack changed", got)
			}
			if _, total, err := d.LockerItems(cid); err != nil || total != 0 {
				t.Fatal("unexpected locker delivery", total, err)
			}
			same = checkUnchanged(t, d, cid)
			if _, ok, err := d.ClaimStarterSupplies(cid); ok || err != nil {
				t.Fatal("duplicate", ok, err)
			}
			same()
		})
	}
}

func TestStarterSuppliesLegacyAndRestart(t *testing.T) {
	root := t.TempDir()
	if err := Init(root, "next"); err != nil {
		t.Fatal(err)
	}
	open := func() *DB {
		t.Helper()
		db, err := Open(root, "next")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		return db
	}
	db := open()
	account, err := db.Register("starter", HashPass("test"))
	if err != nil {
		t.Fatal(err)
	}
	create := func(name string) int64 {
		t.Helper()
		op := make([]byte, 16)
		copy(op, name)
		row, err := db.CreatePerson(account.AID, op, op, Person{Name: name, Track: 1, Look: 1, Job: 1, Sex: 1, Level: 1, MapKey: "royalia"}, 1001001, 1)
		if err != nil {
			t.Fatal(err)
		}
		return row.CID
	}
	legacy := create("old")
	if _, err := db.sql.Exec("ALTER TABLE roster DROP COLUMN starter_supplies"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db = open()
	if _, flag, err := db.BagStatus(legacy); flag || err != nil {
		t.Fatal("legacy entitlement", flag, err)
	}
	if _, ok, err := db.ClaimStarterSupplies(legacy); ok || err != nil {
		t.Fatal("legacy delivery", ok, err)
	}
	fresh := create("new")
	db.Close()
	db = open()
	if _, ok, err := db.ClaimStarterSupplies(fresh); !ok || err != nil {
		t.Fatal("lost entitlement", ok, err)
	}
	db.Close()
	db = open()
	if _, ok, err := db.ClaimStarterSupplies(fresh); ok || err != nil {
		t.Fatal("reissued after restart", ok, err)
	}
	if guardItem(t, db, fresh, 2100001, BindStarter).Qty != 5 || guardItem(t, db, fresh, 2100011, BindStarter).Qty != 3 {
		t.Fatal("restart changed the pack")
	}
}
