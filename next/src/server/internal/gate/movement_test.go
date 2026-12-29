package gate

import (
	"math"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/next/progress"
)

func TestFieldStraightAndCorners(t *testing.T) {
	g := &dataspec.TerrainGrid{W: 24, H: 24, Blocked: make([]bool, 24*24)}
	for _, d := range [][2]int{{8, 3}, {-8, -3}, {3, -8}, {-3, 8}, {1, 1}, {7, -7}, {0, 8}, {5, 0}} {
		x, y := d[0], d[1]
		path, ok := route(g, 10, 10, 10+x, 10+y, "royalia")
		n := cheb(0, 0, x, y)
		if !ok || len(path) != n || path[n-1].offset != 0 {
			t.Fatal("bad destination", d, path)
		}
		for i, s := range path {
			fx := float64(s.x-10) + float64(int8(s.offset))/128
			fy := float64(s.y-10) + float64(int8(s.offset>>8))/128
			if math.Abs(fx-float64(x*(i+1))/float64(n)) > 0.004 || math.Abs(fy-float64(y*(i+1))/float64(n)) > 0.004 {
				t.Fatal("stair step", d, i, s)
			}
			if math.Abs(float64(s.cost*n)-math.Hypot(float64(x), float64(y))*cellMilli) > float64(n)*0.51 {
				t.Fatal("speed", d, s)
			}
		}
	}
	g.Blocked[10*24+11] = true
	if _, ok := movementGrid(g, "royalia").straight(10, 10, 11, 11, nil); ok {
		t.Fatal("cut past a fixture")
	}
	g.Blocked[11*24+10] = true
	g.Blocked[9*24+10] = true
	g.Blocked[10*24+9] = true
	if _, ok := route(g, 10, 10, 11, 11, "royalia"); ok {
		t.Fatal("escaped a closed corner")
	}
}

func TestRouteGridBounds(t *testing.T) {
	// The only way across this wall is outside the map. A taller or wider
	// test grid must not let a route use cells in an unassigned zone.
	for _, tc := range []struct {
		key  string
		w, h int
	}{{"royalia", 96, 64}, {"grassland", 576, 128}, {"maze0_1", 64, 48}} {
		g := &dataspec.TerrainGrid{W: tc.w + 1, H: tc.h, Blocked: make([]bool, (tc.w+1)*tc.h)}
		for x := 0; x < tc.w; x++ {
			g.Blocked[3*g.W+x] = true
		}
		if _, ok := route(g, tc.w-2, 2, tc.w-2, 4, tc.key); ok {
			t.Fatal("detour left map", tc.key)
		}
		if _, ok := route(g, tc.w-2, 2, tc.w, 2, tc.key); ok {
			t.Fatal("accepted out-of-map destination", tc.key)
		}
		g.Blocked[3*g.W+tc.w-1] = false
		if _, ok := route(g, tc.w-2, 2, tc.w-2, 4, tc.key); !ok {
			t.Fatal("ignored open passage", tc.key)
		}

		g = &dataspec.TerrainGrid{W: tc.w, H: tc.h + 1, Blocked: make([]bool, tc.w*(tc.h+1))}
		for y := 0; y < tc.h; y++ {
			g.Blocked[y*g.W+5] = true
		}
		if _, ok := route(g, 4, tc.h-1, 6, tc.h-1, tc.key); ok {
			t.Fatal("detour crossed southern edge", tc.key)
		}
	}
}

func TestRouteGridFrontier(t *testing.T) {
	w, h, _ := dataspec.PublicMapSize("wasteland")
	g := &dataspec.TerrainGrid{W: w, H: h, Blocked: make([]bool, w*h)}
	view := movementGrid(g, "wasteland")
	if !view.covered {
		t.Fatal("complete field should cover all slots")
	}
	path, ok := view.detour(0, 0, w-1, h-1)
	if !ok || len(path) != w+h-2 {
		t.Fatal("cross-map path", len(path), ok)
	}
	for i, cell := range path {
		want := [2]int{min(w-1, i+1), max(0, i+2-w)}
		if cell != want {
			t.Fatalf("search order changed at %d: got %v want %v", i, cell, want)
		}
	}
}

func TestLevelRefill(t *testing.T) {
	for _, job := range []int{1, 2, 3, contract.HeroJob} {
		a := actor{job: job, sex: 1, level: 1, hp: 3, mp: 2}
		if a.setTraining(progress.Training{Level: 1}) || a.hp != 3 || a.mp != 2 {
			t.Fatal("healed without level")
		}
		if !a.setTraining(progress.Training{Level: 3}) || a.hp != a.maxHP || a.mp != a.maxMP || a.hp <= 3 || a.mp <= 2 {
			t.Fatalf("job %d: %d/%d, %d/%d", job, a.hp, a.maxHP, a.mp, a.maxMP)
		}
	}
}
