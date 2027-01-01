package satchel

import (
	"cmp"
	"errors"
	"slices"
)

const (
	Columns = 10
	Rows    = 8
	Cells   = Columns * Rows
	Auto    = -1 // Zero is the upper left cell.
)

var (
	ErrInvalid = errors.New("invalid satchel layout or move")
	ErrSpace   = errors.New("no contiguous space in satchel")
)

// Grid is a value. Copying it is enough to try a group of placements.
type rowMask [Rows]uint16
type Grid struct{ used rowMask }

func (s Size) mask(at int) (m rowMask) {
	if at < 0 || at >= Cells || s.W <= 0 || s.H <= 0 || s.W > Columns-at%Columns || s.H > Rows-at/Columns {
		return
	}
	for y := 0; y < s.H; y++ {
		m[at/Columns+y] = (1<<s.W - 1) << (at % Columns)
	}
	return
}

func (g *Grid) remove(mask rowMask) {
	for y, bits := range mask {
		g.used[y] &^= bits
	}
}

func (g *Grid) Place(size Size, at int) bool {
	mask := size.mask(at)
	if mask == (rowMask{}) {
		return false
	}
	for y, bits := range mask {
		if g.used[y]&bits != 0 {
			return false
		}
	}
	for y, bits := range mask {
		g.used[y] |= bits
	}
	return true
}

func (g Grid) First(size Size) int {
	for at := 0; at < Cells; at++ {
		if g.Place(size, at) {
			return at
		}
	}
	return Auto
}

// Worn positions use equipment slots 1..11. Bag slots are top-left anchors.
type Position struct {
	Worn bool
	Slot int
}

// An Item represents one physical instance or one entire stack.
type Item struct {
	IID int64
	Tpl int
	Position
}

// Inspect validates the entire placement, including hidden cells of each item.
func (c Catalog) Inspect(items []Item) (Grid, error) {
	return c.inspect(items, false)
}

func (c Catalog) inspect(items []Item, anchorsOnly bool) (Grid, error) {
	var grid Grid
	seen := make(map[int64]bool, len(items))
	var equipped [12]bool
	var anchors [Cells+1]bool // Allow the old single-cell bag as input to Tidy.
	for _, it := range items {
		p, known := c.items[it.Tpl]
		if !known || it.IID <= 0 || seen[it.IID] {
			return Grid{}, ErrInvalid
		}
		seen[it.IID] = true
		switch {
		case it.Worn:
			if !p.accepts(it.Slot) || it.Slot >= len(equipped) || equipped[it.Slot] {
				return Grid{}, ErrInvalid
			}
			equipped[it.Slot] = true
		case anchorsOnly:
			if it.Slot < 0 || it.Slot >= len(anchors) || anchors[it.Slot] {
				return Grid{}, ErrInvalid
			}
			anchors[it.Slot] = true
		case !grid.Place(p.Size, it.Slot):
			return Grid{}, ErrInvalid
		}
	}
	return grid, nil
}

// Tidy previews a legacy 48-slot bag. Never drop an item, rotate it,
// reorder the input slice or return a partly filled layout.
func (c Catalog) Tidy(items []Item) ([]Item, error) {
	return c.tidy(items, false)
}

// TidyBag sorts an active bag, optionally including one locker item.
// Keep the two prototype layouts whenever either fits, including ties.
func (c Catalog) TidyBag(items []Item) ([]Item, error) {
	return c.tidy(items, true)
}

func (c Catalog) tidy(items []Item, exact bool) ([]Item, error) {
	if _, err := c.inspect(items, true); err != nil {
		return nil, err
	}
	var order []int
	for i, it := range items {
		if !it.Worn {
			order = append(order, i)
		}
	}
	// Preserve successful area-first layouts. A second, empty grid lets
	// narrow weapons stand together before short armour fills their columns.
	for _, tallestFirst := range []bool{false, true} {
		slices.SortFunc(order, func(i, j int) int {
			a, b := c.items[items[i].Tpl], c.items[items[j].Tpl]
			tie := cmp.Compare(items[i].Slot, items[j].Slot)
			if tallestFirst {
				return cmp.Or(cmp.Compare(b.H, a.H), cmp.Compare(b.W, a.W), tie)
			}
			return cmp.Or(cmp.Compare(b.W*b.H, a.W*a.H), cmp.Compare(b.H, a.H), tie)
		})
		if out, ok := c.pack(items, order); ok {
			return out, nil
		}
	}
	if exact {
		if out, ok := c.fitRows(items, order); ok {
			return out, nil
		}
	}
	return nil, ErrSpace
}

func (c Catalog) pack(items []Item, order []int) ([]Item, bool) {
	out := slices.Clone(items)
	var grid Grid
	for _, i := range order {
		size := c.items[out[i].Tpl].Size
		at := grid.First(size)
		if !grid.Place(size, at) {
			return nil, false
		}
		out[i].Slot = at
	}
	return out, true
}

// SwapBag exchanges two exact anchors. No auto-placement is allowed: even
// the smaller item must fit where the larger one used to start (and vice
// versa). Validate before vacating either rectangle, then reserve both.
func (c Catalog) SwapBag(items []Item, source, target int64) ([]Item, error) {
	grid, err := c.Inspect(items)
	if err != nil || source == target {
		return nil, ErrInvalid
	}
	i, j := -1, -1
	for k, h := range items {
		if h.Worn {
			continue
		}
		switch h.IID {
		case source:
			i = k
		case target:
			j = k
		}
	}
	if i < 0 || j < 0 {
		return nil, ErrInvalid
	}
	a, b := items[i], items[j]
	s, t := c.items[a.Tpl].Size, c.items[b.Tpl].Size
	grid.remove(s.mask(a.Slot))
	grid.remove(t.mask(b.Slot))
	if !grid.Place(s, b.Slot) || !grid.Place(t, a.Slot) {
		return nil, ErrSpace
	}
	out := slices.Clone(items)
	out[i].Slot, out[j].Slot = b.Slot, a.Slot
	return out, nil
}

// Move previews geometry only. The caller still owns all rules about class,
// level, binding, item revisions and whether a character may change gear.
func (c Catalog) Move(items []Item, iid int64, to Position) ([]Item, error) {
	grid, err := c.Inspect(items)
	if err != nil {
		return nil, err
	}
	src := -1
	var worn [12]int // one-based indices
	for i, it := range items {
		if it.IID == iid {
			src = i
		}
		if it.Worn {
			worn[it.Slot] = i + 1
		}
	}
	if src < 0 {
		return nil, ErrInvalid
	}
	out := slices.Clone(items)
	from := items[src].Position
	p := c.items[items[src].Tpl]
	if !from.Worn {
		grid.remove(p.mask(from.Slot))
	}
	if !to.Worn {
		if to.Slot == Auto {
			to.Slot = grid.First(p.Size)
		}
		if !grid.Place(p.Size, to.Slot) {
			return nil, ErrSpace
		}
	} else {
		if to.Slot == Auto {
			to.Slot = p.slot
			if p.alt != 0 && worn[p.slot] != 0 && worn[p.alt] == 0 {
				to.Slot = p.alt
			}
		}
		if !p.accepts(to.Slot) || to.Slot >= len(worn) {
			return nil, ErrInvalid
		}
		if old := worn[to.Slot] - 1; old >= 0 && old != src {
			replaced := c.items[items[old].Tpl]
			if from.Worn {
				if !replaced.accepts(from.Slot) {
					return nil, ErrInvalid
				}
			} else if !grid.Place(replaced.Size, from.Slot) {
				from.Slot = grid.First(replaced.Size)
				if from.Slot == Auto {
					return nil, ErrSpace
				}
			}
			out[old].Position = from
		}
	}
	out[src].Position = to
	return out, nil
}
