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
	digest string
	w, h   int
	ids    []uint32
	nodes  []elevationNode
}

// The ground and deck can share coordinates, but never a node. ID 0
// means absent, both in the immutable graph and in each search's parents.
type elevationNode struct {
	cell position3
	next [8]uint32 // four directions, each with up to two destination layers
}

func (e *elevation) id(p position3) uint32 {
	if p.x < 0 || p.x >= e.w || p.y < 0 || p.y >= e.h || p.level > 1 {
		return 0
	}
	return e.ids[(int(p.level)*e.h+p.y)*e.w+p.x]
}

func (e *elevation) linked(a, b position3) bool {
	i, j := e.id(a), e.id(b)
	return i != 0 && j != 0 && slices.Contains(e.nodes[i].next[:], j)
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
	// Reserve one ID per layer and cell, plus zero for missing links.
	const maxCells = min(math.MaxInt32, math.MaxInt/2)
	if g.W < 1 || g.H < 1 || g.W > maxCells/g.H || len(g.Blocked) != g.W*g.H {
		return nil, fmt.Errorf("invalid terrain dimensions %dx%d", g.W, g.H)
	}
	e := &elevation{tiles: map[position3]plane3{}, digest: fmt.Sprintf("%x", sha256.Sum256(data)), w: g.W, h: g.H}
	decks := 0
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
		if r.Layer == 1 {
			decks += (x1 - x0) * (y1 - y0)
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
	e.ids = make([]uint32, 2*g.W*g.H)
	e.nodes = make([]elevationNode, 1, 1+g.W*g.H+decks)
	add := func(p position3) {
		e.ids[(int(p.level)*e.h+p.y)*e.w+p.x] = uint32(len(e.nodes))
		e.nodes = append(e.nodes, elevationNode{cell: p})
	}
	for y := 0; y < g.H; y++ {
		for x := 0; x < g.W; x++ {
			a := position3{x, y, 0}
			if !g.BlockedAt(x, y) && e.tiles[a].surface != "water" {
				add(a)
			}
			b := position3{x, y, 1}
			if p, exists := e.tiles[b]; exists {
				for i := 0; i < 4; i++ {
					if p.at(i%2, i/2)-e.tiles[a].at(i%2, i/2) < 2 {
						return nil, fmt.Errorf("bridge clearance %v", b)
					}
				}
				add(b)
			}
		}
	}
	for i := 1; i < len(e.nodes); i++ {
		node := &e.nodes[i]
		a := node.cell
		n := 0
		for _, d := range [][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			for level := byte(0); level <= 1; level++ {
				b := position3{a.x + d[0], a.y + d[1], level}
				if j := e.id(b); j != 0 && e.connects(a, b) {
					node.next[n] = j
					n++
				}
			}
		}
	}
	seen := e.search(e.id(position3{48, 28, 0}), 0)
	for _, b := range []position3{{48, 57, 0}, {46, 33, 0}, {50, 28, 0}, {48, 52, 0}} {
		if seen[e.id(b)] == 0 {
			return nil, fmt.Errorf("unreachable station %v", b)
		}
	}
	for i := 1; i < len(e.nodes); i++ {
		if b := e.nodes[i].cell; b.level == 1 && seen[i] == 0 {
			return nil, fmt.Errorf("unreachable deck %v", b)
		}
	}
	return e, nil
}

// Keep only two breadth-first frontiers. The order of the links above
// determines which of two equal-length detours wins. A zero destination
// requests the full flood used to validate stations and decks on load.
func (e *elevation) search(src, dst uint32) []uint32 {
	prev := make([]uint32, len(e.nodes))
	if src == 0 {
		return prev
	}
	prev[src] = src
	queue, next := make([]uint32, 1, 192), make([]uint32, 0, 192)
	queue[0] = src
	for len(queue) > 0 {
		for _, a := range queue {
			if a == dst {
				return prev
			}
			for _, b := range e.nodes[a].next {
				if b == 0 {
					break
				}
				if prev[b] == 0 {
					prev[b] = a
					next = append(next, b)
				}
			}
		}
		queue, next = next, queue[:0]
	}
	return prev
}

func (e *elevation) straight(src, dst position3, path []moveStep) ([]moveStep, bool) {
	if src.level != dst.level {
		// Only an existing ramp-to-deck edge can change the floor.
		if !e.linked(src, dst) {
			return path, false
		}
		return append(path, moveStep{x: dst.x, y: dst.y, cost: cellMilli, level: dst.level}), true
	}
	return sampleLine(src.x, src.y, dst.x, dst.y, src.level, path, func(x, y, a, b int) bool {
		return e.linked(position3{x, y, src.level}, position3{a, b, src.level})
	})
}

func (e *elevation) route(src, dst position3) ([]moveStep, bool) {
	from, to := e.id(src), e.id(dst)
	if from == 0 || to == 0 {
		return nil, false
	}
	path, ok := e.straight(src, dst, nil)
	if ok {
		return path, true
	}
	prev := e.search(from, to)
	if prev[to] == 0 {
		return nil, false
	}
	// Keep the connected detour, skipping intermediate turns wherever a
	// straight segment is legal. The reverse list starts at the destination.
	detour := make([]uint32, 0, 128)
	for p := to; p != from; p = prev[p] {
		detour = append(detour, p)
	}
	for len(detour) > 0 {
		var ok bool
		for i, id := range detour {
			p := e.nodes[id].cell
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
