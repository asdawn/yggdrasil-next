package gate

import (
	"testing"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func TestTravelKeepsPrivateReturn(t *testing.T) {
	for _, kind := range []string{"tower", "maze"} {
		t.Run(kind, func(t *testing.T) {
			s, db, players := mazeFixture(t)
			n := players[0]
			a := n.act
			p, err := db.Discover(a.cid, 3)
			if err != nil {
				t.Fatal(err)
			}
			a.road = p
			if kind == "tower" {
				a.mapKey, a.zoneKey, a.x, a.y = "tower", "tower.camp", 48, 32
				if code := n.towerAction(10); code != 0 || a.climb == nil {
					t.Fatal("enter tower", code)
				}
			} else {
				site := nxstore.DigSite{Map: a.mapKey, X: a.x, Y: a.y}
				s.installEvent(nxstore.MazeEvent{ID: 811, Plan: "07", Site: site, Expires: deadline(time.Now(), true)})
				if code := n.mazeAction(13); code != 0 || a.maze.ID == 0 {
					t.Fatal("enter maze", code)
				}
			}
			board := func() {
				t.Helper()
				var b wire.Builder
				b.U32(1, a.scene)
				b.U8(2, 14)
				b.Q(3, a.bagRev)
				body, err := b.Bytes()
				if err != nil {
					t.Fatal(err)
				}
				n.handleGear(body)
			}
			check := func() {
				t.Helper()
				for len(n.out) > 0 {
					<-n.out
				}
				key, x, y, origin := a.mapKey, a.x, a.y, a.moveOrigin()
				floor, visit := a.climb, a.maze
				before, err := db.Person(a.cid)
				if err != nil {
					t.Fatal(err)
				}
				board()
				after, err := db.Person(a.cid)
				if err != nil || a.mapKey != key || a.x != x || a.y != y || a.climb != floor || a.maze != visit || a.moveOrigin() != origin || before.MapKey != after.MapKey || before.X != after.X || before.Y != after.Y {
					t.Fatalf("moved %s (%d,%d) -> %s (%d,%d), saved %s (%d,%d) -> %s (%d,%d)", key, x, y, a.mapKey, a.x, a.y, before.MapKey, before.X, before.Y, after.MapKey, after.X, after.Y)
				}
				if len(n.out) == 0 {
					t.Fatal("missing phase rejection")
				}
				f, _, err := wire.Decode(<-n.out)
				if err != nil || f.ID != wire.MsgReject {
					t.Fatal("unexpected reply", f.ID, err)
				}
				fields, err := wire.Parse(f.Body)
				code, _ := wire.U16(wire.FieldMap(fields)[3])
				if err != nil || code != contract.CodePhase {
					t.Fatal(code, err)
				}
				if n.offered&contract.BitFieldUI != 0 {
					if len(n.out) != 1 {
						t.Fatal("missing private tip")
					}
					f, _, err := wire.Decode(<-n.out)
					if err != nil || f.ID != wire.MsgText {
						t.Fatal(f.ID, err)
					}
					fields, err := wire.Parse(f.Body)
					name, _ := wire.Str(wire.FieldMap(fields)[5])
					if err != nil || name != "驿站" {
						t.Fatal(name, err)
					}
				}
				if len(n.out) != 0 {
					t.Fatal("unexpected scene update")
				}
			}
			check()
			n.offered &^= contract.BitFieldUI
			check()
			n.offered |= contract.BitFieldUI
			if kind == "tower" {
				a.climb.ready = true
				check()
				if code := n.towerAction(11); code != 0 {
					t.Fatal("tower return", code)
				}
			} else {
				if code := n.mazeAction(14); code != 0 || a.mapKey != "grassland" || a.x != 30 || a.y != 32 {
					t.Fatal("maze return", code)
				}
				a.x, a.y = 8, 32
				n.savePlace()
			}
			board()
			saved, err := db.Person(a.cid)
			if err != nil || a.climb != nil || a.maze.ID != 0 || a.mapKey != "cave" || a.x != 8 || a.y != 32 || saved.MapKey != a.mapKey || saved.X != a.x || saved.Y != a.y {
				t.Fatal("public travel", saved, err)
			}
		})
	}
}
