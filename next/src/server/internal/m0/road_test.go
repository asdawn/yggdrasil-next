package m0

import (
	"fmt"
	"net"
	"strings"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/wire"
)

func roadEntry(scene, seq uint32, verb byte) []byte {
	body := interactBody(scene, seq)
	body[len(body)-1] = verb
	return body
}

func roadKeys(scene, id, seq, tick uint32, keys byte) []byte {
	var b wire.Builder
	b.U32(1, scene)
	b.U32(2, id)
	b.U32(3, seq)
	b.U32(4, tick)
	b.U8(5, keys)
	body, _ := b.Bytes()
	return body
}

func TestRoadLoopback(t *testing.T) {
	db, dir := openDB(t)
	srv := listen(t, mustPack(t), dir)
	defer srv.Close()
	join := func(i int, caps uint32) (net.Conn, int64, uint32) {
		c := dial(t, srv.Addr())
		t.Cleanup(func() { c.Close() })
		helloOffer(t, c, caps)
		name := fmt.Sprintf("lion%d", i)
		if writeRead(t, c, wire.MsgReg, authBody(name, "secret")).ID != wire.MsgAuthOK {
			t.Fatal("register")
		}
		readFrame(t, c)
		rec := writeRead(t, c, wire.MsgCreate, createBody(fmt.Sprintf("%032x", i), name, 1, 1, 1, 1))
		cid := fieldQ(t, rec.Body, 6)
		if err := db.SavePlace(cid, "royalia", 48, 55, 0, 0); err != nil {
			t.Fatal(err)
		}
		pres := writeRead(t, c, wire.MsgSelect, selectBody(cid, 0, false))
		waitCell(t, c, 48, 55)
		return c, cid, fieldU32(t, pres.Body, 5)
	}
	a, ca, sa := join(1, contract.SupportedCaps)
	b, cb, sb := join(2, contract.SupportedCaps)
	old, _, sc := join(3, contract.SupportedCaps&^contract.BitRoad)
	writeFrame(t, old, wire.MsgInteract, 1, roadEntry(sc, 1, 2))
	waitCode(t, old, contract.CodeCaps)
	writeFrame(t, old, wire.MsgInteract, 1, interactBody(sc, 2))
	waitMapCell(t, old, "grassland", 8, 32)

	writeFrame(t, a, wire.MsgParty, 1, partyBody(sa, 1, 0))
	waitMember(t, a, ca, 1)
	writeFrame(t, a, wire.MsgParty, 1, partyBody(sa, 2, cb))
	waitMember(t, b, cb, 2)
	writeFrame(t, b, wire.MsgParty, 1, partyBody(sb, 3, 0))
	waitMember(t, b, cb, 1)
	writeFrame(t, a, wire.MsgInteract, 1, roadEntry(sa, 1, 2))
	writeFrame(t, b, wire.MsgInteract, 1, roadEntry(sb, 1, 3))

	// Hold B's reader back until A has seen ten complete shared ticks.
	var id, first uint32
	views := map[uint32]string{}
	for len(views) < 10 {
		f := waitID(t, a, wire.MsgRoadView)
		if len(f.Body) > wire.MaxBody {
			t.Fatal("oversize")
		}
		if _, ok := fieldMap(t, f.Body)[6]; !ok {
			continue
		}
		tick := fieldU32(t, f.Body, 3)
		if len(views) == 0 {
			first = tick
			id = fieldU32(t, f.Body, 2)
		}
		if tick != first+uint32(len(views)) || id == 0 {
			t.Fatal("tick gap", tick)
		}
		player := fieldStr(t, f.Body, 5)
		if !strings.Contains(player, ",3,1,巨剑,") || !strings.Contains(fieldStr(t, f.Body, 6), ",4,1,盾剑,") {
			t.Fatal("wrong job or variant")
		}
		views[tick] = fieldStr(t, f.Body, 4) + player + fieldStr(t, f.Body, 6)
	}
	for len(views) > 0 {
		f := waitID(t, b, wire.MsgRoadView)
		tick := fieldU32(t, f.Body, 3)
		if tick < first {
			continue
		}
		if fieldU32(t, f.Body, 2) != id || views[tick] != fieldStr(t, f.Body, 4)+fieldStr(t, f.Body, 5)+fieldStr(t, f.Body, 6) {
			t.Fatal("players saw different ticks", tick)
		}
		delete(views, tick)
	}
	writeFrame(t, a, wire.MsgMove, 1, moveBody(sa, 2, 48, 54))
	waitCode(t, a, contract.CodePhase)
	writeFrame(t, a, wire.MsgRoadInput, 1, roadKeys(sa, id, 1, first+9, 128))
	waitID(t, a, wire.MsgRoadExit)
	waitCell(t, a, 48, 55)
	writeFrame(t, b, wire.MsgRoadInput, 1, roadKeys(sb, id, 1, first+9, 128))
	waitID(t, b, wire.MsgRoadExit)
	// The next room is a solo run. A party now waits for all its members.
	writeFrame(t, a, wire.MsgParty, 1, partyBody(sa, 5, 0))
	waitMember(t, a, ca, 0)
	writeFrame(t, a, wire.MsgInteract, 1, roadEntry(sa, 2, 2))
	next := waitID(t, a, wire.MsgRoadView)
	room := fieldU32(t, next.Body, 2)
	if room == id {
		t.Fatal("room id reused")
	}
	writeFrame(t, a, wire.MsgRoadInput, 1, roadKeys(sa, id, 20, 1, 128))
	writeFrame(t, a, wire.MsgRoadInput, 1, roadKeys(sa, id, 21, 1, 64))
	writeFrame(t, a, wire.MsgRoadInput, 1, roadKeys(sa, room, 1, 1, 16))
	for {
		f := readFrame(t, a)
		if f.ID == wire.MsgRoadExit {
			t.Fatal("old exit affected new room")
		}
		if f.ID != wire.MsgRoadView {
			continue
		}
		if strings.HasPrefix(fieldStr(t, f.Body, 4), "aim,") && strings.Split(fieldStr(t, f.Body, 4), ",")[2] == "218" {
			break
		}
		if fieldU32(t, f.Body, 3) > 12 {
			t.Fatal("stale controls interfered with primary attack")
		}
	}
}
