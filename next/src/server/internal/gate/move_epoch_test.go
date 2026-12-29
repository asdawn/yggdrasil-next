package gate

import (
	"testing"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func sceneOrigin(t *testing.T, n *nxConn) uint32 {
	t.Helper()
	fs, err := wire.Parse(sceneBody(n, n.act, 0))
	if err != nil {
		t.Fatal(err)
	}
	origin, ok := wire.U32(wire.FieldMap(fs)[43])
	if ok != (n.offered&contract.BitFieldUI != 0) || ok && origin == 0 {
		t.Fatal("wrong field origin", ok, origin)
	}
	return origin
}

func fieldMove(t *testing.T, n *nxConn, mode byte, x, y int, source uint32) {
	t.Helper()
	fieldMoveAtPace(t, n, mode, x, y, source, 0)
}

func fieldMoveAtPace(t *testing.T, n *nxConn, mode byte, x, y int, source uint32, pace byte) {
	t.Helper()
	var req wire.Builder
	req.U32(1, n.act.scene)
	req.U32(2, n.act.seq+1)
	req.U8(3, mode)
	req.U8(4, 0)
	req.U16(5, uint16(4*x+2))
	req.U16(6, uint16(4*y+2))
	req.U32(7, 0)
	if pace != 0 {
		req.U8(8, pace)
	}
	if source != 0 {
		req.U32(10, source)
	}
	body, err := req.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	n.onMove(body)
}

func TestDelayedMoveAfterCrossing(t *testing.T) {
	_, _, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.mapKey, a.zoneKey, a.x, a.y = "royalia", "royalia.center", 48, 56
	n.noteLocked()
	n.writeSnapshot()
	old := sceneOrigin(t, n)
	fieldMove(t, n, 2, 48, 57, old)
	for i := 0; i < cellMilli/stepMilli; i++ {
		n.step()
	}
	if a.mapKey != "grassland" || a.x != 8 || a.y != 32 {
		t.Fatal("failed to cross gate", a.mapKey, a.x, a.y)
	}
	// The second click was sent while the client still showed the old gate.
	origin := sceneOrigin(t, n)
	if origin == old {
		t.Fatal("gate did not invalidate the previous map")
	}
	queued := len(n.out)
	fieldMove(t, n, 2, 48, 57, old)
	if a.seq != 2 || len(a.path) != 0 || len(n.out) != queued {
		t.Fatal("stale gate click started a walk in the new map", a.mapKey, a.seq, len(a.path))
	}
	fieldMove(t, n, 2, 10, 32, origin)
	if len(a.path) != 2 {
		t.Fatal("current click did not start movement", a.path)
	}
	a.casting = true
	fieldMove(t, n, 4, 8, 32, old)
	fieldMove(t, n, 2, 48, 57, old)
	if a.seq != 5 || len(a.path) != 2 || !a.casting || len(n.out) != queued {
		t.Fatal("stale inputs cancelled a new route or cast", a.seq, a.path)
	}
	a.casting = false
	for i := 0; i < cellMilli/stepMilli; i++ {
		n.step()
	}
	if a.x != 9 || a.y != 32 || sceneOrigin(t, n) != origin {
		t.Fatal("ordinary movement changed map revision")
	}
	fieldMove(t, n, 4, 9, 32, origin)
	if a.path != nil {
		t.Fatal("fresh stop ignored")
	}
	// A previous-generation PC still advertises BitFieldUI but has no tag 10.
	fieldMove(t, n, 2, 10, 32, 0)
	if a.seq != 7 || len(a.path) != 1 {
		t.Fatal("legacy movement rejected")
	}
	n.offered &^= contract.BitFieldUI
	fieldMove(t, n, 4, 9, 32, sceneOrigin(t, n))
	if a.seq != 8 || a.path != nil {
		t.Fatal("legacy stop rejected")
	}
}

func TestInvalidMovementOrigin(t *testing.T) {
	for _, wide := range []bool{false, true} {
		var req wire.Builder
		req.U32(1, 1)
		req.U32(2, 1)
		req.U8(3, 4)
		req.U8(4, 0)
		req.U16(5, 0)
		req.U16(6, 0)
		req.U32(7, 0)
		if wide {
			req.U32(10, 0)
		} else {
			req.U16(10, 1)
		}
		body, err := req.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		if _, _, _, _, _, _, _, _, ok := moveFields(body); ok {
			t.Fatal("malformed movement origin accepted")
		}
	}
}

func TestDelayedMoveAfterReturn(t *testing.T) {
	s, _, players := mazeFixture(t)
	n := players[0]
	a := n.act
	p := nxstore.DigSite{Map: "grassland", X: a.x, Y: a.y}
	s.installEvent(nxstore.MazeEvent{ID: 1, Site: p, Plan: "0", Expires: deadline(time.Now(), true)})
	before := sceneOrigin(t, n)
	if n.mazeAction(13) != 0 || a.maze.Floor != 1 {
		t.Fatal("maze entry")
	}
	inside := sceneOrigin(t, n)
	if before == inside || n.mazeAction(14) != 0 || a.maze.ID != 0 || sceneOrigin(t, n) == inside {
		t.Fatal("private instance did not change movement context")
	}
	// Returning to the very same map and tile cannot revive an old click.
	fieldMove(t, n, 2, 32, 32, before)
	if a.x != p.X || a.y != p.Y || a.path != nil {
		t.Fatal("old field click revived after a maze visit")
	}
	before = sceneOrigin(t, n)
	n.hurt(a.maxHP * 4)
	after := sceneOrigin(t, n)
	if a.returns != 1 || before == after || !campAt(a.mapKey, a.x, a.y) {
		t.Fatal("death failed to advance the movement origin")
	}
	fieldMove(t, n, 2, p.X, p.Y, before)
	if a.path != nil {
		t.Fatal("old click sent the revived player back into danger")
	}
	fieldMove(t, n, 2, p.X, p.Y, after)
	if len(a.path) == 0 {
		t.Fatal("fresh click rejected after revival")
	}
	n.relocate(gateLink{"tower", 48, 32})
	lobby := sceneOrigin(t, n)
	a.changeFloor(1)
	floor := sceneOrigin(t, n)
	a.changeFloor(2)
	if lobby == floor || sceneOrigin(t, n) == floor {
		t.Fatal("tower floor reused movement origin")
	}
	fieldMove(t, n, 2, 6, 6, floor)
	if a.path != nil {
		t.Fatal("old tower movement accepted")
	}
	before = sceneOrigin(t, n)
	n.hurt(a.maxHP * 4)
	if a.climb != nil || a.returns != 2 || sceneOrigin(t, n) != before+1 {
		t.Fatal("tower defeat must change movement origin once")
	}
}
