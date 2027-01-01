package satchel

import "slices"

// Fallback for conversion previews and older saves. Try alternate placements
// of large pieces, placing equal shapes in anchor order to avoid permutations.
// A budget keeps a deliberately fragmented layout from stalling the server.
func (c Catalog) fitRows(items []Item, order []int) ([]Item, bool) {
	area := 0
	for _, i := range order {
		sz := c.items[items[i].Tpl]
		area += sz.W * sz.H
	}
	if area > Cells {
		return nil, false
	}
	out := slices.Clone(items)
	budget := 20000
	var fit func(int, Grid) bool
	fit = func(j int, g Grid) bool {
		if j == len(order) {
			return true
		}
		i := order[j]
		sz := c.items[items[i].Tpl].Size
		if sz == (Size{1, 1}) {
			for _, idx := range order[j:] {
				at := g.First(sz)
				if at == Auto {
					return false
				}
				g.Place(sz, at)
				out[idx].Slot = at
			}
			return true
		}
		start := 0
		if j > 0 && c.items[items[order[j-1]].Tpl].Size == sz {
			start = out[order[j-1]].Slot + 1
		}
		for at := start; at < Cells && budget > 0; at++ {
			next := g
			if !next.Place(sz, at) {
				continue
			}
			budget--
			out[i].Slot = at
			if fit(j+1, next) {
				return true
			}
		}
		return false
	}
	if !fit(0, Grid{}) {
		return nil, false
	}
	return out, true
}
