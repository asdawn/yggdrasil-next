package nxstore

import (
	"errors"
	"path/filepath"
	"testing"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/repo"
)

func runePack(t *testing.T) dataspec.NextRuneRules {
	t.Helper()
	p, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	return p.Runes
}

func etchOrder(t *testing.T, d *DB, cid int64, h Holding) Etch {
	t.Helper()
	w := guardItem(t, d, cid, 1001001, 1)
	return Etch{Source: h.IID, SourceRev: h.Rev, Slot: h.Slot, Weapon: w.IID, WeaponRev: w.Rev, Clear: h.Tpl == RunePowder}
}

func silverFeather(h Holding) ElvenOrder {
	return ElvenOrder{Source: h.IID, SourceRev: h.Rev, Slot: h.Slot, Pattern: 1<<12 | 1<<6 | 1, Output: 2100101, Fee: 250}
}

func TestRuneStockManualAndAuto(t *testing.T) {
	d, _, _, cid, _, _ := vaultFixture(t, t.TempDir())
	rules := runePack(t)
	// The player explicitly chose a tradable shard. Powder is implicit.
	for _, tpl := range []int{RunePowder, 2000031} {
		guardStock(t, d, cid, tpl, 0, 4)
		guardStock(t, d, cid, tpl, 1, 2)
	}
	if _, _, err := d.GrantCoin(cid, 1020); err != nil {
		t.Fatal(err)
	}
	etch := etchOrder(t, d, cid, guardItem(t, d, cid, 2000031, 0))
	for _, stale := range []Etch{
		{Source: etch.Source, SourceRev: etch.SourceRev + 1, Slot: etch.Slot, Weapon: etch.Weapon, WeaponRev: etch.WeaponRev},
		{Source: etch.Source, SourceRev: etch.SourceRev, Slot: etch.Slot, Weapon: etch.Weapon, WeaponRev: etch.WeaponRev + 1},
	} {
		if _, err := d.Engrave(cid, stale, rules); !errors.Is(err, ErrRevision) {
			t.Fatal("stale item", err)
		}
	}
	if _, err := d.Engrave(cid, etch, rules); err != nil {
		t.Fatal(err)
	}
	left := func(tpl, bind int) int { return guardItem(t, d, cid, tpl, bind).Qty }
	if left(2000031, 0) != 3 || left(2000031, 1) != 2 || left(RunePowder, 0) != 4 || left(RunePowder, 1) != 1 {
		t.Fatal("after etch: free/bound shard,free/bound powder", left(2000031, 0), left(2000031, 1), left(RunePowder, 0), left(RunePowder, 1))
	}
	clear := etchOrder(t, d, cid, guardItem(t, d, cid, RunePowder, 0))
	if _, err := d.Engrave(cid, clear, rules); err != nil {
		t.Fatal(err)
	}
	if left(RunePowder, 0) != 3 || left(RunePowder, 1) != 1 || guardItem(t, d, cid, 1001001, 1).Rune1 != 0 {
		t.Fatal("explicit clear stack ignored")
	}
}

func TestRuneStockRepeatedIngredients(t *testing.T) {
	d, _, _, cid, _, _ := vaultFixture(t, t.TempDir())
	guardStock(t, d, cid, 2000031, 0, 4)
	guardStock(t, d, cid, 2000031, 1, 3)
	if _, _, err := d.GrantCoin(cid, 500); err != nil {
		t.Fatal(err)
	}
	op := silverFeather(guardItem(t, d, cid, 2000031, 0))
	if _, err := d.ElvenCraft(cid, op); err != nil {
		t.Fatal(err)
	}
	free, locked := guardItem(t, d, cid, 2000031, 0), guardItem(t, d, cid, 2000031, 1)
	if free.Qty != 3 || locked.Qty != 1 || guardItem(t, d, cid, 2100101, 1).Qty != 1 || guardItem(t, d, cid, 2100101, 0).Qty != 0 {
		t.Fatal("after mixed recipe: free,bound,bound output", free.Qty, locked.Qty, guardItem(t, d, cid, 2100101, 1).Qty)
	}
	if _, err := d.ElvenCraft(cid, op); !errors.Is(err, ErrRevision) {
		t.Fatal("replayed first stack", err)
	}
	if _, err := d.ElvenCraft(cid, silverFeather(locked)); err != nil {
		t.Fatal(err)
	}
	if guardItem(t, d, cid, 2000031, 0).Qty != 1 || guardItem(t, d, cid, 2000031, 1).Qty != 0 || guardItem(t, d, cid, 2100101, 1).Qty != 2 {
		t.Fatal("cross-stack binding")
	}
}

func TestRuneStockInvalidInputs(t *testing.T) {
	d, _, _, cid, _, _ := vaultFixture(t, t.TempDir())
	rules := runePack(t)
	guardStock(t, d, cid, 2000031, 0, 3)
	guardStock(t, d, cid, RunePowder, 0, 1)
	if _, _, err := d.GrantCoin(cid, 3000); err != nil {
		t.Fatal(err)
	}
	shard := guardItem(t, d, cid, 2000031, 0)
	powder := guardItem(t, d, cid, RunePowder, 0)
	etch := etchOrder(t, d, cid, shard)
	change := func(id int64, set string) {
		t.Helper()
		if _, err := d.sql.Exec("UPDATE holding SET "+set+" WHERE iid=?", id); err != nil {
			t.Fatal(err)
		}
	}
	for _, bad := range []string{"plus=1", "grade=1", "rune1=2000034", "rune2=2000032", "dur=1", "max_dur=1", "dig_x=1", "dig_y=1", "dig_map='cave'", "bind=2", "qty=1000"} {
		change(shard.IID, bad)
		if _, err := d.Engrave(cid, etch, rules); !errors.Is(err, ErrUnmet) {
			t.Fatal("accepted invalid engraving input", bad, err)
		}
		if _, err := d.ElvenCraft(cid, silverFeather(shard)); !errors.Is(err, ErrUnmet) {
			t.Fatal("accepted invalid craft input", bad, err)
		}
		change(shard.IID, "plus=0,grade=0,rune1=0,rune2=0,dur=0,max_dur=0,dig_x=0,dig_y=0,dig_map='',bind=0,qty=3")
	}
	change(powder.IID, "plus=1")
	if _, err := d.Engrave(cid, etch, rules); !errors.Is(err, ErrUnmet) {
		t.Fatal("bad auto powder", err)
	}
	change(shard.IID, "qty=1")
	guardStock(t, d, cid, 2000031, 1, 2)
	change(guardItem(t, d, cid, 2000031, 1).IID, "grade=1")
	if _, err := d.ElvenCraft(cid, silverFeather(shard)); !errors.Is(err, ErrUnmet) {
		t.Fatal("bad secondary shard", err)
	}
	coin, _, err := d.Wallet(cid)
	if err != nil || coin != 3000 || guardItem(t, d, cid, 2000031, 0).Qty != 1 || guardItem(t, d, cid, 2000031, 1).Qty != 2 || guardItem(t, d, cid, RunePowder, 0).Qty != 1 {
		t.Fatal("partial payment", coin, err)
	}
	guardStock(t, d, cid, RunePowder, 1, 1)
	if _, err = d.Engrave(cid, etch, rules); err != nil {
		t.Fatal("did not skip invalid powder", err)
	}
	if guardItem(t, d, cid, RunePowder, 1).Qty != 0 || guardItem(t, d, cid, RunePowder, 0).Qty != 1 {
		t.Fatal("invalid powder was consumed")
	}
}

func TestRuneStockSmallestThenSlot(t *testing.T) {
	d, _, _, cid, _, _ := vaultFixture(t, t.TempDir())
	// Multiple stacks can exist after splitting or withdrawing a full stack.
	guardStock(t, d, cid, 2000031, 0, 1)
	for _, s := range []struct{ tpl, qty int }{{2000032, 9}, {2000033, 2}, {2000034, 2}} {
		guardStock(t, d, cid, s.tpl, 1, s.qty)
	}
	if _, err := d.sql.Exec("UPDATE holding SET tpl=2000031 WHERE cid=? AND tpl BETWEEN 2000032 AND 2000034", cid); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.GrantCoin(cid, 250); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ElvenCraft(cid, silverFeather(guardItem(t, d, cid, 2000031, 0))); err != nil {
		t.Fatal(err)
	}
	rows, err := d.Holdings(cid)
	if err != nil {
		t.Fatal(err)
	}
	var qty [4]int
	for _, h := range rows {
		if h.Tpl == 2000031 {
			qty[h.Slot] = h.Qty
		}
	}
	if qty != [4]int{0, 9, 0, 2} {
		t.Fatal("stack order", qty)
	}
}
