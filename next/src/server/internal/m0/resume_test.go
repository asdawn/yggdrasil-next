package m0

import (
	"net"
	"strings"
	"testing"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/wire"
)

func TestExpeditionResume(t *testing.T) {
	db, dir := openDB(t)
	srv := listen(t, mustPack(t), dir)
	defer srv.Close()
	connect := func() net.Conn {
		c := dial(t, srv.Addr())
		t.Cleanup(func() { c.Close() })
		helloOffer(t, c, contract.SupportedCaps)
		return c
	}
	a := connect()
	auth := writeRead(t, a, wire.MsgReg, authBody("resumer", "secret"))
	token := fieldStr(t, auth.Body, 2)
	readFrame(t, a)
	rec := writeRead(t, a, wire.MsgCreate, createBody(strings.Repeat("b", 32), "留席", 1, 2, 2, 3))
	cid := fieldQ(t, rec.Body, 6)
	if err := db.SavePlace(cid, "grassland", 8, 32, 0, 0); err != nil {
		t.Fatal(err)
	}
	pres := writeRead(t, a, wire.MsgSelect, selectBody(cid, 0, false))
	scene := fieldU32(t, pres.Body, 5)
	waitCell(t, a, 8, 32)
	writeFrame(t, a, wire.MsgInteract, 1, roadEntry(scene, 1, 7))
	f := waitID(t, a, wire.MsgRoadView)
	room := fieldU32(t, f.Body, 2)
	writeFrame(t, a, wire.MsgRoadInput, 1, roadKeys(scene, room, 79, fieldU32(t, f.Body, 3), 16))
	for {
		f = waitID(t, a, wire.MsgRoadView)
		if strings.Split(fieldStr(t, f.Body, 5), ",")[12] != "0" {
			break
		}
		if fieldU32(t, f.Body, 3) > 15 {
			t.Fatal("charge never started")
		}
	}
	a.Close()
	time.Sleep(220 * time.Millisecond)
	resume := func() net.Conn {
		c := connect()
		if writeRead(t, c, wire.MsgLogin, authTokenBody("resumer", token)).ID != wire.MsgAuthOK {
			t.Fatal("login")
		}
		readFrame(t, c)
		pres = writeRead(t, c, wire.MsgSelect, selectBody(cid, 0, true))
		scene = fieldU32(t, pres.Body, 5)
		waitCell(t, c, 8, 32)
		f = waitID(t, c, wire.MsgRoadView)
		row := strings.Split(fieldStr(t, f.Body, 5), ",")
		if fieldU32(t, f.Body, 2) != room || row[1] != "2" || row[12] != "0" || row[15] != "0" {
			t.Fatal("reset or fired", row)
		}
		return c
	}
	b := resume()
	c := resume()
	writeFrame(t, b, wire.MsgRoadInput, 1, roadKeys(scene, room, 80, fieldU32(t, f.Body, 3), 128))
	b.Close()
	writeFrame(t, c, wire.MsgRoadInput, 1, roadKeys(scene, room, 1, fieldU32(t, f.Body, 3), 1))
	for i := 0; i < 10; i++ {
		f = waitID(t, c, wire.MsgRoadView)
		if strings.Split(fieldStr(t, f.Body, 5), ",")[6] != "980" {
			break
		}
		if i == 9 {
			t.Fatal("stale socket or input sequence")
		}
	}
	writeFrame(t, c, wire.MsgRoadInput, 1, roadKeys(scene, room, 2, fieldU32(t, f.Body, 3), 128))
	waitID(t, c, wire.MsgRoadExit)
	waitCell(t, c, 8, 32)
}
