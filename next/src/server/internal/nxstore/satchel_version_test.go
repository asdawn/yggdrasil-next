package nxstore

import (
	"bytes"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/repo"
)

func TestSatchelRejectsMalformedAndFutureBackups(t *testing.T) {
	pack, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	for _, pragma := range []string{"PRAGMA user_version=2", "PRAGMA user_version=3"} {
		root := t.TempDir()
		if err = os.WriteFile(filepath.Join(root, "next.root"), []byte("next\n"), 0600); err != nil {
			t.Fatal(err)
		}
		save := filepath.Join(root, "world.sqlite")
		raw, err := sql.Open("sqlite", save)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := raw.Exec(pragma); err != nil {
			t.Fatal(err)
		}
		if err := raw.Close(); err != nil {
			t.Fatal(err)
		}
		before, err := os.ReadFile(save)
		if err != nil {
			t.Fatal(err)
		}
		if db, err := OpenWithItems(root, "next", pack.Items); err == nil {
			db.Close()
			t.Fatal("accepted an unknown world", pragma)
		} else if !strings.Contains(err.Error(), "拒绝写入") {
			t.Fatal("missing recovery guidance", err)
		}
		if after, err := os.ReadFile(save); err != nil || !bytes.Equal(before, after) {
			t.Fatal("wrote to unsupported world", err)
		}
	}
}

func TestSatchelOptInVersionAndBackup(t *testing.T) {
	root := t.TempDir()
	if err := Init(root, "next"); err != nil {
		t.Fatal(err)
	}
	pack, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	d, err := OpenWithItems(root, "next", pack.Items)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	a, err := d.Register("bag_test", HashPass("local"))
	if err != nil {
		t.Fatal(err)
	}
	check := func(db *sql.DB, version, column, people int) {
		t.Helper()
		var v, c, n int
		err := db.QueryRow(`SELECT (SELECT user_version FROM pragma_user_version),
			(SELECT COUNT(*) FROM pragma_table_info('roster') WHERE name='satchel'),
			(SELECT COUNT(*) FROM roster)`).Scan(&v, &c, &n)
		if err != nil || v != version || c != column || n != people {
			t.Fatal("unexpected schema or roster", v, c, n, err)
		}
	}
	create := func(name string, multi bool, tpl int) (Receipt, error) {
		op := make([]byte, 16)
		copy(op, name)
		p := Person{Satchel: multi, Name: name, Track: contract.TrackNormal, Job: 1, Sex: 1, Look: 1, Level: 1, MapKey: "royalia"}
		return d.CreatePerson(a.AID, op, op, p, tpl, 1)
	}
	legacy, err := create("legacy", false, 1001001)
	if err != nil {
		t.Fatal(err)
	}
	check(d.sql, 1, 0, 1)
	if _, err := create("invalid", true, 9999999); err != ErrRange {
		t.Fatal("unknown starter", err)
	}
	check(d.sql, 1, 0, 1)
	stop := errors.New("before commit")
	d.Hook = func() error { return stop }
	if _, err := create("grid", true, 1001001); !errors.Is(err, stop) {
		t.Fatal("failed to interrupt upgrade", err)
	}
	d.Hook = nil
	check(d.sql, 1, 0, 1)
	if d.multi.Load() {
		t.Fatal("uncommitted upgrade became visible")
	}
	grid, err := create("grid", true, 1001001)
	if err != nil {
		t.Fatal(err)
	}
	check(d.sql, 2, 1, 2)
	second, err := create("second", true, 1001001)
	if err != nil {
		t.Fatal(err)
	}
	later, err := create("later", false, 1001001)
	if err != nil {
		t.Fatal(err)
	}
	check(d.sql, 2, 1, 4)
	restore := t.TempDir()
	if err = d.Backup(restore); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(restore, "before-start.sqlite")
	file := url.URL{Path: filepath.ToSlash(backup)}
	raw, err := sql.Open("sqlite", "file:"+file.EscapedPath()+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	check(raw, 2, 1, 4)
	if err = raw.Close(); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(restore, "next.root"), []byte("next\n"), 0600); err != nil {
		t.Fatal(err)
	}
	save := filepath.Join(restore, "world.sqlite")
	if err = os.Rename(backup, save); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(save)
	if err != nil {
		t.Fatal(err)
	}
	if old, err := Open(restore, "next"); err == nil {
		old.Close()
		t.Fatal("catalog-free open accepted a multi-cell world")
	} else if !strings.Contains(err.Error(), "多格行囊") || !strings.Contains(err.Error(), "拒绝写入") {
		t.Fatal("missing recovery guidance", err)
	}
	if after, err := os.ReadFile(save); err != nil || !bytes.Equal(before, after) {
		t.Fatal("rejected restore changed snapshot", err)
	}
	copyDB, err := OpenWithItems(restore, "next", pack.Items)
	if err != nil {
		t.Fatal(err)
	}
	defer copyDB.Close()
	check(copyDB.sql, 2, 1, 4)
	for cid, want := range map[int64]bool{legacy.CID: false, grid.CID: true, second.CID: true, later.CID: false} {
		p, err := copyDB.Person(cid)
		if err != nil || p.Satchel != want {
			t.Fatal("wrong restored layout", p, err)
		}
	}
}
