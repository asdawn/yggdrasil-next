package m0

import (
	"strings"
	"testing"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func TestRescueAcrossThreeCities(t *testing.T) {
	db, dir := openDB(t)
	srv := listen(t, mustPack(t), dir)
	defer srv.Close()
	c := dial(t, srv.Addr())
	defer c.Close()
	helloOffer(t, c, contract.SupportedCaps)
	writeRead(t, c, wire.MsgReg, authBody("rescuer", "secret"))
	readFrame(t, c)
	rec := writeRead(t, c, wire.MsgCreate, createBody(strings.Repeat("a", 32), "rescuer", 1, 1, 1, 1))
	cid := fieldQ(t, rec.Body, 6)
	r, err := db.LoadRescue()
	if err != nil {
		t.Fatal(err)
	}
	request := func(scene uint32, action byte) []byte {
		var b wire.Builder
		b.U32(1, scene)
		b.U8(2, action)
		b.U32(3, 0)
		body, _ := b.Bytes()
		return body
	}
	for i, field := range []string{"grassland", "greenmarch", "shadowmoor"} {
		car := r.Cars[i]
		if err = db.SavePlace(cid, field, car.X, car.Y, 0, 0); err != nil {
			t.Fatal(err)
		}
		pres := writeRead(t, c, wire.MsgSelect, selectBody(cid, 0, false))
		scene := fieldU32(t, pres.Body, 5)
		waitCell(t, c, car.X, car.Y)
		writeFrame(t, c, wire.MsgRescue, 1, request(scene+1, 0))
		waitCode(t, c, contract.CodeScene)
		writeFrame(t, c, wire.MsgRescue, 1, append(request(scene, 0), 4, 1, 1))
		waitCode(t, c, contract.CodeFormat)
		for action := byte(1); action <= 3; action++ {
			writeFrame(t, c, wire.MsgRescue, 1, request(scene, action))
			waitCode(t, c, contract.CodeClosed)
		}
		writeFrame(t, c, wire.MsgRescue, 1, request(scene, 0))
		view := waitID(t, c, wire.MsgRescueView)
		call := waitID(t, c, wire.MsgText)
		if fieldStr(t, call.Body, 5) != "冒险者公会" || !strings.Contains(fieldStr(t, call.Body, 6), "截车") {
			t.Fatal("missing rally")
		}
		tag := byte(4 + i*6)
		if len(view.Body) != 144 || fieldU32(t, view.Body, byte(22+i)) != 0 || fieldU32(t, view.Body, 1) != scene || fieldU32(t, view.Body, 3) != uint32(r.Started) || fieldU32(t, view.Body, tag+1) != uint32(car.X) || fieldU32(t, view.Body, tag+2) != uint32(car.Y) || fieldU32(t, view.Body, tag+3) != 4 {
			t.Fatal("wrong convoy", view)
		}
		if fieldU32(t, view.Body, tag) == nxstore.RescueMoving {
			view = waitID(t, c, wire.MsgRescueView)
		}
		if fieldU32(t, view.Body, tag) != nxstore.RescueStopped {
			t.Fatal("not intercepted", view)
		}
		writeFrame(t, c, wire.MsgLeave, 1, qBody(3, cid))
		waitID(t, c, wire.MsgPresence)
	}
}

// Resume an intercepted escort on its last guard. The real combat path must
// leave the NPC in the field and issue one weapon only after dialogue.
func TestRescueCombatPayout(t *testing.T) {
	db, dir := openDB(t)
	r := nxstore.RescueRound{Started: time.Now().Unix()}
	r.Cars[0] = nxstore.Convoy{X: 31, Y: 20, StartY: 20, Direction: -1, Phase: nxstore.RescueStopped, HP: [4]int{55}, Killers: [4]int64{0, 91, 91, 92}, Gift: nxstore.DigSite{Map: "grassland", X: 20, Y: 22}}
	r.Cars[1].Phase = nxstore.RescueLost
	r.Cars[2].Phase = nxstore.RescueLost
	if err := db.SaveRescue(r); err != nil {
		t.Fatal(err)
	}
	srv := listen(t, mustPack(t), dir)
	defer srv.Close()
	c := dial(t, srv.Addr())
	defer c.Close()
	helloOffer(t, c, contract.SupportedCaps)
	writeRead(t, c, wire.MsgReg, authBody("escort", "secret"))
	readFrame(t, c)
	rec := writeRead(t, c, wire.MsgCreate, createBody(strings.Repeat("b", 32), "escort", 1, 1, 1, 1))
	cid := fieldQ(t, rec.Body, 6)
	if _, err := db.Train(cid, progress.Reward{XP: progress.Total(10)}); err != nil {
		t.Fatal(err)
	}
	helper := dial(t, srv.Addr())
	defer helper.Close()
	helloOffer(t, helper, contract.SupportedCaps)
	writeRead(t, helper, wire.MsgReg, authBody("helper", "secret"))
	readFrame(t, helper)
	ally := writeRead(t, helper, wire.MsgCreate, createBody(strings.Repeat("c", 32), "helper", 1, 1, 1, 2))
	aid := fieldQ(t, ally.Body, 6)
	if err := db.SavePlace(aid, "grassland", 31, 20, 0, 0); err != nil {
		t.Fatal(err)
	}
	live := writeRead(t, helper, wire.MsgSelect, selectBody(aid, 0, false))
	otherScene := fieldU32(t, live.Body, 5)
	waitCell(t, helper, 31, 20)
	if err := db.SavePlace(cid, "grassland", 31, 20, 0, 0); err != nil {
		t.Fatal(err)
	}
	pres := writeRead(t, c, wire.MsgSelect, selectBody(cid, 0, false))
	scene := fieldU32(t, pres.Body, 5)
	waitCell(t, c, 31, 20)
	request := func(action byte, at uint32) []byte {
		var b wire.Builder
		b.U32(1, scene)
		b.U8(2, action)
		b.U32(3, at)
		data, _ := b.Bytes()
		return data
	}
	writeFrame(t, c, wire.MsgRescue, 1, request(4, 0))
	waitID(t, c, wire.MsgRescueView)
	writeFrame(t, helper, wire.MsgAction, 1, actionBody(otherScene, 1))
	if _, dmg := waitHit(t, helper); dmg <= 0 || dmg >= 55 {
		t.Fatal("expected nonlethal first hit", dmg)
	}
	writeFrame(t, c, wire.MsgAction, 1, actionBody(scene, 1))
	var hit, waiting bool
	for !(hit && waiting) {
		msg := readFrame(t, c)
		switch msg.ID {
		case wire.MsgHit:
			hit = fieldQ(t, msg.Body, 9) > 0
		case wire.MsgRescueView:
			waiting = fieldU32(t, msg.Body, 4) == nxstore.RescueWaiting && fieldU32(t, msg.Body, 25) == 1
		case wire.MsgReject:
			t.Fatal("rescue action rejected")
		}
	}
	want := uint32(r.Started)
	writeFrame(t, c, wire.MsgRescue, 1, request(5, want-1))
	waitID(t, c, wire.MsgRescueView)
	before, err := db.LoadRescue()
	if err != nil || before.Cars[0].Phase != nxstore.RescueWaiting || before.Cars[0].X != 31 || before.Cars[0].Y != 20 {
		t.Fatal(before, err)
	}
	writeFrame(t, c, wire.MsgRescue, 1, request(5, want))
	for {
		msg := waitID(t, c, wire.MsgRescueView)
		if fieldU32(t, msg.Body, 4) == nxstore.RescueHome && fieldU32(t, msg.Body, 25) == 0 {
			break
		}
	}
	writeFrame(t, c, wire.MsgRescue, 1, request(5, want))
	waitID(t, c, wire.MsgRescueView)
	trained, err := db.Training(cid)
	if err != nil || progress.Total(trained.Level)+trained.XP-progress.Total(10) != 480 {
		t.Fatal("missing normal XP", trained, err)
	}
	// Two jobs: floor(600 * 1.1^4) = 878. The helper earns 398, no handoff.
	other, err := db.Training(aid)
	if err != nil || progress.Total(other.Level)+other.XP != 398 || other.Job != 1 {
		t.Fatal("cooperation XP or duplicate practice", other, err)
	}
	for {
		snapshot := waitID(t, helper, wire.MsgSelf)
		if int(fieldU16(t, snapshot.Body, 11)) == other.Level && int(fieldQ(t, snapshot.Body, 13)) == other.XP {
			break
		}
	}
	items, err := db.Holdings(aid)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range items {
		if h.Grade == nxstore.RescueGrade && h.Plus == nxstore.RescuePlus {
			t.Fatal("assist without guard kill received gear")
		}
	}
	got, err := db.LoadRescue()
	if err != nil || got.Cars[0].Phase != nxstore.RescueHome || got.Cars[0].Killers[0] != cid {
		t.Fatal(got, err)
	}
	bag, err := db.Holdings(cid)
	if err != nil {
		t.Fatal(err)
	}
	weapons := 0
	for _, h := range bag {
		if h.Grade == nxstore.RescueGrade && h.Plus == nxstore.RescuePlus {
			if h.Container != nxstore.BoxBag || h.Tpl != 1001010 || h.Dur == 0 {
				t.Fatal(h)
			}
			weapons++
		}
	}
	if weapons != 1 {
		t.Fatal("expected one rare weapon", bag)
	}
}

// Resume during the last few seconds. No client clock, movement or attack
// is required for the portal to take the captive and remaining guards away.
func TestRescuePortalResume(t *testing.T) {
	db, dir := openDB(t)
	now := time.Now().Unix()
	r := nxstore.RescueRound{Started: now - 552}
	r.Cars[0] = nxstore.Convoy{X: 31, Y: 3, StartY: 20, Direction: -1, Phase: nxstore.RescuePortal, TeleportAt: now + 3, HP: [4]int{55}, Killers: [4]int64{0, 91, 91, 92}, Gift: nxstore.DigSite{Map: "grassland", X: 20, Y: 22}}
	r.Cars[1].Phase, r.Cars[2].Phase = nxstore.RescueLost, nxstore.RescueLost
	if err := db.SaveRescue(r); err != nil {
		t.Fatal(err)
	}
	srv := listen(t, mustPack(t), dir)
	defer srv.Close()
	c := dial(t, srv.Addr())
	defer c.Close()
	helloOffer(t, c, contract.SupportedCaps)
	writeRead(t, c, wire.MsgReg, authBody("portal", "secret"))
	readFrame(t, c)
	rec := writeRead(t, c, wire.MsgCreate, createBody(strings.Repeat("d", 32), "portal", 1, 1, 1, 1))
	cid := fieldQ(t, rec.Body, 6)
	pres := writeRead(t, c, wire.MsgSelect, selectBody(cid, 0, false))
	var b wire.Builder
	b.U32(1, fieldU32(t, pres.Body, 5))
	b.U8(2, 0)
	b.U32(3, 0)
	body, _ := b.Bytes()
	writeFrame(t, c, wire.MsgRescue, 1, body)
	left := uint32(4)
	for left > 0 {
		msg := waitID(t, c, wire.MsgRescueView)
		phase, seconds := fieldU32(t, msg.Body, 4), fieldU32(t, msg.Body, 22)
		if seconds >= left || seconds > 0 && phase != nxstore.RescuePortal || seconds == 0 && (phase != nxstore.RescueLost || left == 4) {
			t.Fatal("portal time or phase", left, seconds, phase)
		}
		left = seconds
	}
	got, err := db.LoadRescue()
	if err != nil || got.Cars[0].Phase != nxstore.RescueLost || got.Cars[0].HP != [4]int{} {
		t.Fatal(got, err)
	}
	if city, _, err := db.DeliverRescue(91); err != nil || city != 0 {
		t.Fatal("gift for failed rescue", city, err)
	}
}
