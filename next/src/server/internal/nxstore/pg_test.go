package nxstore

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/repo"
)

func TestPostgresBinding(t *testing.T) {
	const q = "SELECT '?', 'it''s ?', ?, \"?\", ?, ?, ?, ?, ?, ?, ?, ?, ?"
	if got := pgBind(q); got != "SELECT '?', 'it''s ?', $1, \"?\", $2, $3, $4, $5, $6, $7, $8, $9, $10" {
		t.Fatal(got)
	}
	if _, err := OpenPostgres("", "next", nil, true); err == nil {
		t.Fatal("missing DSN accepted")
	}
}

// Exercise each source of persisted IDs in a rollback-only transaction.
// The fixture has one account, character, receipt and starter item.
func checkSerialRestore(t *testing.T, d *DB) {
	for _, tc := range []struct{ name, query string }{
		{"account", "UPDATE account SET aid=?"},
		{"character", "UPDATE roster SET cid=?"},
		{"receipt", "UPDATE receipt SET tx=?"},
		{"item", "UPDATE holding SET iid=?"},
		{"salvaged", `INSERT INTO salvage_log(iid,cid,rev,tpl,grade,plus,rune1,rune2,bind,powder)
			SELECT ?,cid,rev,tpl,grade,plus,rune1,rune2,bind,1 FROM holding`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tx, err := d.sql.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			var n int64
			if err = tx.QueryRow("SELECT n FROM idseq WHERE k='serial'").Scan(&n); err != nil {
				t.Fatal(err)
			}
			if _, err = tx.Exec(tc.query, idPrefix+n); err != nil {
				t.Fatal(err)
			}
			if err = checkPostgresSerial(t.Context(), tx); err == nil || !strings.Contains(err.Error(), "回退") {
				t.Fatal("accepted reused ID", err)
			}
			if _, err = tx.Exec("UPDATE idseq SET n=n+1 WHERE k='serial'"); err != nil {
				t.Fatal(err)
			}
			if err = checkPostgresSerial(t.Context(), tx); err != nil {
				t.Fatal("rejected next unused ID", err)
			}
		})
	}
}

// Use a fresh, disposable database. The test refuses to overwrite an
// existing schema and deliberately never drops data from a supplied DSN.
func TestPostgresWorld(t *testing.T) {
	dsn := os.Getenv("YGG_TEST_POSTGRES")
	if dsn == "" {
		t.Skip("set YGG_TEST_POSTGRES to a new disposable database")
	}
	pack, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	open := func(world string, init bool) (*DB, error) { return OpenPostgres(dsn, world, pack.Items, init) }
	reject := func(world string, init bool, reason string) {
		t.Helper()
		other, e := open(world, init)
		if e == nil {
			other.Close()
			t.Fatal("unexpected second open", world)
		}
		if !strings.Contains(e.Error(), reason) {
			t.Fatal(e)
		}
	}
	reject("next", false, "首次")
	d, err := open("next", true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { d.Close() }()
	reject("next", false, "占用")
	a, err := d.Register("pgt", HashPass("test"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = d.Register("pgt", HashPass("test")); !errors.Is(err, ErrExists) {
		t.Fatal(err)
	}
	op := make([]byte, 16)
	op[0] = 255
	p := Person{Satchel: true, Name: "鹿林", Track: contract.TrackNormal, Job: 1, Sex: 1, Look: 1, Level: 1, MapKey: "royalia"}
	fail := errors.New("simulated rollback")
	d.Hook = func() error { return fail }
	if _, err = d.CreatePerson(a.AID, op, op, p, 1001001, 1); !errors.Is(err, fail) {
		t.Fatal("transaction did not reach rollback", err)
	}
	d.Hook = nil
	if people, err := d.People(a.AID); err != nil || len(people) != 0 {
		t.Fatal(people, err)
	}
	if _, ok, err := d.FindReceipt(a.AID, op); err != nil || ok {
		t.Fatal(ok, err)
	}
	r, err := d.CreatePerson(a.AID, op, op, p, 1001001, 1)
	if err != nil || r.CID < 1<<48 {
		t.Fatal(r.CID, err)
	}
	t.Run("serial bounds", func(t *testing.T) { checkSerialBounds(t, d) })
	t.Run("serial restore", func(t *testing.T) { checkSerialRestore(t, d) })
	if err = d.SavePlace(r.CID, "grassland", 67, 12, 0, 43); err != nil {
		t.Fatal(err)
	}
	reward := progress.Reward{XP: 10, Practice: true, SkillNo: 1}
	for range 2 {
		if _, err = d.Train(r.CID, reward); err != nil {
			t.Fatal(err)
		}
	}
	if err = d.AddBossProof(r.CID, 1<<9); err != nil {
		t.Fatal(err)
	}
	if err = d.SaveTrail(r.CID, 2, 3, 4); err != nil {
		t.Fatal(err)
	}
	if _, err = d.LoadRoadOutcome(r.CID); err != nil {
		t.Fatal(err)
	}
	if err = d.Backup(t.TempDir()); err == nil {
		t.Fatal("SQLite backup allowed")
	}
	wallets := concurrentParty(t, d)
	if err = d.Close(); err != nil {
		t.Fatal(err)
	}
	reject("next", true, "拒绝覆盖")
	reject("elsewhere", false, "已绑定")
	again, err := open("next", false)
	if err != nil {
		t.Fatal(err)
	}
	d = again
	checkPartyBalances(t, d, wallets)
	acct, err := d.Login("pgt", HashPass("test"))
	if err != nil || acct.AID != a.AID {
		t.Fatal(err)
	}
	person, err := d.Person(r.CID)
	if err != nil || person.Name != p.Name || !person.Satchel || person.X != 67 || person.MapKey != "grassland" {
		t.Fatal(person, err)
	}
	if items, err := d.Holdings(r.CID); err != nil || len(items) != 1 || items[0].Bind != BindStarter {
		t.Fatal(items, err)
	}
	if receipt, ok, err := d.FindReceipt(a.AID, op); err != nil || !ok || receipt.Tx != r.Tx {
		t.Fatal(ok, err)
	}
	if state, err := d.Training(r.CID); err != nil || state.XP != 20 {
		t.Fatal(state, err)
	}
	if hp, b, f, k, err := d.Trail(r.CID); err != nil || hp != 43 || b != 2 || f != 3 || k != 4|1<<9 {
		t.Fatal(hp, b, f, k, err)
	}
	// Simulate an incomplete restore without discarding the original table.
	if _, err = d.sql.Exec("ALTER TABLE treasure_chart RENAME TO archived_treasure"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		raw, e := sql.Open("postgres", dsn)
		if e != nil {
			t.Error(e)
			return
		}
		defer raw.Close()
		if _, e = raw.Exec("ALTER TABLE yggdrasil_next.archived_treasure RENAME TO treasure_chart"); e != nil {
			t.Error(e)
		}
	})
	// A dead session cannot silently reconnect and serve without its lock.
	d.sql.SetMaxIdleConns(0)
	select {
	case <-d.LeaseLost():
	default:
		t.Fatal("lease loss was not signaled")
	}
	reject("next", false, "存档结构不完整")
	if err := d.sql.Ping(); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("lease lost: %v", err)
	}
}
