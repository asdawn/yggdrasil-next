package gate

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"reliquia/server/internal/next/night"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/sim/road"
	"reliquia/server/internal/wire"
)

func offerBook(t *testing.T, n *nxConn, slot int) {
	t.Helper()
	a := n.act
	a.mapKey, a.x, a.y = "royalia", boardX, boardY
	if slot == 3 {
		a.mapKey, a.x, a.y = "grassland", 240, 32
	}
	a.zoneKey = zoneAt(a.mapKey, a.x, a.y)
	n.noteLocked()
	var b wire.Builder
	b.U32(1, a.scene)
	if slot == 2 {
		b.Str(2, "claim")
		b.U32(3, 1)
		b.U32(4, 0)
		b.U32(5, dutyQuest)
		b.U32(6, 0)
		b.U32(7, 0)
		b.U8(8, 2)
		b.U32(9, 0)
		b.U32(10, 0)
	} else {
		b.U32(2, a.seq+1)
		b.U32(3, 0)
		b.U8(4, 1)
	}
	body, err := b.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	if slot == 2 {
		n.onQuest(body)
	} else {
		n.onInteract(body)
	}
}

func fullBookBag(t *testing.T, n *nxConn, db *nxstore.DB) nxstore.Holding {
	t.Helper()
	a := n.act
	a.hunt.Beasts, a.hunt.Fangs = 10, 5
	n.saveTrail()
	for i := 0; i < 47; i++ {
		if _, err := db.GiveDrop(a.cid, 1001002, 0, 1, 0); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.GiveDrop(a.cid, 2100001, 1, 0, 0); err != nil {
		t.Fatal(err)
	}
	rows, err := db.Holdings(a.cid)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range rows {
		if h.Tpl == 2100001 {
			return h
		}
	}
	t.Fatal("missing potion")
	return nxstore.Holding{}
}

func bookNotice(t *testing.T, n *nxConn, want string, books byte) {
	t.Helper()
	var last wire.Frame
	var projected byte
	for len(n.out) > 0 {
		frame, _, err := wire.Decode(<-n.out)
		if err != nil {
			t.Fatal(err)
		}
		if frame.ID == wire.MsgSelf {
			fs, _ := wire.Parse(frame.Body)
			projected, _ = u8(wire.FieldMap(fs)[33])
		}
		last = frame
	}
	fs, err := wire.Parse(last.Body)
	row := wire.FieldMap(fs)
	sender, ok := qOf(row, 3)
	source, _ := wire.Str(row[5])
	message, _ := wire.Str(row[6])
	if last.ID != wire.MsgText || err != nil || !ok || sender != 0 || source != "技能书" || !strings.Contains(message, want) || projected != books {
		t.Fatalf("last=%x books=%d notice=%s %s, want %d %s", last.ID, projected, source, message, books, want)
	}
}

func TestBookLocker(t *testing.T) {
	s, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	pot := fullBookBag(t, n, db)
	for slot := 2; slot <= 4; slot++ {
		if slot == 4 {
			p, err := db.CommitRoadOutcome("well", a.cid, road.Outcome{Won: true, Well: road.WellState{Stage: "echo", Rescue: road.Saved, Open: true}})
			if err != nil || p.Flags&road.WellCleared == 0 {
				t.Fatal(p, err)
			}
			a.road = p
		}
		a.level = (slot-1)*10 - 1
		before := a.hunt
		rev, err := db.BagRev(a.cid)
		if err != nil {
			t.Fatal(err)
		}
		db.Hook = func() error { return errors.New("interrupted overflow") }
		offerBook(t, n, slot)
		db.Hook = nil
		if next, err := db.BagRev(a.cid); err != nil || next != rev || before != a.hunt {
			t.Fatal("failed transaction advanced progress", slot, next, rev, err)
		}
		if _, total, err := db.LockerItems(a.cid); err != nil || total != slot-2 {
			t.Fatal("failed transaction leaked a book", total, err)
		}
		offerBook(t, n, slot)
		want := byte((1 << slot) - 1)
		bookNotice(t, n, fmt.Sprintf("已存入背包 → 暂存，达到 %d 级", (slot-1)*10), want)
		if bookMask(a) != want || a.knows(100+slot) || a.lockerTotal != slot-1 || a.bagRev != rev+1 {
			t.Fatal("book or level gate", slot, bookMask(a), a.level, a.lockerTotal)
		}
		a.level++
		if !a.knows(100 + slot) {
			t.Fatal("book in locker did not unlock skill at level", slot)
		}
		offerBook(t, n, slot)
		rows, total, err := db.LockerItems(a.cid)
		tpl, ok := s.pack.BookTemplate(a.job, slot)
		if err != nil || !ok || total != slot-1 || rows[total-1].Tpl != tpl || rows[total-1].Bind != nxstore.BindStarter || a.bagRev != rev+1 {
			t.Fatal("duplicate or incorrect book", slot, rows, err)
		}
	}
	a.hunt = night.Hunt{}
	n.loadTrail()
	if learnedMask(a) != 15 {
		t.Fatal("missing persisted skills", a.hunt)
	}
	rows, total, err := db.LockerItems(a.cid)
	if err != nil || total != 3 {
		t.Fatal("missing locker books", total, err)
	}
	h := rows[0]
	a.hp = a.maxHP - 1
	drinkHeld(t, n, pot, 1, pot.Rev)
	n.claimLocker(nxstore.BoxLocker, h.Slot, h.IID, h.Rev)
	if item, found := n.holding(h.IID); !found || item.Container != nxstore.BoxBag || item.Bind != h.Bind || item.Tpl != h.Tpl || a.lockerTotal != 2 || learnedMask(a) != 15 {
		t.Fatal("failed reclaim", item, a.lockerTotal)
	}
}

func TestBookLockerReady(t *testing.T) {
	_, db, players := mazeFixture(t)
	n := players[0]
	fullBookBag(t, n, db)
	for slot := 2; slot <= 4; slot++ {
		if slot == 4 {
			p, err := db.CommitRoadOutcome("well-ready", n.act.cid, road.Outcome{Won: true, Well: road.WellState{Stage: "echo", Rescue: road.Saved, Open: true}})
			if err != nil {
				t.Fatal(err)
			}
			n.act.road = p
		}
		n.act.level = (slot - 1) * 10
		offerBook(t, n, slot)
		want := byte((1 << slot) - 1)
		bookNotice(t, n, "技能已解锁，无需取回", want)
		if learnedMask(n.act) != want || n.act.lockerTotal != slot-1 {
			t.Fatal("notice disagrees with unlocked skills", slot, learnedMask(n.act), n.act.lockerTotal)
		}
	}
}

func TestBookLockerRetry(t *testing.T) {
	s, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	pot := fullBookBag(t, n, db)
	for i := 0; i < 48; i++ {
		if _, stored, err := db.PickDrop(a.cid, nxstore.FieldDrop{Tpl: 1001002}); err != nil || !stored {
			t.Fatal(stored, err)
		}
	}
	offerBook(t, n, 2)
	bookNotice(t, n, "背包和暂存已满。请腾出一格，再领第二技能书", 0)
	if _, _, _, kit, err := db.Trail(a.cid); a.hunt.Book2 || kit != 0 || err != nil {
		t.Fatal("full grids consumed the claim", a.hunt, kit, err)
	}
	a.hp = a.maxHP - 1
	drinkHeld(t, n, pot, 1, pot.Rev)
	offerBook(t, n, 2)
	if !a.hunt.Book2 || a.lockerTotal != 48 {
		t.Fatal("failed retry", a.hunt, a.lockerTotal)
	}
	s.dir.DropConn(n.conn)
	tpl, _ := s.pack.BookTemplate(a.job, 3)
	if _, _, err := s.dir.ClaimHuntBook(n.aid, a.cid, n.conn, 3, tpl); !errors.Is(err, nxstore.ErrMissing) {
		t.Fatal("stale controller reached book storage", err)
	}
}
