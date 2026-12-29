package m0

import (
	"fmt"
	"net"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/sim/road"
	"reliquia/server/internal/wire"
)

func TestExpeditionAccess(t *testing.T) {
	db, dir := openDB(t)
	srv := listen(t, mustPack(t), dir)
	defer srv.Close()
	create := func(i int) (net.Conn, int64) {
		c := dial(t, srv.Addr())
		t.Cleanup(func() { c.Close() })
		helloOffer(t, c, contract.SupportedCaps)
		name := fmt.Sprintf("scout%d", i)
		writeRead(t, c, wire.MsgReg, authBody(name, "secret"))
		readFrame(t, c)
		rec := writeRead(t, c, wire.MsgCreate, createBody(fmt.Sprintf("%032x", i+1), name, 1, 1, 1, 1))
		return c, fieldQ(t, rec.Body, 6)
	}
	guest, gid := create(0)
	host, hid := create(1)
	selectAt := func(c net.Conn, cid int64, key string, x, y int) uint32 {
		if err := db.SavePlace(cid, key, x, y, 0, 0); err != nil {
			t.Fatal(err)
		}
		pres := writeRead(t, c, wire.MsgSelect, selectBody(cid, 0, false))
		return fieldU32(t, pres.Body, 5)
	}
	scene := selectAt(guest, gid, "grassland", 8, 32)
	waitCell(t, guest, 8, 32)
	writeFrame(t, guest, wire.MsgInteract, 1, roadEntry(scene, 1, 4))
	waitCode(t, guest, contract.CodeUnmet)
	win := road.State{Done: true, Cart: 2, Breaks: 1, Players: []road.Actor{{ID: int(hid), Credit: road.Credit{Damage: 240}}}}
	if _, err := db.CommitExpedition("path", win); err != nil {
		t.Fatal(err)
	}
	selectAt(host, hid, "royalia", 48, 52)
	waitCell(t, host, 48, 52)
	info := waitID(t, guest, wire.MsgJournal)
	if fieldU32(t, info.Body, 8) == 0 || fieldU8(t, info.Body, 2) != 0 {
		t.Fatal("temporary path")
	}
	writeFrame(t, guest, wire.MsgInteract, 1, roadEntry(scene, 2, 4))
	waitMapCell(t, guest, "royalia", 48, 52)
	if p, err := db.LoadRoadOutcome(gid); err != nil || p.Owned != 0 || p.Flags != 0 {
		t.Fatal(p, err)
	}
	gear := func(action byte) {
		var b wire.Builder
		b.U32(1, scene)
		b.U8(2, action)
		b.Q(3, 1)
		body, _ := b.Bytes()
		writeFrame(t, guest, wire.MsgGear, 1, body)
	}
	gear(1)
	waitCode(t, guest, contract.CodeUnmet)
	gear(10)
	waitCode(t, guest, contract.CodeRange)
	gear(14)
	waitCode(t, guest, contract.CodeUnmet)
	for i, point := range []struct {
		key  string
		x, y int
	}{{"grassland", 24, 40}, {"grassland", 216, 22}, {"grassland", 408, 40}, {"cave", 24, 22}} {
		writeFrame(t, guest, wire.MsgLeave, 1, qBody(3, gid))
		waitID(t, guest, wire.MsgPresence)
		scene = selectAt(guest, gid, point.key, point.x, point.y)
		waitCell(t, guest, point.x, point.y)
		gear(10)
		info = waitID(t, guest, wire.MsgJournal)
		if bits := fieldU8(t, info.Body, 4); bits != 1<<(i+1)-1 {
			t.Fatal(i, bits)
		}
		gear(4)
		waitCode(t, guest, contract.CodeRange)
	}
	writeFrame(t, guest, wire.MsgLeave, 1, qBody(3, gid))
	waitID(t, guest, wire.MsgPresence)
	scene = selectAt(guest, gid, "royalia", 48, 52)
	waitCell(t, guest, 48, 52)
	gear(8)
	info = waitID(t, guest, wire.MsgJournal)
	if fieldU8(t, info.Body, 3) != 8 || fieldU8(t, info.Body, 2) != 136 {
		t.Fatal("discoveries")
	}
	// Drain old membership notifications before testing the station departure.
	writeFrame(t, host, wire.MsgPing, 1, u32Body(1, 99))
	waitID(t, host, wire.MsgPong)
	for i, x := range []int{8, 200, 392, 8} {
		gear(byte(11 + i))
		key := "grassland"
		if i == 3 {
			key = "cave"
		}
		waitMapCell(t, guest, key, x, 32)
		if i == 0 {
			gone := waitID(t, host, wire.MsgEntity)
			if fieldQ(t, gone.Body, 16) != gid || fieldU8(t, gone.Body, 8) != 0 {
				t.Fatal("stale public rider")
			}
		}
	}
	writeFrame(t, guest, wire.MsgInteract, 1, roadEntry(scene, 1, 6))
	waitID(t, guest, wire.MsgRoadView)
	gear(0)
	waitCode(t, guest, contract.CodePhase)
}
