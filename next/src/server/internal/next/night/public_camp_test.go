package night

import (
	"testing"

	"reliquia/server/internal/dataspec"
)

func TestCampBoundariesByZone(t *testing.T) {
	for _, ox := range []int{0, fieldWidth, fieldWidth * 3} {
		m := Encounter("grassland.farm", "guard", 'M', 10, 0, false, ox+14, 29)
		for _, center := range []int{ox + 8, ox + dataspec.EastCamp} {
			for dx := -6; dx <= 6; dx++ {
				for dy := -6; dy <= 6; dy++ {
					if m.publicCamp(center+dx, 32+dy) != (cheb(dx, dy, 0, 0) <= 5) {
						t.Fatal("public camp extent", ox, center, dx, dy)
					}
				}
			}
		}
		if m.allowed(ox+13, 29, nil) || !m.allowed(ox+14, 29, nil) {
			t.Fatal("outdoor chase entered camp")
		}
	}
	for _, zone := range []string{"tower.f01", "tower.f10", "maze.test"} {
		m := Encounter(zone, "guard", 'M', 10, 0, false, 14, 29)
		for x := 7; x <= 13; x++ {
			for y := 27; y <= 37; y++ {
				if !m.allowed(x, y, nil) {
					t.Fatal("ghost camp", zone, x, y)
				}
			}
		}
		if m.allowed(13, 29, func(x, y int) bool { return true }) || m.allowed(1, 29, nil) {
			t.Fatal("wall or leash bypass", zone)
		}
	}
}
