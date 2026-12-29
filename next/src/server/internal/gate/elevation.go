package gate

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"slices"

	"reliquia/server/internal/dataspec"
)

type position3 struct {
	x, y  int
	level byte
}
type plane3 struct {
	surface        string
	height, dx, dy float64
}
type elevation struct {
	tiles  map[position3]plane3
	edges  map[position3][]position3
	digest string
}

func (p plane3) at(x, y int) float64 { return p.height + p.dx*float64(x) + p.dy*float64(y) }
func (e *elevation) connects(a, b position3) bool {
	pa, pb := e.tiles[a], e.tiles[b]
	if a.level != b.level && pa.surface != "ramp" && pb.surface != "ramp" {
		return false
	}
	x, y := max(a.x, b.x), max(a.y, b.y)
	for i := 0; i < 2; i++ {
		if math.Abs(pa.at(x-a.x, y-a.y)-pb.at(x-b.x, y-b.y)) > .200001 {
			return false
		}
		if a.x == b.x {
			x++
		} else {
			y++
		}
	}
	return true
}

func loadElevation(file string, g *dataspec.TerrainGrid) (*elevation, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var rows []struct {
		Rect    []float64
		Surface string
		Height  *float64
		Slope   []float64
		Layer   float64
	}
	if err = json.Unmarshal(data, &rows); err != nil {
		return nil, err
	}
	if rows == nil || g == nil {
		return nil, fmt.Errorf("missing terrain")
	}
	e := &elevation{tiles: map[position3]plane3{}, edges: map[position3][]position3{}, digest: fmt.Sprintf("%x", sha256.Sum256(data))}
	for i, r := range rows {
		invalid := fmt.Errorf("invalid terrain patch %d", i)
		if r.Height == nil || math.Abs(*r.Height) > 128 || len(r.Rect) != 4 || (r.Layer != 0 && r.Layer != 1) || (r.Layer == 1) != (r.Surface == "deck") {
			return nil, invalid
		}
		switch r.Surface {
		case "stone", "grass", "water", "ramp", "terrace", "deck":
		default:
			return nil, invalid
		}
		if r.Slope == nil {
			r.Slope = []float64{0, 0}
		}
		if len(r.Slope) != 2 || math.Hypot(r.Slope[0], r.Slope[1]) > .5 {
			return nil, invalid
		}
		for _, v := range r.Rect {
			if v != math.Trunc(v) || v < 0 || v > float64(max(g.W, g.H)) {
				return nil, invalid
			}
		}
		x0, y0, x1, y1 := int(r.Rect[0]), int(r.Rect[1]), int(r.Rect[2]), int(r.Rect[3])
		if x1 > g.W || y1 > g.H || x1 <= x0 || y1 <= y0 {
			return nil, invalid
		}
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				c := position3{x, y, byte(r.Layer)}
				if _, exists := e.tiles[c]; exists {
					return nil, invalid
				}
				p := plane3{r.Surface, *r.Height, r.Slope[0], r.Slope[1]}
				p.height = p.at(x-x0, y-y0)
				e.tiles[c] = p
			}
		}
	}
	for y := 0; y < g.H; y++ {
		for x := 0; x < g.W; x++ {
			a := position3{x, y, 0}
			if !g.BlockedAt(x, y) && e.tiles[a].surface != "water" {
				e.edges[a] = nil
			}
			b := position3{x, y, 1}
			if p, exists := e.tiles[b]; exists {
				for i := 0; i < 4; i++ {
					if p.at(i%2, i/2)-e.tiles[a].at(i%2, i/2) < 2 {
						return nil, fmt.Errorf("bridge clearance %v", b)
					}
				}
				e.edges[b] = nil
			}
		}
	}
	for a := range e.edges {
		for _, d := range [][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			for level := byte(0); level <= 1; level++ {
				b := position3{a.x + d[0], a.y + d[1], level}
				if _, ok := e.edges[b]; ok && e.connects(a, b) {
					e.edges[a] = append(e.edges[a], b)
				}
			}
		}
	}
	seen := e.search(position3{48, 28, 0}, position3{-1, -1, 0})
	for _, b := range []position3{{48, 57, 0}, {46, 33, 0}, {50, 28, 0}, {48, 52, 0}} {
		if _, ok := seen[b]; !ok {
			return nil, fmt.Errorf("unreachable station %v", b)
		}
	}
	for b := range e.edges {
		if _, ok := seen[b]; b.level == 1 && !ok {
			return nil, fmt.Errorf("unreachable deck %v", b)
		}
	}
	return e, nil
}
func (e *elevation) search(src, dst position3) map[position3]position3 {
	prev := map[position3]position3{}
	if _, ok := e.edges[src]; !ok {
		return prev
	}
	prev[src] = src
	queue := []position3{src}
	for len(queue) > 0 {
		a := queue[0]
		queue = queue[1:]
		if a == dst {
			break
		}
		for _, b := range e.edges[a] {
			if _, ok := prev[b]; !ok {
				prev[b] = a
				queue = append(queue, b)
			}
		}
	}
	return prev
}
func (e *elevation) straight(src, dst position3, path []moveStep) ([]moveStep, bool) {
	if src.level != dst.level {
		// Only an existing ramp-to-deck edge can change the floor.
		if !slices.Contains(e.edges[src], dst) {
			return path, false
		}
		return append(path, moveStep{x: dst.x, y: dst.y, cost: cellMilli, level: dst.level}), true
	}
	return sampleLine(src.x, src.y, dst.x, dst.y, src.level, path, func(x, y, a, b int) bool {
		return slices.Contains(e.edges[position3{x, y, src.level}], position3{a, b, src.level})
	})
}

func (e *elevation) route(src, dst position3) ([]moveStep, bool) {
	if _, ok := e.edges[dst]; !ok {
		return nil, false
	}
	if path, ok := e.straight(src, dst, nil); ok {
		return path, true
	}
	prev := e.search(src, dst)
	if _, ok := prev[dst]; !ok {
		return nil, false
	}
	// Keep the connected detour, skipping intermediate turns wherever a
	// straight segment is legal. The reverse list starts at the destination.
	var detour []position3
	for p := dst; p != src; p = prev[p] {
		detour = append(detour, p)
	}
	var path []moveStep
	for len(detour) > 0 {
		var ok bool
		for i, p := range detour {
			if path, ok = e.straight(src, p, path); ok {
				src, detour = p, detour[:i]
				break
			}
		}
		if !ok {
			return nil, false
		}
	}
	return path, true
}
