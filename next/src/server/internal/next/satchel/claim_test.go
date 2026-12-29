package satchel

import (
	"slices"
	"testing"
)

// Enumerate all multisets of multi-cell shapes with total area <= 40. A
// legal layout must fit every tall item across the middle row. Four-cell
// heights occupy both rows 1 and 3. Each other multi-cell piece must fit
// one of these rows. Independently try all allocations of widths 1, 2, 3.
func TestTidyForClaimAllShapes(t *testing.T) {
	c := catalog(t)
	shapes := []int{1021180, 1011110, 1001100, 1065140, 1043100, 1003140}
	var cases, kept, rescued, refused int
	var next func(int, int, []Item)
	next = func(start, area int, pieces []Item) {
		cases++
		var widths [4]int
		middle, width := 0, Columns
		for _, v := range pieces {
			p, _ := c.Size(v.Tpl)
			if p.H >= 3 {
				middle += p.W
			}
			if p.H == 4 {
				width -= p.W
			} else {
				widths[p.W]++
			}
		}
		valid := false
		total := widths[1] + 2*widths[2] + 3*widths[3]
		for i := 0; i <= widths[3] && !valid; i++ {
			for j := 0; j <= widths[2] && !valid; j++ {
				for k := 0; k <= widths[1] && !valid; k++ {
					upper := 3*i + 2*j + k
					valid = middle <= Columns && upper <= width && total-upper <= width
				}
			}
		}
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
			if used := area + p.W*p.H; used <= Cells {
				next(i, used, append(pieces, Item{int64(area + 1), shapes[i], Position{Slot: area}}))
			}
		}
	}
	next(0, 0, nil)
	t.Logf("cases=%d kept=%d rescued=%d refused=%d", cases, kept, rescued, refused)
	if cases != 5225 || kept != 3038 || rescued != 55 || refused != 2132 {
		t.Fatal("shape coverage changed")
	}
}
