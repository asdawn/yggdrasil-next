package m0

import (
	"testing"

	"reliquia/server/internal/wire"
)

func TestNightGroundCastTiming(t *testing.T) {
	db, dir := openDB(t)
	srv := listen(t, mustPack(t), dir)
	defer srv.Close()
	mage := newSegChar(t, db, srv, "spotM", "e10425132637485960718293a4b5c6d7", "星落", 1, 1, 2, 20, 5, 45, 48)
	archer := newSegChar(t, db, srv, "spotA", "d20425132637485960718293a4b5c6d7", "星雨", 2, 2, 3, 10, 1, 47, 16)
	for _, tc := range []struct {
		p           *segChar
		skill       uint32
		wind, delay int64
	}{
		{mage, 203, 8, 20},
		{archer, 302, 6, 0},
	} {
		start := tc.p.cast(tc.skill).Body
		commit := fieldQ(t, start, 9)
		if fieldU8(t, start, 6) != 1 || fieldU8(t, start, 21) != 1 || commit-fieldQ(t, start, 7) != tc.wind {
			t.Fatal("incorrect windup", tc.skill)
		}
		lock := waitID(t, tc.p.c, wire.MsgCast).Body
		if fieldU32(t, lock, 1) != tc.p.scene || fieldU32(t, lock, 2) != tc.p.seq || fieldU32(t, lock, 5) != tc.skill ||
			fieldU8(t, lock, 6) != 3 || fieldQ(t, lock, 7) != commit || fieldQ(t, lock, 9) != commit+tc.delay || fieldU16(t, lock, 20) != 20 ||
			fieldU16(t, lock, 22) != 6 {
			t.Fatal("incorrect ground timing", tc.skill)
		}
		if fieldU16(t, lock, 18)%4 != 2 || fieldU16(t, lock, 19)%4 != 2 || fieldU16(t, lock, 15) != 2000 {
			t.Fatal("invalid ground circle", tc.skill)
		}
		hit := tc.p.waitHitSeq(tc.p.seq, tc.skill)
		if fieldQ(t, hit.Body, 6) != fieldQ(t, lock, 9) {
			t.Fatal("ground warning does not match first hit", tc.skill)
		}
	}
}
