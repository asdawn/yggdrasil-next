package gate

import (
	"path/filepath"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/repo"
	"reliquia/server/internal/sim/road"
	"testing"
)

func TestBellDestinations(t *testing.T) {
	pack, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	for action, pt := range chapterStops {
		a := actor{x: pt.toX, y: pt.toY, mapKey: pt.toMap}
		if !atChapterStop(&a, action) {
			t.Fatal(action)
		}
		a.x += 3
		if atChapterStop(&a, action) {
			t.Fatal("remote action", action)
		}
		x, y, goal := 48, 28, pt.toY-1
		if pt.toMap == "grassland" {
			x, y = 8+pt.toX/dataspec.FieldWidth*dataspec.FieldWidth, 32
			if action == road.Deliver {
				goal = pt.toY
			}
		}
		if x == pt.toX && goal == y {
			continue
		}
		if _, ok := route(pack.Terrain[pt.toMap], x, y, pt.toX, goal, pt.toMap); !ok {
			t.Fatal("no route", action, pt)
		}
	}
	if atChapterStop(&actor{x: 27, y: 35, mapKey: "cave"}, road.Forge) {
		t.Fatal("cross map")
	}
}
