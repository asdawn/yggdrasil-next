package satchel

import (
	"slices"
	"testing"
)

// Exercise the six catalogue footprints against the enlarged grid. All
// multisets up to 40 cells must fit. Pad the remaining cells with singles.
func TestTidyForClaimAllShapes(t *testing.T) {
	c := catalog(t)
	shapes := []int{1021180, 1011110, 1001100, 1065140, 1043100, 1003140}
	var cases, kept, rescued, refused int
	var next func(int, int, []Item)
	next = func(start, area int, pieces []Item) {
		cases++
		valid := true
		// Include a worn item. Single cells can always fill leftover space.
		items := slices.Clone(pieces)
		for k := area; k < Cells; k++ {
			items = append(items, Item{int64(k + 1), 2000001, Position{Slot: k}})
		}
		items = append(items, Item{101, 1001001, Position{Worn: true, Slot: 1}})
		original := slices.Clone(items)
		old, err := c.Tidy(items)
		if err != nil && err != ErrSpace {
			t.Fatal("fixture", pieces, err)
		}
		got, err := c.TidyBag(items)
		if !slices.Equal(original, items) {
			t.Fatal("changed input", pieces)
		}
		switch {
		case !valid:
			if got != nil || err != ErrSpace || old != nil {
				t.Fatal("impossible layout", pieces, got, err)
			}
			refused++
		case err != nil || len(got) != len(items):
			t.Fatal("lost valid arrangement", pieces, err)
		default:
			if _, err := c.Inspect(got); err != nil {
				t.Fatal("overlap", pieces, err)
			}
			for i, v := range got {
				if v.IID != items[i].IID || v.Tpl != items[i].Tpl || v.Worn != items[i].Worn || v.Worn && v.Slot != items[i].Slot {
					t.Fatal("identity", i, v, items[i])
				}
			}
			if old != nil {
				if !slices.Equal(old, got) {
					t.Fatal("existing layout changed", pieces)
				}
				kept++
			} else {
				repeat, err := c.TidyBag(got)
				if err != nil || !slices.Equal(got, repeat) {
					t.Fatal("second pass changed layout", pieces, err)
				}
				rescued++
			}
		}
		for i := start; i < len(shapes); i++ {
			p, ok := c.Size(shapes[i])
			if !ok {
				t.Fatal("missing shape", shapes[i])
			}
			if used := area + p.W*p.H; used <= 40 {
				next(i, used, append(pieces, Item{int64(area + 1), shapes[i], Position{Slot: area}}))
			}
		}
	}
	next(0, 0, nil)
	t.Logf("cases=%d kept=%d rescued=%d refused=%d", cases, kept, rescued, refused)
	if cases != 5225 || kept+rescued != cases || refused != 0 {
		t.Fatal("shape coverage changed")
	}
}
