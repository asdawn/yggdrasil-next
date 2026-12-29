package m0

import (
	"fmt"
	"net"
	"strings"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/wire"
)

func TestRunIsolation(t *testing.T) {
	db, dir := openDB(t)
	srv := listen(t, mustPack(t), dir)
	defer srv.Close()
	type peer struct {
		net.Conn
		cid        int64
		scene, seq uint32
	}
	// readFrame keys unread TCP bytes by connection. Use one stable identity
	// through handshake, world entry, and subsequent sequence changes.
	var players [5]*peer
	for i := range players {
		c := &peer{Conn: dial(t, srv.Addr())}
		defer c.Close()
		helloOffer(t, c, contract.SupportedCaps)
		name := fmt.Sprintf("team%d", i+1)
		writeRead(t, c, wire.MsgReg, authBody(name, "secret"))
		readFrame(t, c)
		job := 1 + i%3
		sex := 2
		if job == 2 {
			sex = 1
		}
		r := writeRead(t, c, wire.MsgCreate, createBody(fmt.Sprintf("%032x", i+1), name, 1, sex, sex, job))
		cid := fieldQ(t, r.Body, 6)
		if err := db.SavePlace(cid, "royalia", 48, 55, 0, 0); err != nil {
			t.Fatal(err)
		}
		pr := writeRead(t, c, wire.MsgSelect, selectBody(cid, 0, false))
		waitCell(t, c, 48, 55)
		c.cid, c.scene = cid, fieldU32(t, pr.Body, 5)
		players[i] = c
	}
	a := players[0]
	party := func(p *peer, verb byte, target int64) {
		writeFrame(t, p, wire.MsgParty, 1, partyBody(p.scene, verb, target))
	}
	party(a, 1, 0)
	waitMember(t, a, a.cid, 1)
	for _, p := range players[1:] {
		party(a, 2, p.cid)
		waitMember(t, p, p.cid, 2)
		party(p, 3, 0)
		waitMember(t, p, p.cid, 1)
	}
	enter := func(i int) {
		p := players[i]
		p.seq++
		writeFrame(t, p, wire.MsgInteract, 1, roadEntry(p.scene, p.seq, 2))
	}
	for i := 4; i >= 3; i-- {
		enter(0)
		waitCode(t, a, contract.CodeFull)
		if _, ok := dir.PlaceOf(a.cid); !ok {
			t.Fatal("oversize departure moved player")
		}
		p := players[i]
		party(p, 5, 0)
		waitMember(t, p, p.cid, 0)
	}
	enter(0)
	first := waitID(t, a, wire.MsgRoadView)
	id := fieldU32(t, first.Body, 2)
	if !strings.HasPrefix(fieldStr(t, first.Body, 9), "3,") {
		t.Fatal("not waiting")
	}
	if _, ok := dir.PlaceOf(a.cid); ok {
		t.Fatal("private participant received public shares")
	}
	enter(1)
	enter(2)
	enter(3)
	outsider := players[3]
	solo := waitID(t, outsider, wire.MsgRoadView)
	otherID := fieldU32(t, solo.Body, 2)
	if id == otherID || fieldMap(t, solo.Body)[6].Tag != 0 {
		t.Fatal("solo room merged")
	}
	// Cross-room requests must neither move the other group nor grant a tool.
	writeFrame(t, outsider, wire.MsgRoadInput, 1, roadKeys(outsider.scene, id, 1, 1, 16))
	writeFrame(t, outsider, wire.MsgRoadTool, 1, toolRequest(outsider.scene, id, 1))
	waitCode(t, outsider, contract.CodeScene)
	active := func(p *peer) wire.Frame {
		for i := 0; i < 80; i++ {
			f := waitID(t, p, wire.MsgRoadView)
			if fieldU32(t, f.Body, 2) != id {
				t.Fatal("wrong room")
			}
			if _, ok := fieldMap(t, f.Body)[7]; ok {
				return f
			}
		}
		t.Fatal("group never started")
		return wire.Frame{}
	}
	f := active(a)
	header := fieldStr(t, f.Body, 4)
	if !strings.HasPrefix(header, "aim,39,240,") {
		t.Fatal("not a fresh start", header)
	}
	for _, p := range players[1:3] {
		frame := active(p)
		if fieldU32(t, frame.Body, 3) != fieldU32(t, f.Body, 3) || fieldStr(t, frame.Body, 4) != header {
			t.Fatal("divergent world clock")
		}
		for tag := byte(5); tag <= 7; tag++ {
			if fieldStr(t, frame.Body, tag) != fieldStr(t, f.Body, tag) {
				t.Fatal("divergent party")
			}
		}
	}
	tick := fieldU32(t, f.Body, 3)
	writeFrame(t, a, wire.MsgRoadInput, 1, roadKeys(a.scene, id, 1, tick, 16))
	for {
		frame := waitID(t, a, wire.MsgRoadView)
		if strings.HasPrefix(fieldStr(t, frame.Body, 4), "aim,") && strings.Split(fieldStr(t, frame.Body, 4), ",")[2] == "233" {
			break
		}
		if fieldU32(t, frame.Body, 3) > tick+15 {
			t.Fatal("warrior attack missing")
		}
	}
	for i := 0; i < 5; i++ {
		frame := waitID(t, outsider, wire.MsgRoadView)
		if fieldU32(t, frame.Body, 2) != otherID || strings.Split(fieldStr(t, frame.Body, 4), ",")[2] != "240" {
			t.Fatal("damage crossed rooms")
		}
	}
	for _, p := range players[:4] {
		room := id
		if p.cid == outsider.cid {
			room = otherID
		}
		writeFrame(t, p, wire.MsgRoadInput, 1, roadKeys(p.scene, room, 2, tick, 128))
		waitID(t, p, wire.MsgRoadExit)
		waitCell(t, p, 48, 55)
		if mk, ok := dir.PlaceOf(p.cid); !ok || mk != "royalia" {
			t.Fatal("public seat not restored")
		}
		if got, err := db.LoadRoadOutcome(p.cid); err != nil || got.Flags != 0 || got.Tool != 0 {
			t.Fatal("unearned", got, err)
		}
	}
}
