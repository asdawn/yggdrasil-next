package m0

import (
	"net"
	"reliquia/server/internal/contract"
	"reliquia/server/internal/wire"
	"strings"
	"testing"
)

func TestFirstNightBooks(t *testing.T) {
	p := mustPack(t)
	for j, base := range []int{2200010, 2200030, 2200020} {
		for slot := 2; slot <= 4; slot++ {
			if id, ok := p.BookTemplate(j+1, slot); !ok || id != base+slot {
				t.Fatal(j, slot, id)
			}
		}
	}
	p.Items = append(p.Items, p.Items...)
	if _, ok := p.BookTemplate(1, 2); ok {
		t.Fatal("duplicate")
	}
}
func TestTwoClientsOneMob(t *testing.T) {
	_, dir := openDB(t)
	s := listen(t, mustPack(t), dir)
	defer s.Close()
	join := func(name string) net.Conn {
		c := dial(t, s.Addr())
		t.Cleanup(func() { c.Close() })
		helloOffer(t, c, contract.SupportedCaps)
		if writeRead(t, c, wire.MsgReg, authBody(name, "secret")).ID != wire.MsgAuthOK {
			t.Fatal("reg")
		}
		readFrame(t, c)
		r := writeRead(t, c, wire.MsgCreate, createBody(strings.Repeat(name[:1], 32), name, 1, 1, 1, 1))
		pr := writeRead(t, c, wire.MsgSelect, selectBody(fieldQ(t, r.Body, 6), 0, false))
		scene := fieldU32(t, pr.Body, 5)
		waitCell(t, c, 48, 28)
		writeFrame(t, c, wire.MsgMove, 1, moveBody(scene, 1, 48, 55))
		waitCell(t, c, 48, 55)
		writeFrame(t, c, wire.MsgInteract, 1, interactBody(scene, 2))
		waitMapCell(t, c, "grassland", 8, 32)
		return c
	}
	a, b := join("alpha"), join("beta")
	read := func(c net.Conn) (uint32, string) {
		for i := 0; i < 500; i++ {
			f := readFrame(t, c)
			if f.ID != wire.MsgMobView {
				continue
			}
			fields := fieldMap(t, f.Body)
			row, ok := wire.Str(fields[5])
			if !ok || !strings.Contains(row, "乳狼") {
				t.Fatal(row)
			}
			return fieldU32(t, f.Body, 2), row
		}
		t.Fatal("no mobs")
		return 0, ""
	}
	ra, xa := read(a)
	rb, xb := read(b)
	for i := 0; i < 500; i++ {
		if ra == rb {
			if xa != xb {
				t.Fatalf("divergent %s / %s", xa, xb)
			}
			return
		}
		if ra < rb {
			ra, xa = read(a)
		} else {
			rb, xb = read(b)
		}
	}
	t.Fatal("no common field update")
}

// A fresh presence clears the client's view even if the actor stays in camp.
func TestReselectRefreshesStaticMobs(t *testing.T) {
	db, dir := openDB(t)
	s := listen(t, mustPack(t), dir)
	defer s.Close()
	c := dial(t, s.Addr())
	defer c.Close()
	helloOffer(t, c, contract.SupportedCaps)
	if writeRead(t, c, wire.MsgReg, authBody("camp1", "secret")).ID != wire.MsgAuthOK {
		t.Fatal("registration failed")
	}
	readFrame(t, c)
	r := writeRead(t, c, wire.MsgCreate, createBody(strings.Repeat("b", 32), "营甲", 1, 1, 1, 1))
	cid := fieldQ(t, r.Body, 6)
	if err := db.SavePlace(cid, "grassland", 8, 32, 0, 0); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		writeFrame(t, c, wire.MsgSelect, 1, selectBody(cid, 0, false))
		p := waitID(t, c, wire.MsgPresence)
		waitMapCell(t, c, "grassland", 8, 32)
		view := waitID(t, c, wire.MsgMobView)
		if fieldU32(t, view.Body, 1) != fieldU32(t, p.Body, 5) || fieldU8(t, view.Body, 4) == 0 {
			t.Fatal("missing camp view")
		}
	}
}
