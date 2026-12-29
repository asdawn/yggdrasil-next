package nxstore

import (
	"fmt"
	"slices"
	"testing"
)

// Feed the same reader used by bag, vault and pending drop snapshots.
// Mix two containers and insert in reverse to test global iid order.
func snapshotRows(t testing.TB) (*DB, []Holding) {
	t.Helper()
	root := t.TempDir()
	if err := Init(root, "next"); err != nil {
		t.Fatal(err)
	}
	d, err := Open(root, "next")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	tx, err := d.sql.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	want := make([]Holding, 2*VaultSlots)
	for i := len(want) - 1; i >= 0; i-- {
		h := Holding{IID: 1001 + int64(i), CID: 5, Tpl: 1001200, Slot: i / 2, Rev: int64(i + 7), Bind: 1 - i%2,
			Container: BoxPersonal + i%2, Qty: 1, Dur: 1000 - i, MaxDur: 1000, Grade: 1, Plus: i % 16,
			Rune1: 2000031 + i%6, Rune2: 2000031 + (i+1)%6}
		if i%7 == 0 {
			h.Site = DigSite{Map: "wasteland", X: i + 46, Y: i + 4}
			h.Tpl = FieldChart
			h.Dur, h.MaxDur, h.Grade, h.Plus, h.Rune1, h.Rune2 = 0, 0, 0, 0, 0, 0
		}
		want[i] = h
		_, err := tx.Exec(`INSERT INTO holding(iid,cid,tpl,slot,rev,bind,container,qty,dur,max_dur,grade,plus,rune1,rune2,dig_map,dig_x,dig_y)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, h.IID, h.CID, h.Tpl, h.Slot, h.Rev, h.Bind, h.Container, h.Qty, h.Dur, h.MaxDur, h.Grade, h.Plus, h.Rune1, h.Rune2, h.Site.Map, h.Site.X, h.Site.Y)
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return d, want
}

const snapshotFilter = "cid=? AND container IN (?,?) AND iid<=?"

func TestItemSnapshotValues(t *testing.T) {
	d, want := snapshotRows(t)
	var previous []Holding
	for n := 0; n <= len(want); n++ {
		got, err := d.items(snapshotFilter, 5, BoxPersonal, BoxShared, 1000+n)
		if err != nil || !slices.Equal(got, want[:n]) || n == 0 && got != nil {
			t.Fatal("snapshot", n, got, err)
		}
		if n > 1 {
			got[0].IID = 0
			if previous[0] != want[0] {
				t.Fatal("shared snapshot", n)
			}
			got[0] = want[0]
		}
		previous = got
	}
}

func TestItemSnapshotScanFailure(t *testing.T) {
	d, want := snapshotRows(t)
	// A broken row must not leave a partial inventory, even after the
	// local buffer has already overflowed into the returned slice.
	if _, err := d.sql.Exec("UPDATE holding SET rev='invalid' WHERE iid=?", want[60].IID); err != nil {
		t.Fatal(err)
	}
	if got, err := d.items(snapshotFilter, 5, BoxPersonal, BoxShared, 1096); err == nil || got != nil {
		t.Fatal("partial inventory", len(got), err)
	}
}

func TestCarriedItemScopeAndValues(t *testing.T) {
	d, fixtures := snapshotRows(t)
	if _, err := d.sql.Exec("UPDATE holding SET container=?,slot=iid-1001 WHERE iid<=1048", BoxBag); err != nil {
		t.Fatal(err)
	}
	if _, err := d.sql.Exec("UPDATE holding SET container=?,slot=iid-1048 WHERE iid BETWEEN 1049 AND 1059", BoxEquip); err != nil {
		t.Fatal(err)
	}
	if _, err := d.sql.Exec("UPDATE holding SET container=? WHERE iid=1060", BoxLocker); err != nil {
		t.Fatal(err)
	}
	rows, err := d.Holdings(5)
	if err != nil || len(rows) != 59 {
		t.Fatal(len(rows), err)
	}
	for _, want := range rows {
		if got, err := d.CarriedItem(5, want.IID); err != nil || got != want {
			t.Fatal(want, got, err)
		}
	}
	for _, q := range [][2]int64{
		{0, 1001}, {6, 1001}, {5, 0}, {5, 999},
		{5, 1060}, {5, 1061}, {5, 1062},
	} {
		if got, err := d.CarriedItem(q[0], q[1]); got != (Holding{}) || err != ErrMissing {
			t.Fatal("outside carried inventory", q, got, err)
		}
	}
	// Fresh reads reflect consumed, moved or revised items. A scan error
	// on the requested row must never return a partially decoded item.
	if _, err := d.sql.Exec("UPDATE holding SET rev=rev+1 WHERE iid=1001"); err != nil {
		t.Fatal(err)
	}
	if got, err := d.CarriedItem(5, 1001); err != nil || got.Rev != fixtures[0].Rev+1 {
		t.Fatal("stale revision", got, err)
	}
	if _, err := d.sql.Exec("UPDATE holding SET rev='invalid' WHERE iid=1001"); err != nil {
		t.Fatal(err)
	}
	if got, err := d.CarriedItem(5, 1001); err == nil || got != (Holding{}) {
		t.Fatal("partial row", got, err)
	}
	if got, err := d.CarriedItem(5, 1002); err != nil || got != rows[1] {
		t.Fatal("unrelated row", got, err)
	}
}

func BenchmarkItemSnapshot(b *testing.B) {
	d, _ := snapshotRows(b)
	for _, n := range []int{0, 1, 8, 24, 25, 40, 48, 59, 96} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				got, err := d.items(snapshotFilter, 5, BoxPersonal, BoxShared, 1000+n)
				if err != nil || len(got) != n {
					b.Fatal(len(got), err)
				}
			}
		})
	}
}
