package m0

import (
	"net"
	"strings"
	"testing"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/wire"
)

func TestFieldReconnectCooldowns(t *testing.T) {
	db, dir := openDB(t)
	srv := listen(t, mustPack(t), dir)
	defer srv.Close()
	connect := func(reg bool) net.Conn {
		c := dial(t, srv.Addr())
		t.Cleanup(func() { c.Close() })
		helloOffer(t, c, contract.SupportedCaps)
		msg := uint16(wire.MsgLogin)
		if reg {
			msg = wire.MsgReg
		}
		if writeRead(t, c, msg, authBody("cooldowns", "secret")).ID != wire.MsgAuthOK {
			t.Fatal("authentication")
		}
		readFrame(t, c)
		return c
	}
	c := connect(true)
	rec := writeRead(t, c, wire.MsgCreate, createBody(strings.Repeat("b", 32), "星落", 1, 1, 1, 2))
	cid := fieldQ(t, rec.Body, 6)
	if _, err := db.Train(cid, progress.Reward{XP: progress.Total(180)}); err != nil {
		t.Fatal(err)
	}
	if err := db.SavePlace(cid, "grassland", 23, 32, 0, 500); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveTrail(cid, 10, 5, 13); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int{2100001, 2100011, 2100002, 2100012} {
		if _, err := db.Give(cid, id); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := db.Holdings(cid)
	if err != nil {
		t.Fatal(err)
	}
	pots := map[int]int64{}
	for _, h := range rows {
		pots[h.Tpl] = h.IID
	}
	// Finish authenticating before taking the doses. Only scene handoffs
	// run against their four- and five-second countdowns.
	next := connect(false)
	last := connect(false)
	enter := func(c net.Conn, take bool) (uint32, []byte) {
		writeFrame(t, c, wire.MsgSelect, 1, selectBody(cid, 0, take))
		scene := fieldU32(t, waitID(t, c, wire.MsgPresence).Body, 5)
		return scene, waitID(t, c, wire.MsgSelf).Body
	}
	scene, _ := enter(c, false)
	writeFrame(t, c, wire.MsgAction, 1, actionSkillBody(scene, 1, 203))
	waitID(t, c, wire.MsgCast)
	for deadline := time.Now().Add(3 * time.Second); ; {
		f := waitID(t, c, wire.MsgSelf)
		if fieldU16(t, f.Body, 41) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("spell did not commit")
		}
	}
	writeFrame(t, c, wire.MsgDrink, 1, drinkBody(scene, 1, pots[2100001], 0))
	writeFrame(t, c, wire.MsgDrink, 1, drinkBody(scene, 2, pots[2100011], 0))
	var before []byte
	for deadline := time.Now().Add(3 * time.Second); ; {
		f := readFrame(t, c)
		if f.ID == wire.MsgReject {
			t.Fatal("drink", fieldU16(t, f.Body, 3))
		}
		if f.ID == wire.MsgSelf {
			if _, ok := wire.U16(fieldMap(t, f.Body)[62]); ok {
				before = f.Body
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("missing potion countdown")
		}
	}
	mp := fieldU32(t, before, 19)
	if mp >= fieldU32(t, before, 20) {
		t.Fatal("fixture needs a mana deficit")
	}
	check := func(label string, body []byte) {
		t.Helper()
		if got := fieldU32(t, body, 19); got != mp {
			t.Errorf("%s mana %d, want %d", label, got, mp)
		}
		for _, tag := range []byte{41, 42, 61, 62} {
			v, _ := wire.U16(fieldMap(t, body)[tag])
			if old := fieldU16(t, before, tag); v == 0 || int(v) > old {
				t.Errorf("%s cooldown tag %d: %d -> %d", label, tag, old, v)
			}
		}
	}
	scene, now := enter(next, true)
	check("takeover", now)
	if t.Failed() {
		return
	}
	writeFrame(t, next, wire.MsgDrink, 1, drinkBody(scene, 1, pots[2100002], 0))
	waitCode(t, next, contract.CodeBusy)
	writeFrame(t, next, wire.MsgLeave, 1, qBody(3, cid))
	waitID(t, next, wire.MsgPresence)
	scene, now = enter(next, false)
	check("reselect", now)
	if t.Failed() {
		return
	}
	writeFrame(t, next, wire.MsgDrink, 1, drinkBody(scene, 2, pots[2100012], 0))
	waitCode(t, next, contract.CodeBusy)
	next.Close()
	// Wait until the reader has released the socket so this exercises
	// disconnect recovery instead of another active takeover.
	for deadline := time.Now().Add(2 * time.Second); ; {
		if _, connected := dir.PlaceOf(cid); !connected {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("old socket still active")
		}
		time.Sleep(5 * time.Millisecond)
	}
	_, now = enter(last, true)
	check("reconnect", now)
}
