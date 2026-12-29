package gate

import (
	"path/filepath"
	"testing"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/repo"
)

func TestFieldWaypoints(t *testing.T) {
	pack, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	for name, points := range map[string][]int{"grassland": {5, 183, 200, 375, 392, 570}, "cave": {5, 183}} {
		for i, x := range points {
			if !campAt(name, x, 32) {
				t.Fatal("unsafe stop", name, x)
			}
			for _, dir := range []int{-1, 1} {
				j := i + dir
				if j < 0 || j >= len(points) {
					continue
				}
				goal := points[j]
				path, ok := route(pack.Terrain[name], x, 32, goal, 32, name)
				if !ok || len(path) == 0 || path[len(path)-1].x != goal || path[len(path)-1].y != 32 {
					t.Fatal("blocked walking route", name, x, goal)
				}
			}
		}
	}
}

func TestFixtureRoutes(t *testing.T) {
	pack, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	s := &NxServer{pack: pack}
	for key, points := range map[string][][2]int{
		"royalia":   {{43, 29}, {42, 30}, {51, 28}, {27, 35}, {43, 53}, {44, 53}, {43, 54}, {48, 44}, {53, 30}, {45, 55}, {69, 20}, {47, 57}, {49, 57}},
		"grassland": {{31, 32}, {32, 32}, {416, 32}, {183, 34}, {8, 35}, {181, 33}, {394, 33}},
		"cave":      {{8, 35}, {183, 34}},
	} {
		for _, p := range points {
			x, y := p[0], p[1]
			a, b := s.landing(key, x, y)
			if s.walkable(key, x, y) || !s.walkable(key, a, b) || cheb(x, y, a, b) > 3 {
				t.Fatalf("%s %v landing (%d,%d)", key, p, a, b)
			}
			if _, ok := route(s.terrain(key), a, b, x, y, key); ok {
				t.Fatal("accepted blocked destination", key, p)
			}
		}
	}
	for _, r := range []gateLink{{"royalia", 48, 44}, {"royalia", 43, 53}, {"grassland", 32, 32}} {
		x, y := r.toX, r.toY
		path, ok := route(s.terrain(r.toMap), x-3, y, x+3, y, r.toMap)
		cost := 0
		for _, step := range path {
			cost += step.cost
		}
		if !ok || cost <= 6*cellMilli {
			t.Fatal("missing detour", r)
		}
		for _, p := range path {
			if !s.walkable(r.toMap, p.x, p.y) {
				t.Fatal("walked through fixture", r, p)
			}
		}
	}
}

func TestOpenFieldCrossings(t *testing.T) {
	pack, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	s := &NxServer{pack: pack}
	for from, dest := range map[gateLink]gateLink{
		{"royalia", 48, 57}:    {"grassland", 8, 32},
		{"grassland", 3, 30}:   {"royalia", 48, 52},
		{"grassland", 572, 34}: {"cave", 8, 32},
		{"cave", 3, 32}:        {"grassland", 567, 32},
	} {
		got, ok := walkExit(from.toMap, from.toX, from.toY)
		if !ok || got != dest || !s.walkable(from.toMap, from.toX, from.toY) || !s.walkable(got.toMap, got.toX, got.toY) {
			t.Fatalf("broken crossing %v -> %v", from, got)
		}
		if _, auto := walkExit(got.toMap, got.toX, got.toY); auto {
			t.Fatal("arrival loops back through an exit", got)
		}
	}
	for _, y := range []int{8, 23, 42, 55, 86, 117} {
		path, ok := route(pack.Terrain["grassland"], 5, y, 570, y, "grassland")
		if !ok || len(path) != 565 {
			t.Fatalf("artificial seam on the plain at y=%d", y)
		}
	}
	if _, ok := walkExit("royalia", 48, 55); ok {
		t.Fatal("the expedition staging point must remain in town")
	}
}
