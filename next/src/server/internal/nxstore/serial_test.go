package nxstore

import (
	"errors"
	"testing"
)

func TestSerialBounds(t *testing.T) {
	dir := t.TempDir()
	if err := Init(dir, "next"); err != nil {
		t.Fatal(err)
	}
	d, err := Open(dir, "next")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	checkSerialBounds(t, d)
}

func checkSerialBounds(t *testing.T, d *DB) {
	t.Helper()
	tx, err := d.sql.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, n := range []int64{idPrefix - 1, idPrefix + 1, 0, -1} {
		if _, err = tx.Exec("UPDATE idseq SET n=? WHERE k='serial'", n); err != nil {
			t.Fatal(err)
		}
		if n == idPrefix-1 {
			if id, err := d.alloc(tx); err != nil || id != 2*idPrefix-1 {
				t.Fatal("last valid serial", id, err)
			}
			n++
		}
		if id, err := d.alloc(tx); id != 0 || !errors.Is(err, errSerial) {
			t.Fatal("invalid serial", n, id, err)
		}
		var after int64
		if err = tx.QueryRow("SELECT n FROM idseq WHERE k='serial'").Scan(&after); err != nil || after != n {
			t.Fatal("failed allocation changed counter", n, after, err)
		}
	}
	if _, err = tx.Exec("DELETE FROM idseq WHERE k='serial'"); err != nil {
		t.Fatal(err)
	}
	if _, err = d.alloc(tx); !errors.Is(err, errSerial) {
		t.Fatal("missing serial", err)
	}
}
