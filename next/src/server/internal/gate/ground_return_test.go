package gate

import (
	"testing"
	"time"

	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

// A page replaces all rows. No packet and an empty page have different
// meanings for a client that retains its scene through a camp return.
func expectGroundPages(t *testing.T, n *nxConn, counts ...byte) {
	t.Helper()
	for len(n.out) != 0 {
		f, _, err := wire.Decode(<-n.out)
		if err != nil {
			t.Fatal(err)
		}
		if f.ID != wire.MsgGroundList {
			continue
		}
		fields, err := wire.Parse(f.Body)
		if err != nil {
			t.Fatal(err)
		}
		row := wire.FieldMap(fields)
		scene, _ := wire.U32(row[1])
		key, _ := wire.Str(row[2])
		count, ok := u8(row[3])
		if scene != n.act.scene || key != n.act.wireMap() || !ok || len(counts) == 0 || count != counts[0] {
			t.Fatalf("unexpected ground page %d %s %d, want %v", scene, key, count, counts)
		}
		counts = counts[1:]
	}
	if len(counts) > 0 {
		t.Fatal("missing ground page(s)", counts)
	}
}

func TestCampReturnGroundList(t *testing.T) {
	for _, tc := range []string{"field", "maze", "nearby", "expired", "empty"} {
		t.Run(tc, func(t *testing.T) {
			s, _, p := mazeFixture(t)
			n := p[0]
			a := n.act
			if tc == "maze" {
				s.installEvent(nxstore.MazeEvent{ID: 1, Site: nxstore.DigSite{Map: a.mapKey, X: a.x, Y: a.y}, Plan: "0", Expires: deadline(time.Now(), true)})
				if code := n.mazeAction(13); code != 0 {
					t.Fatal(code)
				}
				a.x, a.y = mazeGoalX, mazeGoalY
			} else if tc == "nearby" {
				a.x = 16
			}
			x, y, key, origin := a.x, a.y, a.mapKey, a.moveOrigin()
			if tc != "empty" {
				s.spawnGround(groundItem{MapKey: key, Owner: a.cid, Tpl: 1001001, X: x, Y: y}, 0)
				n.step()
				expectGroundPages(t, n, 1)
				if tc == "expired" {
					s.ground = nil
				}
			}
			n.hurt(5000)
			if key != a.mapKey || origin == a.moveOrigin() || a.returns != 1 {
				t.Fatal("expected a return on the same map")
			}
			n.step()
			if tc == "nearby" || tc == "empty" {
				expectGroundPages(t, n)
			} else {
				expectGroundPages(t, n, 0)
				if tc != "expired" {
					a.x, a.y = x, y
					n.sendGroundLocked()
					expectGroundPages(t, n, 1)
				}
			}
			n.sendGroundLocked()
			expectGroundPages(t, n)
		})
	}
}

func TestWellReturnGroundList(t *testing.T) {
	s, _, p := mazeFixture(t)
	n := p[0]
	a := n.act
	a.x = 8
	s.spawnGround(groundItem{MapKey: a.mapKey, Owner: a.cid, Tpl: 1001001, X: 16, Y: a.y}, 0)
	n.step()
	expectGroundPages(t, n, 1)
	n.enterRoad(false, true, false)
	if n.roadID == 0 {
		t.Fatal("well entry failed")
	}
	n.step()
	expectGroundPages(t, n)
	var b wire.Builder
	b.U32(1, a.scene)
	b.U32(2, n.roadID)
	b.U32(3, 1)
	b.U32(4, 0)
	b.U8(5, 128)
	body, _ := b.Bytes()
	n.handleRoadInput(body)
	if n.roadID != 0 {
		t.Fatal("well exit failed")
	}
	n.step()
	expectGroundPages(t, n, 1)
	n.sendGroundLocked()
	expectGroundPages(t, n)
}

func TestGroundListAfterLiveReselect(t *testing.T) {
	s, _, p := mazeFixture(t)
	n, peer := p[0], p[1]
	a := n.act
	var req wire.Builder
	req.Q(2, 0)
	req.Q(4, a.cid)
	req.U8(6, 0)
	body, err := req.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	refresh := func(counts ...byte) {
		t.Helper()
		before := a.batch
		if !n.selectPlayer(body) || n.act != a || a.batch <= before {
			t.Fatal("expected a live scene refresh")
		}
		n.step()
		expectGroundPages(t, n, counts...)
		n.sendGroundLocked()
		expectGroundPages(t, n)
	}
	refresh()
	drop := s.spawnGround(groundItem{MapKey: a.mapKey, X: a.x, Y: a.y, Owner: peer.act.cid, Tpl: 1001001}, -partyFreeTicks)
	n.sendGroundLocked()
	expectGroundPages(t, n, 1)
	refresh(1)
	if _, code := s.takeGround(drop.ID, drop.Rev, peer.act.cid, 0, a.mapKey, a.x, a.y, 0); code != 0 {
		t.Fatal("other player pickup", code)
	}
	// The refresh races ahead of the next four-tick ground poll. The
	// client keeps its old row until it receives an explicit empty page.
	refresh(0)
	refresh()
}
