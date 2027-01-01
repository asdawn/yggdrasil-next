package nxstore

import (
	"path/filepath"
	"slices"
	"testing"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/next/satchel"
	"reliquia/server/internal/repo"
)

func satchelCatalog(t *testing.T) satchel.Catalog {
	t.Helper()
	p, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	table, err := satchel.NewCatalog(p.Items)
	if err != nil {
		t.Fatal(err)
	}
	return table
}

// Compare all containers (including the locker), wallet and bag revisions.
func checkUnchanged(t *testing.T, d *DB, cid int64) func() {
	t.Helper()
	read := func() ([]Holding, [3]int64) {
		items, err := d.items("cid=?", cid)
		if err != nil {
			t.Fatal(err)
		}
		bag, err := d.BagRev(cid)
		if err != nil {
			t.Fatal(err)
		}
		coin, rev, err := d.Wallet(cid)
		if err != nil {
			t.Fatal(err)
		}
		return items, [3]int64{bag, coin, rev}
	}
	items, stamp := read()
	return func() {
		t.Helper()
		after, current := read()
		if stamp != current || !slices.Equal(items, after) {
			t.Fatal("preview changed persistent state", stamp, current)
		}
	}
}

func fillRings(t *testing.T, d *DB, cid int64, count int) {
	t.Helper()
	for range count {
		if _, err := d.GiveDrop(cid, 1061001, 0, 1, 0); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSatchelPreviewPreservesItems(t *testing.T) {
	d, aid, _, cid, _, _ := vaultFixture(t, t.TempDir())
	c := satchelCatalog(t)
	guardStock(t, d, cid, GemLife, 0, 998)
	guardStock(t, d, cid, RunePowder, BindStarter, 402)
	dust := guardItem(t, d, cid, RunePowder, BindStarter)
	if _, err := d.MoveVault(aid, cid, VaultMove{BoxBag, BoxPersonal, dust.Slot, dust.IID, dust.Rev}); err != nil {
		t.Fatal(err)
	}
	for _, tpl := range []int{2100135, 2100131} {
		if _, err := d.GiveBound(cid, tpl, BindStarter); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.GiveChart(cid, DigSite{"grassland", 23, 12}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.GiveDrop(cid, 1021030, BindStarter, 4, 9); err != nil {
		t.Fatal(err)
	}
	if _, err := d.sql.Exec("UPDATE holding SET slot=47,dur=173,rune1=2000031,rune2=2000032 WHERE cid=? AND tpl=1021030", cid); err != nil {
		t.Fatal(err)
	}
	defer checkUnchanged(t, d, cid)()
	before, err := d.Holdings(cid)
	if err != nil {
		t.Fatal(err)
	}
	first, err := d.PreviewSatchel(cid, c)
	if err != nil || len(first.Items) != len(before) || len(before) != 6 {
		t.Fatal("missing items or vault contamination", first.Items, err)
	}
	anchors := map[int]int{}
	for i, h := range first.Items {
		anchors[h.Tpl] = h.Slot
		if h.Container == BoxBag {
			h.Slot = before[i].Slot
		}
		if h != before[i] {
			t.Fatal("instance data lost", before[i], h)
		}
	}
	if anchors[1021030] != 0 || anchors[2100135] >= anchors[2100131] {
		t.Fatal("old slot 47 or active charm changed", anchors)
	}
	again, err := d.PreviewSatchel(cid, c)
	if err != nil || first.BagRev != again.BagRev || !slices.Equal(first.Items, again.Items) {
		t.Fatal("nondeterministic preview", err)
	}
}

// Five greatswords consume the additional 40 cells in a legacy preview.
func previewSwords(t *testing.T, d *DB, cid int64) {
	t.Helper()
	for range 5 {
		if _, err := d.GiveDrop(cid, 1021001, 0, 1, 0); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSatchelPreviewOverflow(t *testing.T) {
	d, _, _, cid, _, _ := vaultFixture(t, t.TempDir())
	c := satchelCatalog(t)
	previewSwords(t, d, cid)
	fillRings(t, d, cid, 43)
	if _, stored, err := d.PickDrop(cid, FieldDrop{Tpl: 1064067, Grade: 2}); err != nil || !stored {
		t.Fatal("locker setup", stored, err)
	}
	defer checkUnchanged(t, d, cid)()
	if p, err := d.PreviewSatchel(cid, c); err != ErrSpace || p.Items != nil {
		t.Fatal("overflow silently truncated", p.Items, err)
	}
	if _, err := d.PreviewSatchel(-1, c); err != ErrMissing {
		t.Fatal("missing character", err)
	}
}

func TestSatchelPreviewBatch(t *testing.T) {
	d, _, _, cid, _, _ := vaultFixture(t, t.TempDir())
	c := satchelCatalog(t)
	guardStock(t, d, cid, GemLife, 0, 998)
	previewSwords(t, d, cid)
	fillRings(t, d, cid, 38)
	defer checkUnchanged(t, d, cid)()
	p, err := d.PreviewSatchel(cid, c)
	if err != nil {
		t.Fatal(err)
	}
	before := slices.Clone(p.Items)
	gem := FieldDrop{Tpl: GemLife}
	bound := FieldDrop{Tpl: GemLife, Bind: BindStarter}
	if got, err := p.PlanDrops(gem, gem, gem); err != nil || !slices.Equal(got, []int{40, 79, 79}) {
		t.Fatal("expected carry into new stack", got, err)
	}
	if got, err := p.PlanDrops(gem, gem, bound); err != ErrSpace || got != nil {
		t.Fatal("mixed ownership or partial award", got, err)
	}
	for _, tpl := range []int{2100131, 2200012, 1064067} {
		if got, err := p.PlanDrops(FieldDrop{Tpl: tpl}); err != ErrSpace || got != nil {
			t.Fatal("large item in one free cell", tpl, got, err)
		}
	}
	if got, err := p.PlanDrops(FieldDrop{Tpl: FieldChart}); err != ErrRange || got != nil {
		t.Fatal("invalid chart", got, err)
	}
	if !slices.Equal(before, p.Items) {
		t.Fatal("preview consumed its own stacks")
	}
}

func TestSatchelPreviewRejectionAndRetry(t *testing.T) {
	d, _, _, cid, _, _ := vaultFixture(t, t.TempDir())
	c := satchelCatalog(t)
	// Unknown old templates and malformed quantities need manual recovery;
	// never silently skip a row or split an existing stack during migration.
	guardStock(t, d, cid, GemLife, 0, 1000)
	bad := guardItem(t, d, cid, GemLife, 0)
	for _, invalid := range []struct{ tpl, qty int }{{GemLife, 1000}, {9999999, 1}} {
		if _, err := d.sql.Exec("UPDATE holding SET tpl=?,qty=? WHERE iid=?", invalid.tpl, invalid.qty, bad.IID); err != nil {
			t.Fatal(err)
		}
		unchanged := checkUnchanged(t, d, cid)
		if p, err := d.PreviewSatchel(cid, c); err != ErrRange || p.Items != nil {
			t.Fatal("bad legacy item accepted", invalid, err)
		}
		unchanged()
	}
	if _, err := d.sql.Exec("UPDATE holding SET tpl=?,qty=999 WHERE iid=?", GemLife, bad.IID); err != nil {
		t.Fatal(err)
	}
	defer checkUnchanged(t, d, cid)()
	if p, err := d.PreviewSatchel(cid, c); err != nil || len(p.Items) != 2 {
		t.Fatal("failed to retry a repaired item", err)
	}
}

func TestSatchelPreviewStackCompatibility(t *testing.T) {
	d, _, _, cid, _, _ := vaultFixture(t, t.TempDir())
	c := satchelCatalog(t)
	guardStock(t, d, cid, 2100011, BindStarter, 1)
	guardStock(t, d, cid, GemLife, 0, 2)
	if _, err := d.sql.Exec("UPDATE holding SET rune1=2000031 WHERE cid=? AND tpl=?", cid, GemLife); err != nil {
		t.Fatal(err)
	}
	previewSwords(t, d, cid)
	fillRings(t, d, cid, 38)
	defer checkUnchanged(t, d, cid)()
	p, err := d.PreviewSatchel(cid, c)
	if err != nil {
		t.Fatal(err)
	}
	pot := FieldDrop{Tpl: 2100011, Bind: BindStarter}
	if got, err := p.PlanDrops(pot); err != nil || !slices.Equal(got, []int{40}) {
		t.Fatal("field potion should stack", got, err)
	}
	if _, err := p.PlanDrops(FieldDrop{Tpl: GemLife}); err != ErrSpace {
		t.Fatal("item with metadata accepted a plain reward", err)
	}
	if _, err := p.plan(slices.Clone(p.Items), []FieldDrop{pot}, false); err != ErrSpace {
		t.Fatal("a grant without field stacking requires space", err)
	}
}

func TestSatchelPreviewForge(t *testing.T) {
	c := satchelCatalog(t)
	for _, tc := range []struct {
		name               string
		recipe             int64
		stock, qty, powder int
		want               []int
	}{
		{"pair frees two anchors", 521, 2000021, 1, 2, []int{40, 41}},
		{"one stack remains", 521, 2000021, 1, 3, nil},
		{"cloak needs a rectangle", 532, 2000011, 2, 8, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, _, _, cid, _, _ := vaultFixture(t, t.TempDir())
			guardStock(t, d, cid, tc.stock, 0, tc.qty)
			guardStock(t, d, cid, RunePowder, 0, tc.powder)
			if _, _, err := d.GrantCoin(cid, GuardFee); err != nil {
				t.Fatal(err)
			}
			previewSwords(t, d, cid)
			fillRings(t, d, cid, 38)
			defer checkUnchanged(t, d, cid)()
			q, err := d.QuoteGuard(cid, tc.recipe)
			if err != nil {
				t.Fatal("legacy quote", err)
			}
			p, err := d.PreviewSatchel(cid, c)
			if err != nil {
				t.Fatal(err)
			}
			got, err := p.PlanForge(q)
			if !slices.Equal(got, tc.want) || tc.want == nil && err != ErrSpace || tc.want != nil && err != nil {
				t.Fatal("wrong forecast", got, err)
			}
			q.inputs[0].revision++
			if _, err = p.PlanForge(q); err != ErrRevision {
				t.Fatal("stale item", err)
			}
			q.bagRev++
			if _, err = p.PlanForge(q); err != ErrRevision {
				t.Fatal("stale bag", err)
			}
		})
	}
}
