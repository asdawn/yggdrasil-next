package gate

import (
	"path/filepath"
	"testing"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/repo"
)

func TestTreasureClues(t *testing.T) {
	pack, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	s := &NxServer{pack: pack}
	for i, routeInfo := range rescueRoutes[1:] {
		city := byte(i + 1)
		a := &actor{mapKey: routeInfo.town, x: boardX, y: boardY - 1}
		if _, _, code := s.chartAction(a, nxstore.Treasure{Done: 1 << i}, nxstore.TreasureTake); code != chartDone {
			t.Fatal("repeat board", code)
		}
		seen := map[[2]int]bool{}
		for trial := 0; trial < 32; trial++ {
			id, sites, status := s.chartAction(a, nxstore.Treasure{}, nxstore.TreasureTake)
			if status != chartOK || id != city {
				t.Fatal("accept", id, sites, status)
			}
			seen[[2]int{sites.ChestX, sites.ChestY}] = true
			q := nxstore.Treasure{City: city, Stage: 1, ChartSites: sites}
			if _, _, status := s.chartAction(a, q, nxstore.TreasureDig); status != chartStage {
				t.Fatal("early dig", status)
			}
			fromX, fromY := 8, 32
			for step := byte(1); step <= 2; step++ {
				q.Stage = step
				x, y := q.Point()
				if step == 1 && (x != sites.StoneX || y != sites.StoneY) || step == 2 && (x != sites.ChestX || y != sites.ChestY) {
					t.Fatal("wrong clue", q)
				}
				if _, ok := route(pack.Terrain[routeInfo.field], fromX, fromY, x-1, y, routeInfo.field); !ok {
					t.Fatal("unreachable", q)
				}
				fromX, fromY = x-1, y
				b := &actor{mapKey: routeInfo.field, x: x - 1, y: y}
				if _, _, status := s.chartAction(b, q, step+1); status != chartOK {
					t.Fatal("interaction", status)
				}
				b.layer = 1
				if _, _, status := s.chartAction(b, q, step+1); status != chartPlace {
					t.Fatal("other layer", status)
				}
				b.layer, b.x = 0, x+3
				if _, _, status := s.chartAction(b, q, step+1); status != chartPlace {
					t.Fatal("remote", status)
				}
				b.x, b.mapKey = x, routeInfo.town
				if _, _, status := s.chartAction(b, q, step+1); status != chartPlace {
					t.Fatal("wrong map", status)
				}
			}
		}
		if len(seen) < 2 {
			t.Fatal("no site variation", routeInfo)
		}
	}
}
