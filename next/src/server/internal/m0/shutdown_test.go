package m0

import (
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/wire"
)

func TestServerCloseDrainsPeers(t *testing.T) {
	t.Run("saved", func(t *testing.T) { closeWithPeers(t, false) })
	t.Run("store unavailable", func(t *testing.T) { closeWithPeers(t, true) })
}

func closeWithPeers(t *testing.T, storageLost bool) {
	t.Helper()
	pack := mustPack(t)
	db, dir := openDB(t)
	s := listen(t, pack, dir)
	defer s.Close()

	partial := dial(t, s.Addr())
	defer partial.Close()
	if f := writeRead(t, partial, wire.MsgHello, u16Body(1, contract.NextWire)); f.ID != wire.MsgWelcome {
		t.Fatalf("welcome %x", f.ID)
	}
	ready := dial(t, s.Addr())
	defer ready.Close()
	hello(t, ready)
	active := dial(t, s.Addr())
	defer active.Close()
	helloOffer(t, active, contract.SupportedCaps)
	if f := writeRead(t, active, wire.MsgReg, authBody("closing", "test-only")); f.ID != wire.MsgAuthOK {
		t.Fatalf("auth %x", f.ID)
	}
	waitID(t, active, wire.MsgPerson)
	rec := writeRead(t, active, wire.MsgCreate, createBody("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "离营甲", 1, 1, 1, 1))
	if rec.ID != wire.MsgReceipt {
		t.Fatalf("create %x", rec.ID)
	}
	cid := fieldQ(t, rec.Body, 6)
	pres := writeRead(t, active, wire.MsgSelect, selectBody(cid, 0, false))
	if pres.ID != wire.MsgPresence || fieldU8(t, pres.Body, 2) != contract.StateLive {
		t.Fatalf("presence %x", pres.ID)
	}
	waitCell(t, active, 48, 28)
	writeFrame(t, active, wire.MsgMove, 1, moveBody(fieldU32(t, pres.Body, 5), 1, 48, 29))
	waitCell(t, active, 48, 29)
	if len(dir.Seen(0)) != 1 || dir.LiveCount() != 1 {
		t.Fatal("not live")
	}
	if storageLost {
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if err := s.Close(); err == nil || !strings.Contains(err.Error(), "保存角色位置失败") {
				t.Fatal("missing save error", err)
			}
		}
	} else if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// The disconnected seat is held for 60 seconds, but no other client
	// should see a live actor once Close returns.
	if got := len(dir.Seen(0)); got != 0 || dir.LiveCount() != 1 {
		t.Errorf("visible after Close: %d, held: %d", got, dir.LiveCount())
	}
	dir.At(time.Now().Add(61 * time.Second))
	if dir.LiveCount() != 0 {
		t.Error("seat still occupied after reconnect grace")
	}
	if !storageLost {
		if p, err := db.Person(cid); err != nil || p.X != 48 || p.Y != 29 {
			t.Errorf("last position not saved: (%d,%d) %v", p.X, p.Y, err)
		}
	}

	for _, peer := range []net.Conn{partial, ready, active} {
		if err := peer.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		_, err := io.Copy(io.Discard, peer)
		if e, ok := err.(net.Error); ok && e.Timeout() {
			t.Errorf("client %s still connected", peer.LocalAddr())
		}
	}
}

func TestServerCloseConcurrent(t *testing.T) {
	_, dir := openDB(t)
	s := listen(t, mustPack(t), dir)
	defer s.Close()
	var clients []net.Conn
	for range 8 {
		c := dial(t, s.Addr())
		defer c.Close()
		clients = append(clients, c)
	}
	var waits sync.WaitGroup
	for range 6 {
		waits.Go(func() {
			if err := s.Close(); err != nil {
				t.Error("repeated Close", err)
			}
		})
	}
	waits.Wait()
	for _, c := range clients {
		if err := c.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Read(make([]byte, 1)); err == nil {
			t.Error("unexpected server data")
		} else if e, ok := err.(net.Error); ok && e.Timeout() {
			t.Error("accept race left a live socket")
		}
	}
}
