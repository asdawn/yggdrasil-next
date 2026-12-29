package nxstore

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func TestSecondOpenRejectedWhileHeld(t *testing.T) {
	dir := t.TempDir()
	if err := Init(dir, "next"); err != nil {
		t.Fatal(err)
	}
	db, err := Open(dir, "next")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := Open(dir, "next"); err == nil {
		t.Fatal("占用中的存档根应拒绝第二次打开")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	again, err := Open(dir, "next")
	if err != nil {
		t.Fatal(err)
	}
	again.Close()
}

func TestOpenRejectsNewerUserVersion(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "next.root"), []byte("next\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", filepath.Join(dir, "world.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`PRAGMA user_version = 2`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`CREATE TABLE future_only (k INTEGER)`); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir, "next"); err == nil {
		t.Fatal("更高版本应拒绝")
	}
	raw, err = sql.Open("sqlite", filepath.Join(dir, "world.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	var ver, n int
	if err := raw.QueryRow(`PRAGMA user_version`).Scan(&ver); err != nil {
		t.Fatal(err)
	}
	if ver != 2 {
		t.Fatalf("版本被改成 %d", ver)
	}
	if err := raw.QueryRow(`SELECT COUNT(1) FROM sqlite_master WHERE name='account'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("拒绝前不应建 M0 表 n=%d err=%v", n, err)
	}
	if err := raw.QueryRow(`SELECT COUNT(1) FROM sqlite_master WHERE name='future_only'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("原表应还在 n=%d err=%v", n, err)
	}
}
