package m0

import (
	"net"
	"strings"
	"testing"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/wire"
)

// Exercise the live TCP reader with a split header and delayed payload.
type slowFieldLink struct{ net.Conn }

func (c slowFieldLink) Write(frame []byte) (int, error) {
	sent := 0
	for _, end := range []int{3, wire.HeadLen, len(frame)} {
		if end <= sent || end > len(frame) {
			continue
		}
		if sent != 0 {
			time.Sleep(40 * time.Millisecond)
		}
		n, err := c.Conn.Write(frame[sent:end])
		sent += n
		if err != nil {
			return sent, err
		}
	}
	return sent, nil
}

func TestWildDelayedReconnect(t *testing.T) {
	db, dir := openDB(t)
	srv := listen(t, mustPack(t), dir)
	defer srv.Close()
	connect := func() net.Conn {
		c := slowFieldLink{dial(t, srv.Addr())}
		t.Cleanup(func() { c.Close() })
		helloOffer(t, c, contract.SupportedCaps)
		return c
	}
	a := connect()
	auth := writeRead(t, a, wire.MsgReg, authBody("wildlink", "secret"))
	token := fieldStr(t, auth.Body, 2)
	readFrame(t, a)
	rec := writeRead(t, a, wire.MsgCreate, createBody(strings.Repeat("d", 32), "远行", 1, 2, 2, 3))
	cid := fieldQ(t, rec.Body, 6)
	const x, y = 548, 111
	if err := db.SavePlace(cid, "grassland", x, y, 0, 0); err != nil {
		t.Fatal(err)
	}
	writeRead(t, a, wire.MsgSelect, selectBody(cid, 0, false))
	waitMapCell(t, a, "grassland", x, y)
	a.Close()
	b := connect()
	if writeRead(t, b, wire.MsgLogin, authTokenBody("wildlink", token)).ID != wire.MsgAuthOK {
		t.Fatal("login after disconnect")
	}
	readFrame(t, b)
	writeRead(t, b, wire.MsgSelect, selectBody(cid, 0, true))
	waitMapCell(t, b, "grassland", x, y)
}
