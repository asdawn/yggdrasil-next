package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/directory"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/wire"
)

func TestPeerLifeCycle(t *testing.T) {
	s, db, p := mazeFixture(t)
	source, viewer := p[0], p[1]
	a := source.act
	aid, cid := source.aid, a.cid
	a.eid = 1
	a.outfit.Offhand = 1011001
	source.noteLocked()
	current := directory.PeerEID(a.scene)
	read := func(expect uint32, kind byte) {
		t.Helper()
		fields := leapFrame(t, viewer, wire.MsgEntity)
		id, _ := wire.U32(fields[7])
		who, _ := qOf(fields, 16)
		k, _ := u8(fields[8])
		if id != expect || who != cid || k != kind {
			t.Fatalf("expected %d %d %d, got %d %d %d", expect, cid, kind, id, who, k)
		}
		if kind == 0 {
			if fields[10].Val != nil || fields[11].Val != nil || fields[35].Val != nil || fields[36].Val != nil {
				t.Fatal("private state on removal")
			}
			return
		}
		sex, ok := u8(fields[35])
		if !ok || int(sex) != a.sex {
			t.Fatal("sex dropped on movement", sex)
		}
	}
	change := func(m string) {
		a.mapKey = m
		a.zoneKey = zoneAt(m, a.x, a.y)
		source.noteLocked()
		s.fan(source)
	}
	s.fan(source)
	read(current, 1)
	viewer.writeSnapshot()
	read(current, 1)
	a.sex = 2
	s.fan(source)
	read(current, 1)
	a.sex = 1
	change("royalia")
	read(current, 0)
	change("grassland")
	read(current, 1)
	source.disconnected()
	read(current, 0)
	reconnect := func(id uint64, take byte) *nxConn {
		t.Helper()
		n := &nxConn{s: s, aid: aid, conn: id, offered: contract.SupportedCaps, out: make(chan []byte, 500)}
		s.conns[id] = n
		var req wire.Builder
		req.Q(2, 0)
		req.Q(4, cid)
		req.U8(6, take)
		body, _ := req.Bytes()
		if !n.selectPlayer(body) || n.act == nil {
			t.Fatal("selection", id)
		}
		n.mu.Lock()
		n.stopTickLocked()
		n.mu.Unlock()
		if n.act.eid != 1 {
			t.Fatal("self actor changed", n.act.eid)
		}
		return n
	}
	source = reconnect(3, 1)
	a = source.act
	read(current, 1)
	// A live handoff can restore a different public return map. Viewers
	// on the previous map must be notified, not just those at destination.
	if err := db.SavePlace(cid, "royalia", 48, 28, 0, 100); err != nil {
		t.Fatal(err)
	}
	old := source
	source = reconnect(4, 1)
	a = source.act
	if a.mapKey != "royalia" || old.act != nil {
		t.Fatal("takeover", a.mapKey)
	}
	read(current, 0)
	old.disconnected()
	change("grassland")
	read(current, 1)
	var leave wire.Builder
	leave.Q(3, cid)
	body, _ := leave.Bytes()
	if !source.leavePlayer(body) {
		t.Fatal("normal logout")
	}
	read(current, 0)
	source = reconnect(5, 0)
	a = source.act
	next := directory.PeerEID(a.scene)
	if next == current {
		t.Fatal("old scene reused after logout")
	}
	read(next, 1)
	viewer.offered &^= contract.BitFormation
	s.fan(source)
	oldFormat := leapFrame(t, viewer, wire.MsgEntity)
	id, _ := wire.U32(oldFormat[7])
	if id != next || oldFormat[16].Val != nil || oldFormat[35].Val != nil || oldFormat[36].Val != nil {
		t.Fatal("unnegotiated extension", id)
	}
	viewer.offered |= contract.BitFormation
	passive := &nxConn{s: s, aid: aid, conn: 6, offered: contract.SupportedCaps &^ contract.BitCombat, out: make(chan []byte, 500)}
	s.conns[6] = passive
	var selectOnly wire.Builder
	selectOnly.Q(2, 0)
	selectOnly.Q(4, cid)
	selectOnly.U8(6, 1)
	body, _ = selectOnly.Bytes()
	if !passive.selectPlayer(body) || passive.act != nil || len(s.dir.Seen(viewer.act.cid)) != 0 {
		t.Fatal("non-combat takeover still visible")
	}
	read(next, 0)
	source.disconnected()
	passive.disconnected()
}

func TestPeerNotMonster(t *testing.T) {
	n := leapFixture(t)
	s, a := n.s, n.act
	s.mobs = []night.MobActor{leapMob(a.x+1, a.y)}
	before := s.mobs[0].HP
	if h := s.strikeOne(a, night.B, 0, false, directory.PeerEID(s.conns[2].act.scene)); h.dmg != 0 || h.eid != 0 || s.mobs[0].HP != before {
		t.Fatal("public ID redirected to mob", h)
	}
	if h := s.strikeOne(a, night.B, 0, false, 1); h.dmg <= 0 || h.eid != 1 || s.mobs[0].HP >= before {
		t.Fatal("actual mob not hit", h)
	}
}
