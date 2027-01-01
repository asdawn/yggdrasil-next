package m0

import (
	"testing"
	"time"

	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

// Close to a level-one wolf. Swap the main hand after the server commits
// the meteor but before it lands twenty ticks later.
func TestNightMeteorSwap(t *testing.T) {
	db, dir := openDB(t)
	srv := listen(t, mustPack(t), dir)
	defer srv.Close()
	p := newSegChar(t, db, srv, "swapM", "a20425132637485960718293a4b5c6d7", "落星", 1, 1, 2, 40, 5, 23, 32)
	tpl := night.Gear(3, 31)
	if _, err := db.GiveDrop(p.cid, tpl, 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	items, err := db.Holdings(p.cid)
	if err != nil {
		t.Fatal(err)
	}
	var swap []byte
	for _, h := range items {
		if h.Tpl == tpl && h.Container == nxstore.BoxBag {
			swap = versionedItemBody(p.scene, 2, nxstore.BoxBag, uint32(h.Slot), nxstore.BoxEquip, 1, h.IID, h.Rev)
		}
	}
	if swap == nil {
		t.Fatal("missing replacement staff")
	}
	p.cast(203)
	lock := waitID(t, p.c, wire.MsgCast).Body
	if fieldU8(t, lock, 6) != 3 || fieldU32(t, lock, 2) != p.seq {
		t.Fatal("missing meteor commit")
	}
	start := int(fieldU32(t, waitID(t, p.c, wire.MsgSelf).Body, 34))
	writeFrame(t, p.c, wire.MsgItem, 1, swap)
	now := start
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		f := readFrame(t, p.c)
		switch f.ID {
		case wire.MsgSelf:
			now = int(fieldU32(t, f.Body, 34))
		case wire.MsgReject:
			t.Fatal("item rejected", fieldU16(t, f.Body, 3))
		case wire.MsgHit:
			// Passive reflections have no cast sequence and can arrive during windup.
			if fieldU32(t, f.Body, 2) == 0 && fieldU32(t, f.Body, 5) == 0 {
				continue
			}
			if now <= start || fieldU32(t, f.Body, 2) != p.seq || fieldU32(t, f.Body, 5) != 203 || fieldQ(t, f.Body, 6) != fieldQ(t, lock, 9) {
				t.Fatal("expected staff upgrade before first meteor impact", start, now, fieldU32(t, f.Body, 2), p.seq, fieldU32(t, f.Body, 5), fieldQ(t, f.Body, 6), fieldQ(t, lock, 9))
			}
			eid := fieldU32(t, f.Body, 4)
			crit := night.Basis(p.cid, eid, int(fieldQ(t, f.Body, 6)), "crit") < 1000
			naked, _ := progress.Naked(2, 1, 40)
			power, _ := progress.MainAttack(2, naked, progress.Axes{}, start)
			row, _ := night.SkillOf(203)
			_, armour, _ := night.Mob(1)
			want := night.Strike(power, row.Coeff, armour, 40, night.B, crit, false, false)
			if got := fieldQ(t, f.Body, 9); eid == 0 || got != int64(want) {
				t.Fatalf("meteor target %d staff %d -> %d damage %d want %d", eid, start, now, got, want)
			}
			return
		}
	}
	t.Fatal("no meteor impact")
}
