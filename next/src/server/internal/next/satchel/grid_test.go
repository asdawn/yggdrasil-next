package satchel

import (
	"crypto/sha256"
	"fmt"
	"math"
	"math/bits"
	"path/filepath"
	"slices"
	"testing"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/repo"
)

func catalog(t *testing.T) Catalog {
	t.Helper()
	pack, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewCatalog(pack.Items)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestPrototypeCatalog(t *testing.T) {
	c := catalog(t)
	ids := make([]int, 0, len(c.items))
	for id := range c.items {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	h := sha256.New()
	for _, id := range ids {
		s, ok := c.Size(id)
		if !ok || s.mask(0) == (rowMask{}) {
			t.Fatal("missing template", id)
		}
		fmt.Fprintf(h, "%d,%d,%d\n", id, s.W, s.H)
	}
	// PC next/doc/hud/satchel/grid.js size(id,slot,kind), including the
	// 36 elven entries. Sorted by numeric template ID with LF line endings.
	const want = "6fcbe31fd37241363f0944a7e0197ef7b8251e1430bd0cff6be09a130193d792"
	if got := fmt.Sprintf("%x", h.Sum(nil)); got != want || len(ids) != 7920 {
		t.Fatal("PC and server templates differ", len(ids), got)
	}
	if _, ok := c.Size(1); ok {
		t.Fatal("unknown template was assigned a cell")
	}
	for _, invalid := range []dataspec.NextItem{
		{Kind: 1, ID: 9990001, Slot: 1}, {Kind: 2, ID: 1, AltSlot: 12},
		{Kind: 4, ID: dataspec.FirstElven},
	} {
		if _, err := NewCatalog([]dataspec.NextItem{invalid}); err == nil {
			t.Fatal("invalid catalog", invalid)
		}
	}
}

func TestFootprints(t *testing.T) {
	for size, count := range map[Size]int{
		{1, 1}: 80, {1, 2}: 40, {1, 3}: 20, {2, 2}: 20, {2, 3}: 10, {2, 4}: 10, {3, 2}: 12,
	} {
		for at := -1; at <= Cells; at++ {
			var g Grid
			valid := at >= 0 && at%Columns+size.W <= Columns && at/Columns+size.H <= Rows
			if g.Place(size, at) != valid {
				t.Fatalf("size %v at %d", size, at)
			}
			if !valid {
				if g.used != (rowMask{}) {
					t.Fatal("failed placement changed grid")
				}
				continue
			}
			n := 0
			for _, row := range g.used {
				n += bits.OnesCount16(row)
			}
			if n != size.W*size.H {
				t.Fatal(size, at, g)
			}
			for y := range size.H {
				for x := range size.W {
					if g.Place(Size{1, 1}, at+y*Columns+x) {
						t.Fatal("covered cell accepted", size, at, x, y)
					}
				}
			}
		}
		var g Grid
		for i := range count {
			at := g.First(size)
			if !g.Place(size, at) {
				t.Fatal("early exhaustion", size, i)
			}
		}
		if g.First(size) != Auto {
			t.Fatal("excess capacity", size)
		}
	}
	for _, s := range []Size{{}, {-1, 1}, {1, Rows + 1}, {Columns + 1, 1}, {math.MaxInt, 1}} {
		if s.mask(0) != (rowMask{}) || s.mask(math.MaxInt) != (rowMask{}) {
			t.Fatal("invalid shape or anchor", s)
		}
	}
}

func TestTidyLegacyBag(t *testing.T) {
	c := catalog(t)
	items := []Item{
		{1, 2000001, Position{false, 47}}, {2, 1065140, Position{false, 0}},
		{3, 1064067, Position{false, 46}}, {4, 1002001, Position{false, 1}},
		{5, 1021030, Position{false, 8}}, {6, 1090002, Position{true, 4}},
	}
	// Equal area prefers height, then the old slot (not IID or slice order).
	before := slices.Clone(items)
	got, err := c.Tidy(items)
	if err != nil || !slices.Equal(items, before) {
		t.Fatal("unexpected change to legacy bag", err)
	}
	for i, want := range []int{9, 6, 4, 2, 0, 4} {
		if got[i].Slot != want || got[i].IID != items[i].IID || got[i].Worn != items[i].Worn {
			t.Fatal("placement order", got)
		}
	}
	if _, err = c.Inspect(got); err != nil {
		t.Fatal(err)
	}
	var full []Item
	for i := range 48 {
		full = append(full, Item{int64(i + 1), 1021030, Position{false, i}})
	}
	before = slices.Clone(full)
	if out, err := c.Tidy(full); err != ErrSpace || out != nil || !slices.Equal(full, before) {
		t.Fatal("partial legacy migration", out, err)
	}
	for _, invalid := range []int{0, Auto, Cells + 1} {
		full[1].Slot = invalid
		if out, err := c.Tidy(full[:2]); err != ErrInvalid || out != nil {
			t.Fatal("invalid legacy anchors", invalid, out, err)
		}
	}
}

func TestTidyExactEighty(t *testing.T) {
	c := catalog(t)
	// Both passes could place this pair. The successful area-first layout wins.
	pair := []Item{{1, 1001001, Position{false, 0}}, {2, 1031001, Position{false, 1}}}
	if first, err := c.Tidy(pair); err != nil || first[0].Slot != 2 || first[1].Slot != 0 {
		t.Fatal("tallest-first replaced a successful layout", first, err)
	}
	// A mixed 40-cell load and 40 single cells fill exactly eight rows.
	templates := []int{1021030, 1064067, 1064067, 1031001, 1031001, 1001001, 1001001,
		2000001, 2000002, 2000003, 2000004, 2000005, 2000006}
	for range 40 {
		templates = append(templates, 2000001)
	}
	items := make([]Item, len(templates))
	for slot, tpl := range templates {
		items[slot] = Item{int64(100 - slot), tpl, Position{false, slot}}
	}
	before := slices.Clone(items)
	out, err := c.Tidy(items)
	if err != nil || !slices.Equal(before, items) {
		t.Fatal("could not place the exact-fit inventory", err)
	}
	for i, slot := range []int{0, 2, 4, 6, 8, 26, 27, 28, 29, 32, 33, 34, 35} {
		if out[i].Slot != slot {
			t.Fatal("fallback order", i, out)
		}
	}
	grid, err := c.Inspect(out)
	if err != nil || grid.First(Size{1, 1}) != Auto {
		t.Fatal("unused space or overlap", err)
	}
}

func TestMoveAndSwap(t *testing.T) {
	c := catalog(t)
	items := []Item{
		{1, 1021030, Position{true, 1}}, {2, 1001001, Position{false, 9}},
		{3, 1061002, Position{true, 8}}, {4, 1061003, Position{false, 20}},
	}
	before := slices.Clone(items)
	// The old two-cell-wide weapon cannot go back into column nine.
	got, err := c.Move(items, 2, Position{true, 1})
	if err != nil || got[0].Position != (Position{false, 1}) || got[1].Position != (Position{true, 1}) {
		t.Fatal("weapon fallback", got, err)
	}
	if !slices.Equal(items, before) {
		t.Fatal("changed source on success")
	}
	got, err = c.Move(got, 4, Position{true, Auto})
	if err != nil || got[3].Position != (Position{true, 9}) {
		t.Fatal("empty ring slot", got, err)
	}
	got, err = c.Move(got, 3, Position{true, 9})
	if err != nil || got[2].Slot != 9 || got[3].Slot != 8 {
		t.Fatal("swap rings", got, err)
	}
	// Prefer the newly vacated rectangle over the first free cell.
	got, err = c.Move(got, 1, Position{true, 1})
	if err != nil || got[1].Position != (Position{false, 1}) {
		t.Fatal("weapon return", got, err)
	}
	got, err = c.Move(got, 3, Position{false, 0})
	if err != nil || got[2].Position != (Position{false, 0}) {
		t.Fatal("explicit top left", got, err)
	}
	if _, err = c.Inspect(got); err != nil {
		t.Fatal(err)
	}
	for _, dst := range []Position{{true, 4}, {false, 0}, {false, 9}, {false, Cells}} {
		if out, err := c.Move(items, 1, dst); err == nil || out != nil || !slices.Equal(items, before) {
			t.Fatal("invalid destination", dst, out, err)
		}
	}
}

func TestSwapBagGeometry(t *testing.T) {
	c := catalog(t)
	representative := map[Size]int{}
	for id, p := range c.items {
		if old := representative[p.Size]; old == 0 || id < old {
			representative[p.Size] = id
		}
	}
	// Independent rectangle check over every valid pair, including the
	// layouts where both pieces fit individually but overlap after swapping.
	legal := func(a Size, x int, b Size, y int) bool {
		ax, ay, bx, by := x%Columns, x/Columns, y%Columns, y/Columns
		return ax+a.W <= Columns && ay+a.H <= Rows && bx+b.W <= Columns && by+b.H <= Rows &&
			(ax+a.W <= bx || bx+b.W <= ax || ay+a.H <= by || by+b.H <= ay)
	}
	var pass, reject int
	for a, first := range representative {
		for b, second := range representative {
			for i := range Cells {
				for j := range Cells {
					if !legal(a, i, b, j) {
						continue
					}
					before := [2]Item{{11, first, Position{Slot: i}}, {22, second, Position{Slot: j}}}
					items := before
					got, err := c.SwapBag(items[:], 11, 22)
					if items != before {
						t.Fatal("changed source")
					}
					if legal(a, j, b, i) {
						pass++
						if err != nil || len(got) != 2 || got[0].Slot != j || got[1].Slot != i || got[0].IID != 11 || got[1].IID != 22 {
							t.Fatal("missed swap", before, got, err)
						}
					} else {
						reject++
						if err != ErrSpace || got != nil {
							t.Fatal("invalid swap", before, got, err)
						}
					}
				}
			}
		}
	}
	t.Logf("%d shapes, %d allowed, %d rejected", len(representative), pass, reject)
	items := []Item{{1, 1001001, Position{Slot: 0}}, {2, 1061002, Position{Slot: 1}}, {3, 1061003, Position{Slot: 11}}, {4, 1001001, Position{true, 1}}}
	if out, err := c.SwapBag(items, 1, 2); out != nil || err != ErrSpace {
		t.Fatal("third item", out, err)
	}
	for _, other := range []int64{1, 4, 5} {
		if out, err := c.SwapBag(items, 1, other); out != nil || err != ErrInvalid {
			t.Fatal("duplicate, worn or missing", other, out, err)
		}
	}
}

func TestFragmentedBag(t *testing.T) {
	c := catalog(t)
	items := []Item{{100, 1032001, Position{true, 4}}}
	for i := range Cells / 2 {
		items = append(items, Item{int64(i + 1), 2000001, Position{false, 2 * i}})
	}
	before := slices.Clone(items)
	if got, err := c.Move(items, 100, Position{false, Auto}); err != ErrSpace || got != nil || !slices.Equal(items, before) {
		t.Fatal("fragmented placement", got, err)
	}
	for _, corrupt := range []Item{
		{100, 2000001, Position{false, 1}}, {999, 0, Position{false, 1}},
		{999, 1032001, Position{false, 1}}, {999, 1032001, Position{true, 4}},
	} {
		if _, err := c.Inspect(append(items, corrupt)); err != ErrInvalid {
			t.Fatal("invalid row", corrupt, err)
		}
	}
	// Equipping the narrow blade would leave no rectangle for the old sword.
	items[0] = Item{100, 1021030, Position{true, 1}}
	items = append(items, Item{101, 1005001, Position{false, 1}})
	before = slices.Clone(items)
	if out, err := c.Move(items, 101, Position{true, 1}); err != ErrSpace || out != nil || !slices.Equal(before, items) {
		t.Fatal("failed replacement changed bag or outfit", out, err)
	}
	if out, err := c.Move(items, 999, Position{false, 3}); err != ErrInvalid || out != nil {
		t.Fatal("missing source instance", out, err)
	}
}

func TestExplicitZeroAndAutomaticUnequip(t *testing.T) {
	c := catalog(t)
	items := []Item{{1, 2000001, Position{false, 0}}, {2, 1061001, Position{true, 8}}}
	if out, err := c.Move(items, 2, Position{false, 0}); err != ErrSpace || out != nil {
		t.Fatal("explicit cell zero treated as auto", out, err)
	}
	out, err := c.Move(items, 2, Position{false, Auto})
	if err != nil || out[1].Position != (Position{false, 1}) {
		t.Fatal("expected automatic placement in cell one", out, err)
	}
	// A bag move may overlap its own old cells, not other items' cells.
	items[1] = Item{2, 1064067, Position{false, 1}}
	out, err = c.Move(items, 2, Position{false, 2})
	if err != nil || out[1].Slot != 2 {
		t.Fatal("overlap with own rectangle", out, err)
	}
	items[1].Slot = 0
	if out, err := c.Move(items, 2, Position{false, 2}); err != ErrInvalid || out != nil {
		t.Fatal("corrupt source layout accepted", out, err)
	}
}
