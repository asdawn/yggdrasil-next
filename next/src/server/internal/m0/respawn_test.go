package m0

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/wire"
)

func TestRespawnHandshakeAndReselect(t *testing.T) {
	db, dir := openDB(t)
	s := listen(t, mustPack(t), dir)
	defer s.Close()
	unsupported := dial(t, s.Addr())
	defer unsupported.Close()
	helloOffer(t, unsupported, contract.SupportedCaps&^contract.BitMobView)
	c := dial(t, s.Addr())
	defer c.Close()
	helloOffer(t, c, contract.SupportedCaps)
	if writeRead(t, c, wire.MsgReg, authBody("spawnwatch", "secret")).ID != wire.MsgAuthOK {
		t.Fatal("register")
	}
	readFrame(t, c)
	rec := writeRead(t, c, wire.MsgCreate, createBody("aabbccddeeff112233445566778899dd", "候甲", 1, 1, 1, 1))
	cid := fieldQ(t, rec.Body, 6)
	if err := db.SavePlace(cid, "elfwood", 68, 32, 0, 0); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		writeFrame(t, c, wire.MsgSelect, 1, selectBody(cid, 0, false))
		pres := waitID(t, c, wire.MsgPresence)
		page := waitID(t, c, wire.MsgMobView)
		if zone := fieldStr(t, page.Body, 3); zone != "elfwood.post" {
			t.Fatal("wrong zone", zone)
		}
		f := waitID(t, c, wire.MsgRespawn)
		if fieldU32(t, f.Body, 1) != fieldU32(t, pres.Body, 5) || fieldStr(t, f.Body, 2) != "elfwood.post" || fieldU32(t, f.Body, 3) == 0 || fieldStr(t, f.Body, 4) != "破门兽" || fieldU16(t, f.Body, 5) != 72 || fieldU16(t, f.Body, 6) != 32 || fieldU8(t, f.Body, 7) != 1 || fieldU16(t, f.Body, 8) != 0 {
			t.Fatal("bad objective projection", fieldMap(t, f.Body))
		}
	}
}
