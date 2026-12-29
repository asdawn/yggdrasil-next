package m0

import (
	"testing"
	"time"

	"reliquia/server/internal/wire"
)

func TestNightWindStep(t *testing.T) {
	db, dir := openDB(t)
	srv := listen(t, mustPack(t), dir)
	defer srv.Close()
	p := newSegChar(t, db, srv, "windA", "aa0425132637485960718293a4b5c6d7", "风行", 2, 2, 3, 40, 13, 20, 32)
	before := waitID(t, p.c, wire.MsgSelf).Body
	if fieldU8(t, before, 63)&2 == 0 || fieldU8(t, before, 32)&8 == 0 {
		t.Fatal("archer missing ground-step capability or book")
	}
	var b wire.Builder
	p.seq++
	b.U32(1, p.scene)
	b.U32(2, p.seq)
	b.U32(3, 1)
	b.U8(4, 1)
	b.U8(5, 1)
	b.U8(6, 0)
	b.U32(7, 304)
	b.U8(8, 4)
	b.U32(9, 0)
	b.U16(10, 82)
	b.U16(11, 142)
	b.U32(12, 1)
	body, err := b.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	writeFrame(t, p.c, wire.MsgAction, 1, body)
	var commit int64
	var moved, shield bool
	stop := time.Now().Add(6 * time.Second)
	for time.Now().Before(stop) {
		f := readFrame(t, p.c)
		switch f.ID {
		case wire.MsgReject:
			t.Fatal("wind action rejected", fieldU16(t, f.Body, 3))
		case wire.MsgCast:
			commit = fieldQ(t, f.Body, 9)
			if fieldU32(t, f.Body, 5) != 304 || fieldU32(t, f.Body, 4) != 0 || fieldU16(t, f.Body, 18) != 82 || fieldU16(t, f.Body, 19) != 142 || commit-fieldQ(t, f.Body, 7) != 1 {
				t.Fatal("wrong destination or windup")
			}
		case wire.MsgScene:
			if fieldU16(t, f.Body, 13) == 82 && fieldU16(t, f.Body, 14) == 142 {
				moved = fieldU32(t, f.Body, 43) != 1
			}
		case wire.MsgSelf:
			if moved {
				shield = fieldU32(t, f.Body, 58) > 0 && fieldU32(t, f.Body, 19) < fieldU32(t, before, 19)
				if fieldU32(t, f.Body, 38) != fieldU32(t, before, 38) {
					t.Fatal("ground step granted weapon skill progress")
				}
			}
		case wire.MsgHit:
			if !moved || !shield || commit == 0 || fieldU32(t, f.Body, 2) != p.seq || fieldU32(t, f.Body, 5) != 304 ||
				fieldU32(t, f.Body, 3) != fieldU32(t, f.Body, 4) || fieldQ(t, f.Body, 6) != commit || fieldQ(t, f.Body, 9) != 0 {
				t.Fatal("missing step, shield or zero-damage feedback", moved, shield, commit)
			}
			return
		}
	}
	t.Fatal("ground step timeout")
}
