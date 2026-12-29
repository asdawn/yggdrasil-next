package directory

import (
	"testing"
	"time"

	"reliquia/server/internal/nxstore"
)

func TestIndexedPresenceLifecycle(t *testing.T) {
	root := t.TempDir()
	if err := nxstore.Init(root, "next"); err != nil {
		t.Fatal(err)
	}
	db, err := nxstore.Open(root, "next")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a, err := db.Register("presence", nxstore.HashPass("local"))
	if err != nil {
		t.Fatal(err)
	}
	d := New(db)
	start := time.Unix(1000, 0)
	d.At(start)
	first, err := d.Create(a.AID, []byte("presence-check-1"), 0, "Scout", 1, 1, 1)
	if err != nil || !first.OK {
		t.Fatal("first", first, err)
	}
	second, err := d.Create(a.AID, []byte("presence-check-2"), 0, "Sage", 1, 1, 2)
	if err != nil || !second.OK {
		t.Fatal("second", second, err)
	}
	cid, other := first.Person.CID, second.Person.CID
	selectChar := func(id int64, take bool, conn uint64) {
		t.Helper()
		out, err := d.Select(a.AID, id, 0, take, conn)
		if err != nil || !out.OK || len(d.byCID) != 1 || d.byCID[id] != d.live[a.AID] {
			t.Fatal("select", out, err)
		}
	}
	rows := []PartyVital{{CID: other}, {CID: cid}, {CID: 0}, {CID: cid}}
	check := func(id int64, key string, hp, x, y int) {
		t.Helper()
		d.FillVitals(rows)
		for _, r := range rows {
			want := PartyVital{CID: r.CID}
			if key != "" && r.CID == id {
				want.MapKey, want.HP, want.MaxHP = key, hp, 100
				want.X, want.Y = x, y
				want.Job = 1
				if id == other {
					want.Job = 2
				}
			}
			got, ok := d.PlaceOf(r.CID)
			if got != want.MapKey || ok != (want.MapKey != "") || r != want {
				t.Fatalf("cid=%d place=%q ok=%t got=%+v want=%+v", r.CID, got, ok, r, want)
			}
		}
		seats := d.Seen(0)
		if key == "" {
			if len(seats) != 0 {
				t.Fatal("hidden", seats)
			}
		} else if len(seats) != 1 || seats[0].CID != id || seats[0].MapKey != key || seats[0].HP != hp {
			t.Fatal("public", seats)
		}
	}
	selectChar(cid, false, 1)
	d.Note(cid, 1, 2, 80, 100, "", "grassland", 0, 0, 0, Outfit{})
	check(cid, "grassland", 80, 1, 2)
	d.Note(cid, 3, 4, 66, 100, "", "", 0, 0, 0, Outfit{})
	check(cid, "", 0, 0, 0)
	d.Note(cid, 3, 4, 66, 100, "", "cave", 0, 0, 0, Outfit{})
	d.DropConn(1)
	d.Note(cid, 1, 2, 55, 100, "", "grassland", 0, 0, 0, Outfit{})
	check(cid, "", 0, 0, 0)
	d.At(start.Add(59 * time.Second))
	selectChar(cid, true, 2)
	check(cid, "cave", 66, 3, 4)
	selectChar(cid, true, 3)
	if out, err := d.Leave(a.AID, cid, 2); err != nil || out.OK {
		t.Fatal("stale leave", out, err)
	}
	d.DropConn(2)
	check(cid, "cave", 66, 3, 4)
	d.DropConn(3)
	d.At(start.Add(119 * time.Second))
	if d.LiveCount() != 0 || len(d.byCID) != 0 {
		t.Fatal("expired index", d.byCID)
	}
	check(cid, "", 0, 0, 0)
	selectChar(other, false, 4)
	d.Note(other, 0, 1, 50, 100, "", "arcana", 0, 0, 0, Outfit{})
	d.Note(cid, 2, 3, 90, 100, "", "tower", 0, 0, 0, Outfit{})
	check(other, "arcana", 50, 0, 1)
	if out, err := d.Leave(a.AID, other, 4); err != nil || !out.OK || len(d.byCID) != 0 {
		t.Fatal("leave", out, err)
	}
	check(other, "", 0, 0, 0)
}

func TestPartyVitalConsistency(t *testing.T) {
	d := New(nil)
	p := &presence{CID: 5001, Conn: 1, Scene: 1, MapKey: "grassland", Job: 1, HP: 40, MaxHP: 50, X: 1, Y: 2}
	d.live[1], d.byCID[p.CID] = p, p
	visible := PartyVital{CID: 5001, MapKey: "grassland", Job: 1, HP: 40, MaxHP: 50, X: 1, Y: 2}
	hidden := PartyVital{CID: 5001}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 2000; i++ {
			d.Note(5001, 20, 30, 45, 60, "", "", 0, 0, 0, Outfit{})
			d.Note(5001, 1, 2, 40, 50, "", "grassland", 0, 0, 0, Outfit{})
		}
	}()
	rows := []PartyVital{visible, hidden, visible, hidden, visible}
	for i := 0; i < 2000; i++ {
		d.FillVitals(rows)
		if rows[0] != visible && rows[0] != hidden {
			t.Errorf("private data visible: %+v", rows)
			break
		}
		for _, row := range rows[1:] {
			if row != rows[0] {
				t.Errorf("inconsistent party snapshot: %+v", rows)
				break
			}
		}
		peers := d.SeenOnMap(0, "grassland")
		if len(peers) > 1 || len(peers) == 1 && (peers[0].HP != 40 || peers[0].MaxHP != 50) {
			t.Errorf("inconsistent map snapshot: %+v", peers)
			break
		}
	}
	<-done
}

func BenchmarkPartyVitals(b *testing.B) {
	d := New(nil)
	for i := 1; i <= 500; i++ {
		cid := int64(1000 + i)
		p := &presence{CID: cid, Conn: uint64(i), Scene: uint32(i), MapKey: "grassland", Job: 1, HP: 40, MaxHP: 50}
		d.live[int64(i)], d.byCID[cid] = p, p
	}
	rows := []PartyVital{{CID: 1001}, {CID: 1102}, {CID: 1203}, {CID: 1304}, {CID: 1500}}
	b.ReportAllocs()
	for b.Loop() {
		d.FillVitals(rows)
	}
}

func TestSeenOnMapExactRoom(t *testing.T) {
	d := New(nil)
	for i, key := range []string{"maze0_1_1", "maze0_1_1", "maze0_1_2", "maze0_2_1", "", "grassland", "maze0_1_1"} {
		cid := int64(i + 1)
		p := &presence{MapKey: key, Conn: uint64(cid), Scene: uint32(cid), CID: cid, HP: 50}
		d.live[cid], d.byCID[cid] = p, p
	}
	d.DropConn(7)
	if len(d.SeenOnMap(1, "")) != 0 || len(d.SeenOnMap(1, "maze")) != 0 || len(d.Seen(1)) != 4 {
		t.Fatal("private or disconnected visibility")
	}
	roster := map[int64]int64{1: 4, 2: 6, 3: 6, 4: 1, 5: 1, 6: 0, 7: 6, 8: 9}
	d.FilterPartyOnMap(1, "maze0_1_1", roster)
	if len(roster) != 2 || roster[1] != 4 || roster[2] != 6 {
		t.Fatal("wrong party candidates", roster)
	}
	d.FilterPartyOnMap(1, "", roster)
	if len(roster) != 1 || roster[1] != 4 {
		t.Fatal("private source", roster)
	}
	got := d.SeenOnMap(1, "maze0_1_1")
	if len(got) != 1 || got[0].CID != 2 || got[0].EID != PeerEID(2) {
		t.Fatal("room", got)
	}
	d.Note(2, 12, 14, 33, 50, "", "maze0_1_2", 0, 0, 0, Outfit{})
	if len(d.SeenOnMap(1, "maze0_1_1")) != 0 || len(d.SeenOnMap(1, "maze0_1_2")) != 2 || got[0].HP != 50 {
		t.Fatal("stale or mutable view", got)
	}
}
