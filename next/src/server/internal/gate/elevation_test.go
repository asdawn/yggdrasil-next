package gate

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/wire"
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
				if cur.level != prev.level || !e.linked(prev, side) || !e.linked(side, cur) {
					t.Fatalf("corner cut %v -> %v", prev, cur)
				}
			}
		} else if !e.linked(prev, cur) {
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

	for _, badGrid := range []*dataspec.TerrainGrid{
		{W: 96, H: 64, Blocked: make([]bool, 96*64-1)},
		{W: math.MaxInt, H: 2},
	} {
		if _, err := loadElevation("../../../../settings/terrain3d/royalia.json", badGrid); err == nil {
			t.Fatal("invalid grid dimensions")
		}
	}
}

func TestElevationIndex(t *testing.T) {
	g := atlasPack(t).Terrain["royalia"]
	e, err := loadElevation("../../../../settings/terrain3d/royalia.json", g)
	if err != nil {
		t.Fatal(err)
	}
	for y := -1; y <= g.H; y++ {
		for x := -1; x <= g.W; x++ {
			for level := byte(0); level <= 2; level++ {
				p := position3{x, y, level}
				ground := level == 0 && !g.BlockedAt(x, y) && e.tiles[p].surface != "water"
				deck := level == 1 && e.tiles[p].surface == "deck"
				id := e.id(p)
				if (id != 0) != (ground || deck) || id != 0 && e.nodes[id].cell != p {
					t.Fatal("invalid or aliased node", p, id)
				}
				if id == 0 {
					continue
				}
				// Equal-length detours must preserve the original order
				// (+X, -X, +Y, -Y) and try ground before deck.
				var want [8]uint32
				n := 0
				for _, dir := range [][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
					for z := byte(0); z <= 1; z++ {
						q := position3{x + dir[0], y + dir[1], z}
						if dst := e.id(q); dst != 0 && e.connects(p, q) {
							want[n] = dst
							n++
						}
					}
				}
				if got := e.nodes[id].next; got != want {
					t.Fatal("invalid links", p, got, want)
				}
			}
		}
	}
}

func TestElevationTakeoverOnDeck(t *testing.T) {
	s, db, players := mazeFixture(t)
	e, err := loadElevation("../../../../settings/terrain3d/royalia.json", s.terrainRoyalia())
	if err != nil {
		t.Fatal(err)
	}
	s.elevation = e
	n := players[0]
	a := n.act
	a.mapKey, a.zoneKey, a.x, a.y = "royalia", "royalia.center", 48, 46
	// The destination is directly above the player. They must use the
	// ramp and return to the same coordinates on the upper level.
	var move wire.Builder
	move.U32(1, a.scene)
	move.U32(2, a.seq+1)
	move.U8(3, 2)
	move.U8(4, 0)
	move.U16(5, 4*48+2)
	move.U16(6, 4*46+2)
	move.U32(7, 0)
	move.U8(9, 1)
	move.U32(10, a.moveOrigin())
	body, err := move.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	n.onMove(body)
	if len(a.path) != 21 {
		t.Fatal("ramp route", a.path)
	}
	for ticks := 0; len(a.path) > 0 && ticks < 200; ticks++ {
		n.step()
	}
	p, err := db.Person(a.cid)
	if err != nil || p.MapKey != "royalia" || p.Layer != 1 || p.X != 48 || p.Y != 46 {
		t.Fatal("saved bridge position", p, err)
	}
	next := &nxConn{s: s, aid: n.aid, conn: 3, offered: n.offered, out: make(chan []byte, 256)}
	s.track(next)
	var req wire.Builder
	req.Q(2, 0)
	req.Q(4, a.cid)
	req.U8(6, 1)
	body, err = req.Bytes()
	if err != nil || !next.selectPlayer(body) {
		t.Fatal("takeover", err)
	}
	next.mu.Lock()
	defer next.mu.Unlock()
	next.stopTickLocked()
	if b := next.act; b == nil || b.mapKey != p.MapKey || b.layer != p.Layer || b.x != p.X || b.y != p.Y {
		t.Fatal("did not restore the deck")
	}
	scene := leapFrame(t, next, wire.MsgScene)
	level, ok := u8(scene[25])
	digest, _ := wire.Str(scene[26])
	if !ok || level != 1 || digest != e.digest {
		t.Fatal("wrong scene", level, digest)
	}
}
