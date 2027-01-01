// Package satchel models an 8 by 5 bag. It has no access to player saves.
package satchel

import (
	"fmt"
	"reliquia/server/internal/next/attire"

	"reliquia/server/internal/dataspec"
)

type Size struct{ W, H int }

type piece struct {
	Size
	slot, alt int
}

func (p piece) accepts(slot int) bool {
	return slot > 0 && (slot == p.slot || slot == p.alt)
}

// Catalog derives shapes from the server's item table, never from a request.
// The elven lexicon is separate from items.toml.
type Catalog struct{ items map[int]piece }

func NewCatalog(items []dataspec.NextItem) (Catalog, error) {
	table := make(map[int]piece, len(items)+dataspec.LastCharm-dataspec.FirstElven+1)
	for id := dataspec.FirstElven; id <= dataspec.LastCharm; id++ {
		height := 1
		if id >= dataspec.FirstCharm {
			height = 3
		}
		table[id] = piece{Size: Size{1, height}}
	}
	for _, row := range items {
		size := itemSize(row)
		if row.Slot < 0 || row.Slot > 11 || row.AltSlot < 0 || row.AltSlot > 11 ||
			(row.Kind != 1 && (row.Slot != 0 || row.AltSlot != 0)) {
			return Catalog{}, fmt.Errorf("invalid equipment slot on template %d", row.ID)
		}
		if _, duplicate := table[row.ID]; duplicate || row.ID <= 0 || size.W == 0 {
			return Catalog{}, fmt.Errorf("invalid or duplicate satchel template %d", row.ID)
		}
		table[row.ID] = piece{size, row.Slot, row.AltSlot}
	}
	return Catalog{table}, nil
}

func (c Catalog) Size(tpl int) (Size, bool) {
	p, ok := c.items[tpl]
	return p.Size, ok
}

func itemSize(row dataspec.NextItem) Size {
	switch row.Kind {
	case 2, 3, 4, 6, 7:
		return Size{1, 1}
	case 5:
		return Size{1, 2}
	case 1:
		// Equipment is classified by slot, then by weapon or wing family.
	default:
		return Size{}
	}
	family := attire.Family(row.ID)
	switch row.Slot {
	case 1:
		switch family {
		case 1021, 1023, 1074:
			return Size{2, 4}
		case 1002, 1022:
			return Size{2, 3}
		case 1003, 1005:
			return Size{1, 2}
		case 1001, 1004, 1006, 1090:
			return Size{1, 3}
		}
	case 2:
		switch family {
		case 1011:
			return Size{2, 3}
		case 1012:
			return Size{1, 3}
		case 1013, 1014:
			return Size{2, 2}
		case 1015:
			return Size{1, 2}
		case 1016:
			return Size{1, 1}
		}
	case 3, 5, 7:
		return Size{2, 2}
	case 4, 6:
		return Size{2, 3}
	case 8, 9, 10:
		return Size{1, 1}
	case 11:
		if family == 1065 {
			return Size{3, 2}
		}
		return Size{2, 3}
	}
	return Size{}
}
