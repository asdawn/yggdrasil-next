package m0

import (
	"strconv"
	"strings"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/sim/road"
	"reliquia/server/internal/wire"
)

func TestWellWinThenClaim(t *testing.T) {
	db, dir := openDB(t)
	srv := listen(t, mustPack(t), dir)
	defer srv.Close()
	c := dial(t, srv.Addr())
	defer c.Close()
	helloOffer(t, c, contract.SupportedCaps)
	writeRead(t, c, wire.MsgReg, authBody("weaver", "secret"))
	readFrame(t, c)
	rec := writeRead(t, c, wire.MsgCreate, createBody(strings.Repeat("a", 32), "井火", 1, 1, 1, 2))
	cid := fieldQ(t, rec.Body, 6)
	if err := db.SavePlace(cid, "grassland", 8, 32, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveTrail(cid, 10, 5, 5); err != nil {
		t.Fatal(err)
	}
	pres := writeRead(t, c, wire.MsgSelect, selectBody(cid, 0, false))
	scene := fieldU32(t, pres.Body, 5)
	waitCell(t, c, 8, 32)
	writeFrame(t, c, wire.MsgInteract, 1, roadEntry(scene, 1, 6))
	var room uint32
	for {
		f := waitID(t, c, wire.MsgRoadView)
		room = fieldU32(t, f.Body, 2)
		tick := fieldU32(t, f.Body, 3)
		h := strings.Split(fieldStr(t, f.Body, 4), ",")
		p := strings.Split(fieldStr(t, f.Body, 5), ",")
		w := strings.Split(fieldStr(t, f.Body, 8), ",")
		if len(p) != 18 || len(w) != 3 || tick > 420 {
			t.Fatal("bad frame", tick, p, w)
		}
		if h[5] == "true" {
			if h[2] != "0" || w[1] != "1" || w[2] != "true" {
				t.Fatal(h, w)
			}
			break
		}
		keys := byte(16)
		y, _ := strconv.Atoi(p[7])
		switch {
		case h[0] == "drag" && w[1] == "0":
			keys = 32
		case h[0] == "drag" && y < 407:
			keys = 4
		case h[0] == "front" || h[0] == "echo":
			keys = 0
		}
		writeFrame(t, c, wire.MsgRoadInput, 1, roadKeys(scene, room, tick, tick, keys))
	}
	out := waitID(t, c, wire.MsgRoadResult)
	if fieldU8(t, out.Body, 3) != road.WellCleared|road.Driver|road.SideDoor || fieldU8(t, out.Body, 6) != 0 {
		t.Fatal("missing result")
	}
	writeFrame(t, c, wire.MsgRoadTool, 1, toolRequest(scene, room, road.Hook))
	waitCode(t, c, contract.CodeUnmet)
	writeFrame(t, c, wire.MsgRoadInput, 1, roadKeys(scene, room, 500, 500, 128))
	waitID(t, c, wire.MsgRoadExit)
	waitMapCell(t, c, "royalia", 48, 52)
	_, _, _, kit, err := db.Trail(cid)
	if err != nil || kit != 5 {
		t.Fatal("auto-claimed", kit, err)
	}
	writeFrame(t, c, wire.MsgInteract, 1, roadEntry(scene, 2, 6))
	waitCode(t, c, contract.CodeRange)
	writeFrame(t, c, wire.MsgLeave, 1, qBody(3, cid))
	waitID(t, c, wire.MsgPresence)
	if err = db.SavePlace(cid, "royalia", 46, 34, 0, 0); err != nil {
		t.Fatal(err)
	}
	pres = writeRead(t, c, wire.MsgSelect, selectBody(cid, 0, false))
	scene = fieldU32(t, pres.Body, 5)
	waitCell(t, c, 45, 34)
	writeFrame(t, c, wire.MsgInteract, 1, interactBody(scene, 1))
	tpl, _ := mustPack(t).BookTemplate(2, 4)
	waitTpl(t, c, tpl)
}
