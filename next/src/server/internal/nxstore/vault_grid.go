package nxstore

import "reliquia/server/internal/next/satchel"

// Slot is a stable storage identifier. Pack the same ordered IDs as the
// client into an 8x6 page. Old overfull pages are still withdrawable.
func vaultFits(table *satchel.Catalog, contents [VaultSlots]int) bool {
	var cells [VaultSlots]bool
	for _, tpl := range contents {
		if tpl == 0 {
			continue
		}
		size, ok := table.Size(tpl)
		if !ok {
			return false
		}
		placed := false
	try:
		for i := 0; i < VaultSlots; i++ {
			if i%8+size.W > 8 || i/8+size.H > 6 {
				continue
			}
			for y := 0; y < size.H; y++ {
				for x := 0; x < size.W; x++ {
					if cells[i+y*8+x] {
						continue try
					}
				}
			}
			for y := 0; y < size.H; y++ {
				for x := 0; x < size.W; x++ {
					cells[i+y*8+x] = true
				}
			}
			placed = true
			break
		}
		if !placed {
			return false
		}
	}
	return true
}
