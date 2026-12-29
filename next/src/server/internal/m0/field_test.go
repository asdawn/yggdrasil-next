package m0

import (
	"net"
	"testing"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/wire"
)

func TestShoalGateReturnOverWire(t *testing.T) {
	db, dir := openDB(t)
	srv := listen(t, mustPack(t), dir)
	defer srv.Close()
	c := dial(t, srv.Addr())
	defer c.Close()
	helloOffer(t, c, contract.SupportedCaps)
	writeRead(t, c, wire.MsgReg, authBody("shoalroute", "secret"))
	readFrame(t, c)
	rec := writeRead(t, c, wire.MsgCreate, createBody("44444444444444444444444444444444", "寻路", 1, 2, 2, 3))
	cid := fieldQ(t, rec.Body, 6)
	if err := db.SavePlace(cid, "greenmarch", 186, 32, 0, 0); err != nil {
		t.Fatal(err)
	}
	pres := writeRead(t, c, wire.MsgSelect, selectBody(cid, 0, false))
	scene := fieldU32(t, pres.Body, 5)
	waitMapCell(t, c, "greenmarch", 186, 32)
	checkHint := func(want string) {
		t.Helper()
		msg := waitID(t, c, wire.MsgText)
		if fieldU32(t, msg.Body, 1) != scene || fieldQ(t, msg.Body, 3) != 0 || fieldStr(t, msg.Body, 6) != want {
			t.Fatal(fieldStr(t, msg.Body, 6))
		}
	}
	writeFrame(t, c, wire.MsgInteract, 1, interactBody(scene, 1))
	waitMapCell(t, c, "sands", 8, 32)
	checkHint("等级偏低，单独击杀无经验。走到(8,27)回林地。")
	writeFrame(t, c, wire.MsgMove, 1, moveBody(scene, 2, 8, 27))
	waitMapCell(t, c, "greenmarch", 183, 32)
	checkHint("沿林地走到(183,37)可去狼谷。")
	writeFrame(t, c, wire.MsgMove, 1, moveBody(scene, 3, 183, 37))
	waitMapCell(t, c, "grassland", 200, 32)
}

func TestFieldSwingAndBook(t *testing.T) {
	pack := mustPack(t)
	roy := pack.Terrain["royalia"]
	grass := pack.Terrain["grassland"]
	if roy == nil || grass == nil || roy.BlockedAt(48, 55) || grass.BlockedAt(8, 32) || grass.BlockedAt(23, 32) || grass.BlockedAt(48, 46) || grass.BlockedAt(5, 32) || roy.BlockedAt(48, 52) || roy.BlockedAt(46, 33) {
		t.Fatal("门、麦垛或看板不可走")
	}
	db, dir := openDB(t)
	srv := listen(t, pack, dir)
	defer srv.Close()
	c := dial(t, srv.Addr())
	defer c.Close()

	helloOffer(t, c, contract.SupportedCaps)
	if writeRead(t, c, wire.MsgReg, authBody("field1", "secret")).ID != wire.MsgAuthOK {
		t.Fatal("注册失败")
	}
	_ = readFrame(t, c)
	rec := writeRead(t, c, wire.MsgCreate, createBody("ffffffffffffffffffffffffffffffff", "田甲", 1, 1, 1, 1))
	cid := fieldQ(t, rec.Body, 6)
	pres := writeRead(t, c, wire.MsgSelect, selectBody(cid, 0, false))
	scene := fieldU32(t, pres.Body, 5)
	waitCell(t, c, 48, 28)

	var seq uint32 = 1
	writeFrame(t, c, wire.MsgMove, 1, moveBody(scene, seq, 48, 55))
	waitCell(t, c, 48, 55)
	seq++
	writeFrame(t, c, wire.MsgInteract, 1, interactBody(scene, seq))
	waitMapCell(t, c, "grassland", 8, 32)
	seq++
	writeFrame(t, c, wire.MsgMove, 1, moveBody(scene, seq, 23, 32))
	waitCell(t, c, 23, 32)

	hit := false
	for i := 0; i < 8; i++ {
		seq++
		writeFrame(t, c, wire.MsgAction, 1, actionBody(scene, seq))
		flag, dmg := waitHit(t, c)
		if flag == 0 && dmg > 0 {
			hit = true
			break
		}
		time.Sleep(1100 * time.Millisecond)
	}
	if !hit {
		t.Fatal("出城普攻应打到怪")
	}

	seq++
	writeFrame(t, c, wire.MsgMove, 1, moveBody(scene, seq, 48, 46))
	waitCell(t, c, 48, 46)
	var beasts, fangs, kit int
	var err error
	for try := 0; try < 3; try++ {
		seq++
		writeFrame(t, c, wire.MsgInteract, 1, interactBody(scene, seq))
		waitID(t, c, wire.MsgEnd)
		_, beasts, fangs, kit, err = db.Trail(cid)
		if err != nil {
			t.Fatal(err)
		}
		if fangs >= 1 {
			break
		}
		seq++
		writeFrame(t, c, wire.MsgMove, 1, moveBody(scene, seq, 48, 46))
		waitCell(t, c, 48, 46)
	}
	if fangs < 1 || kit != 0 {
		t.Fatalf("兽牙 %d 兽 %d kit %d %v", fangs, beasts, kit, err)
	}
	seq++
	writeFrame(t, c, wire.MsgMove, 1, moveBody(scene, seq, 8, 32))
	waitCell(t, c, 8, 32)

	writeFrame(t, c, wire.MsgLeave, 1, qBody(3, cid))
	left := waitID(t, c, wire.MsgPresence)
	if fieldU8(t, left.Body, 2) != contract.StateRoster {
		t.Fatal("离开失败")
	}
	if err := db.SaveTrail(cid, 10, 5, 0); err != nil {
		t.Fatal(err)
	}
	pres = writeRead(t, c, wire.MsgSelect, selectBody(cid, 0, false))
	scene = fieldU32(t, pres.Body, 5)
	waitCell(t, c, 8, 32)
	seq = 1
	writeFrame(t, c, wire.MsgMove, 1, moveBody(scene, seq, 5, 32))
	waitCell(t, c, 5, 32)
	seq++
	writeFrame(t, c, wire.MsgInteract, 1, interactBody(scene, seq))
	waitMapCell(t, c, "royalia", 48, 52)
	seq++
	writeFrame(t, c, wire.MsgMove, 1, moveBody(scene, seq, 46, 33))
	waitCell(t, c, 46, 33)
	writeFrame(t, c, wire.MsgQuest, 1, questBody(scene, 1, 2))
	waitTpl(t, c, 2200012)
	holds, err := db.Holdings(cid)
	if err != nil || !hasTpl(holds, 2200012, 1) {
		t.Fatalf("第二本书 %+v %v", holds, err)
	}
	_, _, _, kit, err = db.Trail(cid)
	if err != nil || kit != 1 {
		t.Fatalf("站定套 kit=%d %v", kit, err)
	}
}

func waitMapCell(t *testing.T, c net.Conn, mapKey string, x, y int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		f := readFrame(t, c)
		if f.ID == wire.MsgReject {
			t.Fatalf("换图被拒 %d", fieldU16(t, f.Body, 3))
		}
		if f.ID == wire.MsgScene && fieldStr(t, f.Body, 7) == mapKey && fieldU16(t, f.Body, 13) == x*4+2 && fieldU16(t, f.Body, 14) == y*4+2 {
			return
		}
	}
	t.Fatalf("超时，未到 %s (%d,%d)", mapKey, x, y)
}

func waitHit(t *testing.T, c net.Conn) (int, int64) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		f := readFrame(t, c)
		if f.ID == wire.MsgReject {
			t.Fatalf("普攻被拒 %d", fieldU16(t, f.Body, 3))
		}
		if f.ID == wire.MsgHit {
			return fieldU16(t, f.Body, 8), fieldQ(t, f.Body, 9)
		}
	}
	t.Fatal("没有命中帧")
	return 0, 0
}

func waitTpl(t *testing.T, c net.Conn, tpl int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		f := readFrame(t, c)
		if f.ID == wire.MsgReject {
			t.Fatalf("领书被拒 %d", fieldU16(t, f.Body, 3))
		}
		if f.ID == wire.MsgCell && int(fieldU32(t, f.Body, 15)) == tpl {
			return
		}
	}
	t.Fatalf("背包没有模板 %d", tpl)
}
