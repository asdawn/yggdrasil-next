package m0

import (
	"strings"
	"testing"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/sim/road"
	"reliquia/server/internal/wire"
)

func toolRequest(scene, room uint32, choice byte) []byte {
	var b wire.Builder
	b.U32(1, scene)
	b.U32(2, room)
	b.U8(3, choice)
	out, _ := b.Bytes()
	return out
}

func TestRoadOutcomeOnce(t *testing.T) {
	db, dir := openDB(t)
	srv := listen(t, mustPack(t), dir)
	defer srv.Close()
	c := dial(t, srv.Addr())
	defer c.Close()
	helloOffer(t, c, contract.SupportedCaps)
	auth := writeRead(t, c, wire.MsgReg, authBody("caravan", "secret"))
	token := fieldStr(t, auth.Body, 2)
	readFrame(t, c)
	rec := writeRead(t, c, wire.MsgCreate, createBody(strings.Repeat("9", 32), "护车", 1, 1, 1, 1))
	cid := fieldQ(t, rec.Body, 6)
	if err := db.SavePlace(cid, "royalia", 48, 55, 0, 0); err != nil {
		t.Fatal(err)
	}
	pres := writeRead(t, c, wire.MsgSelect, selectBody(cid, 0, false))
	scene := fieldU32(t, pres.Body, 5)
	waitCell(t, c, 48, 55)
	writeFrame(t, c, wire.MsgRoadTool, 1, toolRequest(scene, 0, road.Hook))
	waitCode(t, c, contract.CodeUnmet)
	writeFrame(t, c, wire.MsgInteract, 1, roadEntry(scene, 1, 2))
	var room uint32
	for {
		f := waitID(t, c, wire.MsgRoadView)
		room = fieldU32(t, f.Body, 2)
		tick := fieldU32(t, f.Body, 3)
		h := strings.Split(fieldStr(t, f.Body, 4), ",")
		if h[5] == "true" {
			if h[2] != "0" {
				t.Fatal("did not win", h)
			}
			break
		}
		if tick > 360 {
			t.Fatal("timeout", h)
		}
		keys := byte(16)
		if h[0] == "lock" {
			keys = 0
			if h[1] == "5" {
				keys = 64
			}
		}
		writeFrame(t, c, wire.MsgRoadInput, 1, roadKeys(scene, room, tick, tick, keys))
	}
	out := waitID(t, c, wire.MsgRoadResult)
	if fieldU8(t, out.Body, 3)&road.Campfire == 0 || fieldU8(t, out.Body, 6) != 0 {
		t.Fatal("rescue missing")
	}
	writeFrame(t, c, wire.MsgRoadTool, 1, toolRequest(scene, room+1, road.Hook))
	waitCode(t, c, contract.CodeScene)
	writeFrame(t, c, wire.MsgRoadTool, 1, toolRequest(scene, room, road.Hook))
	// Do not read the response. Observe the commit independently, then disconnect.
	until := time.Now().Add(2 * time.Second)
	for {
		p, err := db.LoadRoadOutcome(cid)
		if err != nil {
			t.Fatal(err)
		}
		if p.ActiveTool() == road.Hook {
			break
		}
		if time.Now().After(until) {
			t.Fatal("choice did not commit")
		}
		time.Sleep(5 * time.Millisecond)
	}
	c.Close()
	back := dial(t, srv.Addr())
	defer back.Close()
	helloOffer(t, back, contract.SupportedCaps)
	if writeRead(t, back, wire.MsgLogin, authTokenBody("caravan", token)).ID != wire.MsgAuthOK {
		t.Fatal("login")
	}
	readFrame(t, back)
	pres = writeRead(t, back, wire.MsgSelect, selectBody(cid, 0, true))
	scene = fieldU32(t, pres.Body, 5)
	out = waitID(t, back, wire.MsgRoadResult)
	if fieldU32(t, out.Body, 2) != 0 || fieldU8(t, out.Body, 5) != road.Hook {
		t.Fatal("lost reward after disconnect")
	}
	writeFrame(t, back, wire.MsgRoadTool, 1, toolRequest(scene, 0, road.Boots))
	waitCode(t, back, contract.CodeClaimed)
	writeFrame(t, back, wire.MsgRoadTool, 1, toolRequest(scene, 0, road.Hook))
	waitID(t, back, wire.MsgRoadResult)
	writeFrame(t, back, wire.MsgInteract, 1, interactBody(scene, 1))
	waitMapCell(t, back, "grassland", 8, 32)
	writeFrame(t, back, wire.MsgInteract, 1, roadEntry(scene, 2, 5))
	waitID(t, back, wire.MsgEnd)
	writeFrame(t, back, wire.MsgInteract, 1, roadEntry(scene, 3, 4))
	waitCode(t, back, contract.CodeUnmet)
}
