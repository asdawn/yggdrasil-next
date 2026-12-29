package gate

import (
	"testing"
	"time"

	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

// The HUD compares MEMBER.17 to its own SCENE.7. Two floors can share
// the same public scene name while remaining separate for party rewards.
func partyArea(t *testing.T, viewer, member *nxConn, same bool) {
	t.Helper()
	viewer.act.partyNext = 0
	viewer.syncPartyVitals()
	seen := false
	for len(viewer.out) > 0 {
		f, _, err := wire.Decode(<-viewer.out)
		if err != nil {
			t.Fatal(err)
		}
		if f.ID != wire.MsgMember {
			continue
		}
		fs, err := wire.Parse(f.Body)
		if err != nil {
			t.Fatal(err)
		}
		fields := wire.FieldMap(fs)
		cid, _ := qOf(fields, 7)
		if cid != member.act.cid {
			continue
		}
		if seen {
			t.Fatal("duplicate roster")
		}
		seen = true
		area, ok := wire.Str(fields[17])
		if !ok || (area == viewer.act.wireMap()) != same {
			t.Errorf("viewer %q (%q), member %q (%q), same=%t", viewer.act.mapKey, viewer.act.wireMap(), member.act.mapKey, area, same)
		}
		hp, _ := wire.U32(fields[18])
		if member.act.climb != nil || member.roadID != 0 {
			if area != "" || hp != 0 {
				t.Fatal("private member visible", area, hp)
			}
		} else if int(hp) != member.act.hp {
			t.Fatal("party vitals", hp, member.act.hp)
		}
	}
	if !seen {
		t.Fatal("missing party update")
	}
	viewer.act.partyNext = 0
	viewer.syncPartyVitals()
	if len(viewer.out) > 0 {
		t.Fatal("unchanged roster resent")
	}
}

func TestPartyMazeMaps(t *testing.T) {
	s, _, players := mazeFixture(t)
	a, b := players[0], players[1]
	a.noteLocked()
	b.noteLocked()
	joinBossParty(t, s, a.act, b.act)
	for i := 0; i < 2; i++ {
		site := nxstore.DigSite{Map: "grassland", X: 30 + i*12, Y: 32}
		s.installEvent(nxstore.MazeEvent{ID: int64(i + 1), Site: site, Plan: "00", Expires: deadline(time.Now(), true)})
	}
	enter := func(n *nxConn, id int64) {
		t.Helper()
		for len(n.out) > 0 {
			<-n.out
		}
		n.act.x = s.mazes[id].Site.X
		if code := n.mazeAction(13); code != 0 || n.act.maze.ID != id {
			t.Fatal("entry", code, n.act.maze)
		}
		if area, _ := wire.Str(leapFrame(t, n, wire.MsgScene)[7]); area != "maze" {
			t.Fatal("scene", area)
		}
	}
	check := func(same bool) {
		t.Helper()
		partyArea(t, a, b, same)
		partyArea(t, b, a, same)
		// A hit recorded just before a floor change must not allow the
		// public map alias to turn into cross-instance XP.
		hit := landHit{level: a.act.level, hits: attackers{a.act.cid: {job: a.act.job}, b.act.cid: {job: b.act.job}}}
		var shares xpShares
		s.killXP(a.act, hit, &shares)
		if (shares[b.act.cid] > 0) != same {
			t.Fatal("party XP", a.act.mapKey, b.act.mapKey, shares)
		}
	}
	enter(a, 1)
	check(false)
	enter(b, 1)
	s.pushParty(a.act.cid)
	check(true)
	if code := b.mazeAction(14); code != 0 {
		t.Fatal(code)
	}
	enter(b, 2)
	check(false)
	if code := b.mazeAction(14); code != 0 {
		t.Fatal(code)
	}
	enter(b, 1)
	check(true)
	s.mazes[1].Cleared = 1
	for _, n := range []*nxConn{a, b} {
		n.act.x, n.act.y = mazeGoalX, mazeGoalY
		if code := n.mazeAction(13); code != 0 || n.act.maze.Floor != 2 {
			t.Fatal("floor", code, n.act.maze)
		}
		check(n == b)
	}
}

func TestPartyTempleMap(t *testing.T) {
	s, _, players := mazeFixture(t)
	a, b := players[0], players[1]
	joinBossParty(t, s, a.act, b.act)
	for _, n := range players {
		n.act.mapKey = "sands"
		if !n.enterTemple(moveStep{x: noaX, y: noaY}) || n.act.mapKey != noaMap {
			t.Fatal("temple")
		}
	}
	partyArea(t, a, b, true)
	partyArea(t, b, a, true)
}

func TestPartyTowerMaps(t *testing.T) {
	s, _, players := mazeFixture(t)
	a, b := players[0], players[1]
	joinBossParty(t, s, a.act, b.act)
	for _, n := range players {
		n.act.mapKey = "tower"
		n.act.changeFloor(0)
		n.noteLocked()
	}
	partyArea(t, a, b, true)
	if code := a.towerAction(10); code != 0 {
		t.Fatal("tower", code)
	}
	partyArea(t, a, b, false)
	partyArea(t, b, a, false)
	if code := a.towerAction(11); code != 0 {
		t.Fatal("leave", code)
	}
	partyArea(t, a, b, true)
	partyArea(t, b, a, true)
}
