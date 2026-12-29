package m0

import (
	"strings"
	"testing"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/wire"
)

func TestCampRestSnapshotAndTakeover(t *testing.T) {
	db, dir := openDB(t)
	srv := listen(t, mustPack(t), dir)
	defer srv.Close()
	c := dial(t, srv.Addr())
	defer c.Close()
	helloOffer(t, c, contract.SupportedCaps)
	writeRead(t, c, wire.MsgReg, authBody("restcamp", "secret"))
	readFrame(t, c)
	rec := writeRead(t, c, wire.MsgCreate, satchelCreate(createBody(strings.Repeat("e", 32), "营火", 1, 1, 1, 1), 1))
	cid := fieldQ(t, rec.Body, 6)
	if err := db.SavePlace(cid, "grassland", 8, 32, 0, 1); err != nil {
		t.Fatal(err)
	}
	other := dial(t, srv.Addr())
	defer other.Close()
	helloOffer(t, other, contract.SupportedCaps)
	writeRead(t, other, wire.MsgLogin, authBody("restcamp", "secret"))
	readFrame(t, other)

	start := time.Now()
	writeFrame(t, c, wire.MsgSelect, 1, selectBody(cid, 0, false))
	before := waitID(t, c, wire.MsgSelf).Body
	if hp := fieldU32(t, before, 17); hp != 1 {
		t.Fatalf("HP at entry %d", hp)
	}
	want := 1 + max(1, int(fieldU32(t, before, 18))*5/100)
	for {
		hp, _, _, _, err := db.Trail(cid)
		if err != nil {
			t.Fatal(err)
		}
		if hp > 1 {
			break
		}
		if time.Since(start) > 10*time.Second {
			t.Fatalf("no camp recovery after %s, saved HP %d", time.Since(start), hp)
		}
		time.Sleep(100 * time.Millisecond)
	}
	elapsed := time.Since(start)
	if elapsed < 4900*time.Millisecond {
		t.Fatalf("early recovery at %s", elapsed)
	}
	after := waitID(t, c, wire.MsgSelf).Body
	if hp := int(fieldU32(t, after, 17)); hp != want || fieldU32(t, after, 19) != fieldU32(t, before, 19) {
		t.Fatalf("first pulse HP %d want %d, MP %d", hp, want, fieldU32(t, after, 19))
	}
	if h := waitID(t, c, wire.MsgText).Body; fieldStr(t, h, 5) != "休整" || !strings.Contains(fieldStr(t, h, 6), "站定") {
		t.Fatal("missing rest hint")
	}
	if online := dir.Seen(0); len(online) != 1 || online[0].HP < want {
		t.Fatalf("party vitals %+v", online)
	}
	writeFrame(t, other, wire.MsgSelect, 1, selectBody(cid, 0, true))
	resumed := waitID(t, other, wire.MsgSelf).Body
	saved, _, _, _, err := db.Trail(cid)
	if err != nil || saved < want || int(fieldU32(t, resumed, 17)) != saved {
		t.Fatalf("takeover HP %d, saved %d, err %v", fieldU32(t, resumed, 17), saved, err)
	}
	t.Logf("first pulse at %s, HP 1 -> %d/%d, takeover HP %d", elapsed, want, fieldU32(t, before, 18), saved)
}
