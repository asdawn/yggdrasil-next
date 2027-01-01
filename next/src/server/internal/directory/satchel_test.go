package directory

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/repo"
)

func TestSatchelCreationAndSelection(t *testing.T) {
	root := t.TempDir()
	if err := nxstore.Init(root, "next"); err != nil {
		t.Fatal(err)
	}
	pack, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := nxstore.OpenWithItems(root, "next", pack.Items)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a, err := db.Register("mode", nxstore.HashPass("local"))
	if err != nil {
		t.Fatal(err)
	}
	d := New(db)
	legacyOp := []byte("legacy-create-01")
	first, err := d.Create(a.AID, legacyOp, 0, "Legacy", 1, 1, 1)
	if err != nil || !first.OK || first.Person.Satchel {
		t.Fatal("legacy", first, err)
	}
	oldHash := sha256.Sum256([]byte(fmt.Sprintf("Legacy|%d|1|1|1", a.AID)))
	if !bytes.Equal(oldHash[:], first.Receipt.Hash) {
		t.Fatal("existing receipt hash changed")
	}
	conflict, err := d.CreateWithSatchel(a.AID, legacyOp, 0, "Legacy", 1, 1, 1, true)
	if err != nil || conflict.Code != contract.CodeDiffOp {
		t.Fatal("reused old operation silently opted in", conflict, err)
	}
	op := []byte("modern-create-01")
	grid, err := d.CreateWithSatchel(a.AID, op, 0, "Walker", 1, 1, 1, true)
	if err != nil || !grid.OK || !grid.Person.Satchel {
		t.Fatal("opt in", grid, err)
	}
	replay, err := d.CreateWithSatchel(a.AID, op, 0, "Walker", 1, 1, 1, true)
	if err != nil || !replay.OK || replay.Person != grid.Person || replay.Receipt.Tx != grid.Receipt.Tx {
		t.Fatal("receipt replay", replay, err)
	}
	conflict, err = d.Create(a.AID, op, 0, "Walker", 1, 1, 1)
	if err != nil || conflict.Code != contract.CodeDiffOp {
		t.Fatal("operation downgraded", conflict, err)
	}
	hero, err := d.CreateHeroWithSatchel(a.AID, []byte("modern-create-02"), 0, 16, true)
	if err != nil || !hero.OK || !hero.Person.Satchel || hero.Person.Level != 1 || hero.Person.Job != 90 {
		t.Fatal("hero", hero, err)
	}
	if items, err := db.Holdings(hero.Person.CID); err != nil || len(items) != 1 || items[0].Tpl != 1001001 || items[0].Bind != nxstore.BindStarter {
		t.Fatal("hero equipment", items, err)
	}
	roster, err := d.Roster(a.AID)
	if err != nil || len(roster.People) != 3 || roster.People[0].Satchel || !roster.People[1].Satchel || !roster.People[2].Satchel {
		t.Fatal("mixed roster", roster.People, err)
	}
	oldSeat, err := d.Select(a.AID, first.Person.CID, 0, false, 1)
	if err != nil || !oldSeat.OK {
		t.Fatal("legacy character locked out", oldSeat, err)
	}
	if leave, err := d.Leave(a.AID, first.Person.CID, 1); err != nil || !leave.OK {
		t.Fatal("legacy logout", leave, err)
	}
	const enabled = contract.BitSatchel | contract.BitItems
	seat, err := d.SelectWithCaps(a.AID, grid.Person.CID, 0, false, 2, enabled)
	if err != nil || !seat.OK {
		t.Fatal("compatible seat", seat, err)
	}
	for _, caps := range []uint32{0, contract.BitItems, contract.BitSatchel} {
		denied, err := d.SelectWithCaps(a.AID, grid.Person.CID, 0, true, 3, caps)
		if err != nil || denied.Code != contract.CodeCaps || denied.OK || denied.Replaced != 0 {
			t.Fatal("incompatible takeover", caps, denied, err)
		}
	}
	take, err := d.SelectWithCaps(a.AID, grid.Person.CID, 0, true, 4, enabled)
	if err != nil || !take.OK || take.Replaced != 2 || take.Scene != seat.Scene {
		t.Fatal("incompatible attempts displaced the original seat", take, err)
	}
}
