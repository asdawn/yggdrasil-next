package gate

import (
	"bytes"
	"io"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"reliquia/server/internal/wire"
)

type countedWriter struct {
	net.Conn
	sizes  []int
	limits []time.Duration
}

func (c *countedWriter) Write(b []byte) (int, error) {
	c.sizes = append(c.sizes, len(b))
	return c.Conn.Write(b)
}

func (c *countedWriter) SetWriteDeadline(deadline time.Time) error {
	c.limits = append(c.limits, time.Until(deadline))
	return c.Conn.SetWriteDeadline(deadline)
}

func TestQueuedWriterOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Leave the first stream unread throughout the second one's snapshot.
		slow, blocked := net.Pipe()
		defer slow.Close()
		defer blocked.Close()
		other := &nxConn{c: slow}
		stopSlow := other.startWriter()
		defer stopSlow()
		other.send(wire.MsgPong, []byte("other"))
		synctest.Wait()

		server, peer := net.Pipe()
		defer server.Close()
		defer peer.Close()
		conn := &countedWriter{Conn: server}
		n := &nxConn{c: conn, seq: 65533}
		stop := n.startWriter()
		defer stop()
		var want []byte
		send := func(id uint16, body []byte) {
			t.Helper()
			frame, err := wire.Encode(id, n.seq+1, body)
			if err != nil {
				t.Fatal(err)
			}
			want = append(want, frame...)
			n.send(id, body)
		}
		start := time.Now()
		send(wire.MsgBegin, nil)
		synctest.Wait()
		if len(conn.sizes) != 1 || conn.sizes[0] != wire.HeadLen {
			t.Fatal("single frame waited for another", conn.sizes)
		}
		for i := range 203 {
			size := 119
			if i%37 == 0 {
				size = wire.MaxBody
			}
			send(wire.MsgCell, bytes.Repeat([]byte{byte(i)}, size))
		}
		send(wire.MsgEnd, nil)
		send(wire.MsgHit, []byte("hit"))
		got := make([]byte, len(want))
		if _, err := io.ReadFull(peer, got); err != nil || !bytes.Equal(got, want) {
			t.Fatal("incomplete or reordered snapshot", err)
		}
		synctest.Wait()
		if elapsed := time.Since(start); elapsed != 0 || len(conn.sizes) > 8 || len(conn.sizes) != len(conn.limits) {
			t.Fatal("writer budget", elapsed, len(conn.sizes), len(conn.limits))
		}
		for i, size := range conn.sizes {
			if size > 8<<10 || conn.limits[i] != 2*time.Second {
				t.Fatal("burst size or timeout", i, size, conn.limits[i])
			}
		}
		t.Log("bytes per write", conn.sizes)
		first, _ := wire.Encode(wire.MsgPong, 1, []byte("other"))
		if _, err := io.ReadFull(blocked, got[:len(first)]); err != nil || !bytes.Equal(got[:len(first)], first) {
			t.Fatal("blocked connection changed", err)
		}
	})
}

func TestQueuedWriterTinyFrames(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server, peer := net.Pipe()
		defer server.Close()
		defer peer.Close()
		conn := &countedWriter{Conn: server}
		n := &nxConn{c: conn}
		stop := n.startWriter()
		defer stop()
		n.send(wire.MsgPong, nil)
		synctest.Wait()
		for range 128 {
			n.send(wire.MsgPong, nil)
		}
		if _, err := io.ReadFull(peer, make([]byte, 129*wire.HeadLen)); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if len(conn.sizes) != 3 || conn.sizes[1] != 64*wire.HeadLen || conn.sizes[2] != 64*wire.HeadLen {
			t.Fatal("tiny frames must also respect the frame limit", conn.sizes)
		}
	})
}

func TestQueuedWriterStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server, peer := net.Pipe()
		defer server.Close()
		defer peer.Close()
		conn := &countedWriter{Conn: server}
		n := &nxConn{c: conn}
		stop := n.startWriter()
		n.send(wire.MsgPong, nil)
		synctest.Wait()
		for range 32 {
			n.send(wire.MsgCell, nil)
		}
		stop()
		if _, err := io.ReadFull(peer, make([]byte, wire.HeadLen)); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if len(conn.sizes) != 1 {
			t.Fatal("stopped writer started another batch", conn.sizes)
		}
	})
}

func TestQueuedWriterTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server, peer := net.Pipe()
		defer server.Close()
		defer peer.Close()
		n := &nxConn{c: server}
		stop := n.startWriter()
		defer stop()
		n.send(wire.MsgPong, nil)
		synctest.Wait()
		for range 4 {
			n.send(wire.MsgCell, []byte{1, 2})
		}
		// First frame, one complete cell and a partial header in one batch.
		buf := make([]byte, wire.HeadLen*2+2+3)
		if _, err := io.ReadFull(peer, buf); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		n.send(wire.MsgHit, nil)
		time.Sleep(3 * time.Second)
		synctest.Wait()
		_ = peer.SetReadDeadline(time.Now().Add(time.Second))
		if _, err := peer.Read(buf); err != io.EOF {
			t.Fatal("partial batch must end in EOF", err)
		}
	})
}
