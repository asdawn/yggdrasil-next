package nxstore

import (
	"reliquia/server/internal/next/attire"
	"testing"
)

func TestNamedVault(t *testing.T) {
	d, aid, _, a, b, _ := vaultFixture(t, t.TempDir())
	for _, tpl := range []int{1090001, 1090002, 1090003, 1171180, 1176200} {
		for _, g := range []int{0, 1, 2, 3, 4, 6, 8} {
			if _, e := d.GiveDrop(a, tpl, 0, g, 0); e != ErrRange {
				t.Fatal("illegal grade accepted", tpl, g, e)
			}
		}
		for _, g := range []int{5, 7} {
			if _, e := d.GiveDrop(a, tpl, 0, g, 9); e != nil {
				t.Fatal(tpl, g, e)
			}
			holds, e := d.Holdings(a)
			if e != nil {
				t.Fatal(e)
			}
			h := holds[len(holds)-1]
			if _, e = d.MoveVault(aid, a, VaultMove{BoxBag, BoxShared, h.Slot, h.IID, h.Rev}); e != nil {
				t.Fatal(h, e)
			}
			items, e := d.VaultItems(b)
			if e != nil || len(items) != 1 {
				t.Fatal(items, e)
			}
			box := items[0]
			if _, e = d.MoveVault(aid, b, VaultMove{BoxShared, BoxBag, box.Slot, box.IID, box.Rev}); e != nil {
				t.Fatal(box, e)
			}
			items, e = d.Holdings(b)
			if e != nil {
				t.Fatal(e)
			}
			got := items[len(items)-1]
			if got.IID != h.IID || got.Bind != 0 || got.Grade != g || got.Plus != 9 || got.Tpl != tpl || BindsOnEquip(tpl, g) {
				t.Fatal(got)
			}
		}
	}
}

func TestNamedWearer(t *testing.T) {
	for i := range 53 {
		tpl := 1090001 + i - 50
		if i < 50 {
			tpl = attire.Legend(200, i)
		}
		p, ok := attire.Get(tpl)
		if !ok || !attire.Named(tpl) || p.Job == 0 || p.Sex == 0 {
			t.Fatal(tpl, p)
		}
		w := Wearer{Level: 200, Job: p.Job, Sex: p.Sex, Stats: p.Need}
		if !w.CanEquip(tpl, p.Slot) || w.CanEquip(tpl, p.Slot+1) {
			t.Fatal(tpl, p, w)
		}
		if !attire.Noven(tpl) {
			w.Level = tpl%1000 - 1
			if w.CanEquip(tpl, p.Slot) {
				t.Fatal("level", tpl)
			}
			w.Level = 200
			w.Stats = [4]int{}
			if w.CanEquip(tpl, p.Slot) {
				t.Fatal("stats", tpl)
			}
			w.Stats = p.Need
		}
		w.Sex = 3 - p.Sex
		if w.CanEquip(tpl, p.Slot) {
			t.Fatal("sex", tpl)
		}
		w.Sex = p.Sex
		w.Job = 5
		w.Jobless = true
		if w.CanEquip(tpl, p.Slot) {
			t.Fatal("class", tpl)
		}
	}
}

func TestNamedConversionOnce(t *testing.T) {
	d, _, _, cid, _, _ := vaultFixture(t, t.TempDir())
	if _, e := d.GiveDrop(cid, 1090002, 0, 5, 9); e != nil {
		t.Fatal(e)
	}
	tx, e := d.sql.Begin()
	if e != nil {
		t.Fatal(e)
	}
	defer tx.Rollback()
	if _, e = tx.Exec("DELETE FROM meta WHERE k='named-gear'"); e != nil {
		t.Fatal(e)
	}
	if _, e = tx.Exec("UPDATE holding SET grade=0,bind=1 WHERE tpl=1090002"); e != nil {
		t.Fatal(e)
	}
	for i := range 2 {
		if e = migrateNamed(tx); e != nil {
			t.Fatal(e)
		}
		var bind, grade, plus int
		if e = tx.QueryRow("SELECT bind,grade,plus FROM holding WHERE tpl=1090002").Scan(&bind, &grade, &plus); e != nil {
			t.Fatal(e)
		}
		if bind != i || grade != 5 || plus != 9 {
			t.Fatal(bind, grade, plus)
		}
		if _, e = tx.Exec("UPDATE holding SET bind=1 WHERE tpl=1090002"); e != nil {
			t.Fatal(e)
		}
	}
}
