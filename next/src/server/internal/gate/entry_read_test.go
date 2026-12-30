package gate

import (
	"database/sql"
	"net"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/directory"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/sim"
)

func entryWorld(t *testing.T) (*NxServer, *nxstore.DB, *sql.DB, directory.Outcome) {
	t.Helper()
	root := t.TempDir()
	if err := nxstore.Init(root, "next"); err != nil {
		t.Fatal(err)
	}
	db, err := nxstore.Open(root, "next")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s := &NxServer{pack: atlasPack(t), cap: new(sim.Capital), dir: directory.New(db), parties: newCityParties()}
	acc, err := db.Register("entry", nxstore.HashPass("local"))
	if err != nil {
		t.Fatal(err)
	}
	op := make([]byte, 16)
	p, err := db.CreatePerson(acc.AID, op, op, nxstore.Person{Name: "entry", Track: 1, Job: 1, Sex: 1, Look: 1, Level: 1, MapKey: "grassland"}, 1001001, 1)
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.dir.Select(acc.AID, p.CID, 0, false, 1)
	if err != nil || !out.OK {
		t.Fatal(out, err)
	}
	f := url.URL{Path: filepath.ToSlash(filepath.Join(root, "world.sqlite"))}
	raw, err := sql.Open("sqlite", "file:"+f.EscapedPath()+"?mode=rw")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { raw.Close() })
	return s, db, raw, out
}

func entryActor(t *testing.T, s *NxServer, out directory.Outcome) *nxConn {
	t.Helper()
	srv, client := net.Pipe()
	t.Cleanup(func() { srv.Close(); client.Close() })
	n := &nxConn{s: s, c: srv, conn: 1, aid: out.Person.AID, offered: contract.SupportedCaps, out: make(chan []byte, 256)}
	n.beginPlay(out)
	n.mu.Lock()
	if n.tickStop != nil {
		n.stopTickLocked()
	}
	n.mu.Unlock()
	s.workers.Wait()
	return n
}

func TestEntryReadFailure(t *testing.T) {
	s, db, raw, out := entryWorld(t)
	p := out.Person
	if err := db.SaveTrail(p.CID, 13, 5, 5|lessonSecondRune); err != nil {
		t.Fatal(err)
	}
	if err := db.SavePlace(p.CID, "grassland", 24, 32, 0, 23); err != nil {
		t.Fatal(err)
	}
	// Break one scan at a time in this disposable world. Other entry
	// queries still succeed, so a missing check would start a partial actor.
	exec := func(t *testing.T, q string) {
		t.Helper()
		r, err := raw.Exec(q, p.CID)
		if err != nil {
			t.Fatal(q, err)
		}
		if count, err := r.RowsAffected(); err != nil || count != 1 {
			t.Fatal(q, count, err)
		}
	}
	old := &actor{cid: p.CID, level: 1, mp: 9, maxMP: 100, castNext: 45}
	s.fieldHolds.store(old, 0)
	enter := func(t *testing.T) *nxConn { return entryActor(t, s, out) }
	for _, tc := range []struct{ name, bad, fix string }{
		{"trail", "UPDATE roster SET fangs='bad' WHERE cid=?", "UPDATE roster SET fangs=5 WHERE cid=?"},
		{"stats", "UPDATE roster SET vit_n='bad' WHERE cid=?", "UPDATE roster SET vit_n=0 WHERE cid=?"},
		{"wallet", "UPDATE wallet SET coin='bad' WHERE cid=?", "UPDATE wallet SET coin=31 WHERE cid=?"},
		{"bag", "UPDATE roster SET bag_rev='bad' WHERE cid=?", "UPDATE roster SET bag_rev=1 WHERE cid=?"},
		{"road", "INSERT INTO road_progress(world,cid,flags) VALUES('next',?,'bad')", "DELETE FROM road_progress WHERE cid=?"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exec(t, tc.bad)
			defer exec(t, tc.fix)
			n := enter(t)
			if n.act != nil || len(n.out) != 0 || s.fieldHolds.byCID[p.CID].castNext != 45 {
				t.Errorf("partial actor=%v frames=%d hold=%d", n.act != nil, len(n.out), s.fieldHolds.byCID[p.CID].castNext)
			}
			if err := n.c.SetReadDeadline(time.Now()); err == nil {
				t.Error("socket still accepts input")
			}
			n.endPlay(true)
		})
	}
	n := enter(t)
	a := n.act
	if a == nil || a.hp != 23 || a.mp != 9 || a.castNext != 45 || a.hunt.Beasts != 13 || a.hunt.Fangs != 5 || !a.hunt.Book2 || !a.hunt.Book3 || a.advances != lessonSecondRune {
		t.Fatal("missing state after successful retry")
	}
	// A failed refresh on the same connection must keep the live state.
	for len(n.out) > 0 {
		<-n.out
	}
	oldCoins, oldRev := a.coins, a.walletRev
	exec(t, "UPDATE wallet SET coin=99,rev=rev+1 WHERE cid=?")
	exec(t, "UPDATE roster SET bag_rev='bad' WHERE cid=?")
	n.beginPlay(out)
	if n.act != a || a.coins != oldCoins || a.walletRev != oldRev || len(n.out) != 0 || n.c.SetReadDeadline(time.Now()) == nil {
		t.Fatal("partial same-scene refresh")
	}
	exec(t, "UPDATE roster SET bag_rev=1 WHERE cid=?")
	n.endPlay(true)
}
