package m0

import (
	"testing"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/sim/road"
	"reliquia/server/internal/wire"
)

func TestFieldSkillAndBooks(t *testing.T) {
	pack := mustPack(t)
	grass := pack.Terrain["grassland"]
	cave := pack.Terrain["cave"]
	if grass == nil || cave == nil || grass.BlockedAt(23, 32) || grass.BlockedAt(240, 32) || cave.BlockedAt(5, 32) || grass.BlockedAt(567, 32) {
		t.Fatal("裂斩、路口或西井回城的落点不可走")
	}
	db, dir := openDB(t)
	srv := listen(t, pack, dir)
	defer srv.Close()
	c := dial(t, srv.Addr())
	defer c.Close()

	helloOffer(t, c, contract.SupportedCaps)
	if writeRead(t, c, wire.MsgReg, authBody("field2", "secret")).ID != wire.MsgAuthOK {
		t.Fatal("注册失败")
	}
	_ = readFrame(t, c)
	rec := writeRead(t, c, wire.MsgCreate, createBody("ffffffffffffffffffffffffffffffff", "裂甲", 1, 1, 1, 1))
	cid := fieldQ(t, rec.Body, 6)
	if err := db.SavePlace(cid, "grassland", 23, 32, 0, 0); err != nil {
		t.Fatal(err)
	}
	pres := writeRead(t, c, wire.MsgSelect, selectBody(cid, 0, false))
	scene := fieldU32(t, pres.Body, 5)
	waitCell(t, c, 23, 32)

	writeFrame(t, c, wire.MsgAction, 1, actionSkillBody(scene, 1, 102))
	waitCode(t, c, contract.CodeUnmet)

	hit := false
	for i := 0; i < 8; i++ {
		writeFrame(t, c, wire.MsgAction, 1, actionSkillBody(scene, uint32(2+i), 101))
		flag, dmg := waitHit(t, c)
		if flag == 0 && dmg > 0 {
			hit = true
			break
		}
		time.Sleep(1100 * time.Millisecond)
	}
	if !hit {
		t.Fatal("裂斩应打到农田的怪")
	}

	writeFrame(t, c, wire.MsgLeave, 1, qBody(3, cid))
	left := waitID(t, c, wire.MsgPresence)
	if fieldU8(t, left.Body, 2) != contract.StateRoster {
		t.Fatal("离开失败")
	}
	if err := db.SaveTrail(cid, 10, 5, 1); err != nil {
		t.Fatal(err)
	}
	if err := db.SavePlace(cid, "grassland", 240, 32, 0, 0); err != nil {
		t.Fatal(err)
	}
	pres = writeRead(t, c, wire.MsgSelect, selectBody(cid, 0, false))
	scene = fieldU32(t, pres.Body, 5)
	waitCell(t, c, 240, 32)
	writeFrame(t, c, wire.MsgInteract, 1, interactBody(scene, 1))
	waitTpl(t, c, 2200013)
	holds, err := db.Holdings(cid)
	if err != nil || !hasTpl(holds, 2200013, 1) {
		t.Fatalf("第三本书 %+v %v", holds, err)
	}
	_, _, _, kit, err := db.Trail(cid)
	if err != nil || kit&4 == 0 {
		t.Fatalf("第三本没有记下 kit=%d %v", kit, err)
	}

	writeFrame(t, c, wire.MsgLeave, 1, qBody(3, cid))
	left = waitID(t, c, wire.MsgPresence)
	if fieldU8(t, left.Body, 2) != contract.StateRoster {
		t.Fatal("第二次离开失败")
	}
	if err := db.SavePlace(cid, "cave", 5, 32, 0, 0); err != nil {
		t.Fatal(err)
	}
	pres = writeRead(t, c, wire.MsgSelect, selectBody(cid, 0, false))
	scene = fieldU32(t, pres.Body, 5)
	waitCell(t, c, 5, 32)
	writeFrame(t, c, wire.MsgInteract, 1, interactBody(scene, 1))
	waitMapCell(t, c, "grassland", 567, 32)
	holds, err = db.Holdings(cid)
	if err != nil || hasTpl(holds, 2200014, 1) {
		t.Fatalf("出洞不应发书 %+v %v", holds, err)
	}
	writeFrame(t, c, wire.MsgLeave, 1, qBody(3, cid))
	waitID(t, c, wire.MsgPresence)
	if _, err = db.CommitRoadOutcome("well-zero-rescues", cid, road.Outcome{Won: true, Well: road.WellState{Stage: "echo", Rescue: road.Lost}}); err != nil {
		t.Fatal(err)
	}
	if err = db.SavePlace(cid, "royalia", 46, 34, 0, 0); err != nil {
		t.Fatal(err)
	}
	pres = writeRead(t, c, wire.MsgSelect, selectBody(cid, 0, false))
	scene = fieldU32(t, pres.Body, 5)
	waitCell(t, c, 45, 34) // legacy save on the board relocates beside it
	holds, err = db.Holdings(cid)
	if err != nil || hasTpl(holds, 2200014, 1) {
		t.Fatal("回城未交付却发书", err)
	}
	writeFrame(t, c, wire.MsgInteract, 1, interactBody(scene, 1))
	waitTpl(t, c, 2200014)
	writeFrame(t, c, wire.MsgInteract, 1, interactBody(scene, 2))
	waitID(t, c, wire.MsgEnd)
	holds, err = db.Holdings(cid)
	if err != nil || !hasTpl(holds, 2200014, 1) {
		t.Fatalf("第四本书 %+v %v", holds, err)
	}
	_, _, _, kit, err = db.Trail(cid)
	if err != nil || kit&8 == 0 {
		t.Fatalf("第四本没有记下 kit=%d %v", kit, err)
	}
}

func actionSkillBody(scene, seq, skill uint32) []byte {
	var b wire.Builder
	b.U32(1, scene)
	b.U32(2, seq)
	b.U32(3, 1)
	b.U8(4, 1)
	b.U8(5, 1)
	b.U8(6, 0)
	b.U32(7, skill)
	b.U8(8, 0)
	b.U32(9, 0)
	b.U16(10, 0)
	b.U16(11, 0)
	out, _ := b.Bytes()
	return out
}
