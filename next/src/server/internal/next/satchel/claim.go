package satchel

import "slices"

// fitRows is a last resort after the two prototype passes. Order is already
// tallest first, then widest, then old anchor. On a five-row grid, pieces
// of height 3 or 4 cross the middle row. Height 4 also needs rows 1 and 3
// (zero-based). Heights 2 and 3 must use at least one of rows 1 and 3.
// Split their widths between those rows after reserving height 4.
func (c Catalog) fitRows(items []Item, order []int) ([]Item, bool) {
	width, middle, total := Columns, 0, 0
	// One witness per reachable top width. Bit zero denotes a valid
	// witness, bit j+1 selects the jth piece. At most 48 anchors exist.
	var top [Columns + 1]uint64
	top[0] = 1
	for j, i := range order {
		p := c.items[items[i].Tpl]
		switch p.H {
		case 4:
			width -= p.W
			if width < 0 {
				return nil, false
			}
		case 2, 3:
			if p.H == 3 {
				middle += p.W
				if middle > width {
					return nil, false
				}
			}
			total += p.W
			if total > 2*width {
				return nil, false
			}
			for x := width; x >= p.W; x-- {
				if top[x] == 0 && top[x-p.W] != 0 {
					top[x] = top[x-p.W] | 1<<(j+1)
				}
			}
		case 1:
			if p.W != 1 {
				return nil, false
			}
		default:
			return nil, false
		}
	}
	used := width
	for top[used] == 0 {
		used--
	}
	// Maximise the top row. What remains must fit the lower one.
	bottom := total - used
	if bottom > width {
		return nil, false
	}
	out := slices.Clone(items)
	var grid Grid
	// Tall groups face opposite corners, so they share no middle cell.
	// Place the shorter bottom pieces before the taller ones, preserving
	// old-anchor order inside each size on both rows.
	left, right := 0, Columns-bottom
	for j, i := range order {
		p := c.items[items[i].Tpl]
		if p.H == 4 || top[used]&(1<<(j+1)) != 0 {
			out[i].Slot = left
			left += p.W
		}
	}
	for h := 2; h <= 3; h++ {
		for j, i := range order {
			p := c.items[items[i].Tpl]
			if p.H == h && top[used]&(1<<(j+1)) == 0 {
				out[i].Slot = (Rows-h)*Columns + right
				right += p.W
			}
		}
	}
	for _, i := range order {
		p := c.items[items[i].Tpl]
		if p.H == 1 {
			out[i].Slot = grid.First(p.Size)
		}
		if !grid.Place(p.Size, out[i].Slot) {
			return nil, false
		}
	}
	return out, true
}
