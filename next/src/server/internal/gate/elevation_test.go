package gate

import (
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"reliquia/server/internal/dataspec"
)

func TestElevationDirections(t *testing.T) {
	g := &dataspec.TerrainGrid{W: 96, H: 64, Blocked: make([]bool, 96*64)}
	g.Blocked[22*96+20] = true
	e, err := loadElevation("../../../../settings/terrain3d/royalia.json", g)
	if err != nil {
		t.Fatal(err)
	}
	src := position3{30, 20, 0}
	for _, d := range [][2]int{{0, 4}, {0, -4}, {4, 0}, {-4, 0}, {3, 3}, {3, -3}, {-3, 3}, {-3, -3}, {5, 2}, {-2, -5}} {
		dx, dy := d[0], d[1]
		path, ok := e.route(src, position3{src.x + dx, src.y + dy, 0})
		n := cheb(0, 0, dx, dy)
		if !ok || len(path) != n {
			t.Fatalf("unexpected detour %v: %v", d, path)
		}
		for i, p := range path {
			x := float64(p.x-src.x) + float64(int8(p.offset))/128
			y := float64(p.y-src.y) + float64(int8(p.offset>>8))/128
			f := float64(i+1) / float64(n)
			if math.Abs(x-f*float64(dx)) > .004 || math.Abs(y-f*float64(dy)) > .004 ||
				math.Abs(float64(p.cost*n)-math.Hypot(float64(dx), float64(dy))*cellMilli) > .51*float64(n) {
				t.Fatalf("wrong direction or speed %v: %v", d, path)
			}
		}
	}
	for _, blocked := range [][2]position3{
		{{20, 21, 0}, {21, 22, 0}}, // fixture on one side
		{{45, 31, 0}, {46, 32, 0}}, // cliff
		{{48, 46, 0}, {48, 46, 1}}, // ground to deck
		{{52, 46, 1}, {53, 47, 0}}, // diagonal off deck
	} {
		if _, ok := e.straight(blocked[0], blocked[1], nil); ok {
			t.Fatalf("illegal shortcut %v", blocked)
		}
	}
}

func TestElevationBridge(t *testing.T) {
	g := &dataspec.TerrainGrid{W: 96, H: 64, Blocked: make([]bool, 96*64)}
	e, err := loadElevation("../../../../settings/terrain3d/royalia.json", g)
	if err != nil {
		t.Fatal(err)
	}
	src := position3{48, 46, 0}
	dst := position3{48, 46, 1}
	path, ok := e.route(src, dst)
	if !ok || len(path) < 10 {
		t.Fatalf("invalid route %v", path)
	}
	prev := src
	for _, p := range path {
		cur := position3{p.x, p.y, p.level}
		if prev.x != cur.x && prev.y != cur.y {
			for _, side := range []position3{{prev.x, cur.y, prev.level}, {cur.x, prev.y, prev.level}} {
				if cur.level != prev.level || !slices.Contains(e.edges[prev], side) || !slices.Contains(e.edges[side], cur) {
					t.Fatalf("corner cut %v -> %v", prev, cur)
				}
			}
		} else if !slices.Contains(e.edges[prev], cur) {
			t.Fatalf("invalid transition %v -> %v", prev, cur)
		}
		prev = cur
	}
	if prev != dst {
		t.Fatal(prev)
	}
	for _, p := range []position3{{55, 25, 0}, {48, 28, 1}, {48, 46, 2}} {
		if _, ok := e.route(src, p); ok {
			t.Fatal(p)
		}
	}
	if e.connects(position3{45, 31, 0}, position3{45, 32, 0}) {
		t.Fatal("cliff")
	}
}
func TestElevationInvalid(t *testing.T) {
	g := &dataspec.TerrainGrid{W: 96, H: 64, Blocked: make([]bool, 96*64)}
	for _, row := range []string{
		`{"surface":"deck","rect":[1,1,3,4],"layer":1,"height":1}`,
		`{"surface":"deck","rect":[1,1,3,4],"layer":1,"height":3}`,
		`{"surface":"ramp","rect":[1,1,3,4],"height":0,"slope":[0,0.7]}`,
		`{"surface":"water","rect":[48,28,49,29],"height":0}`,
	} {
		file := filepath.Join(t.TempDir(), "bad.json")
		if err := os.WriteFile(file, []byte("["+row+"]"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadElevation(file, g); err == nil {
			t.Fatal(row)
		}
	}
}
