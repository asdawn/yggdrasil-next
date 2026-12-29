package m0

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/wire"
)

func TestNightCombatWait(t *testing.T) {
	db, dir := openDB(t)
	srv := listen(t, mustPack(t), dir)
	defer srv.Close()
	p := newSegChar(t, db, srv, "waitM", "c60425132637485960718293a4b5c6d7", "晚星", 1, 1, 2, 20, 5, 45, 48)
	commit := fieldQ(t, p.cast(203).Body, 9)
	seq := p.seq
	rejected := func(skill uint32, code int) (int64, int64, int64) {
		t.Helper()
		p.seq++
		writeFrame(t, p.c, wire.MsgAction, 1, actionSkillBody(p.scene, p.seq, skill))
		r := waitID(t, p.c, wire.MsgReject).Body
		if fieldU32(t, r, 1) != p.seq || fieldU16(t, r, 3) != code || fieldU8(t, r, 4) != 0 || fieldU32(t, r, 10) != skill || fieldU32(t, r, 11) != 0 || fieldU32(t, r, 12) != p.scene {
			t.Fatal("rejected action fingerprint changed")
		}
		return fieldQ(t, r, 14), int64(fieldU16(t, r, 9)), int64(fieldU16(t, r, 13))
	}
	// A ground effect now outlives its caster's recovery. Compare server
	// ticks rather than counting wall time between distinct client requests.
	at, basic, spell := rejected(0, contract.CodeBusy)
	if basic <= 0 || at+basic != commit+6 || at+spell != commit+90 {
		t.Fatal("meteor recovery and cooldown must be separate", commit, at, basic, spell)
	}
	hit := p.waitHitSeq(seq, 203)
	if fieldQ(t, hit.Body, 6) != commit+20 {
		t.Fatal("basic recovery changed the scheduled meteor impact")
	}
	at, basic, spell = rejected(203, contract.CodeClosed)
	if basic != 0 || spell <= 0 || at+spell != commit+90 {
		t.Fatal("meteor cooldown must not lock a basic strike", commit, at, basic, spell)
	}
}

func TestNightWeaponWait(t *testing.T) {
	db, dir := openDB(t)
	srv := listen(t, mustPack(t), dir)
	defer srv.Close()
	p := newSegChar(t, db, srv, "waitB", "c70425132637485960718293a4b5c6d7", "星刃", 1, 1, 1, 1, 0, 23, 32)
	before := p.tick()
	swing := func() uint32 {
		p.seq++
		writeFrame(t, p.c, wire.MsgAction, 1, actionBody(p.scene, p.seq))
		return p.seq
	}
	first, second := swing(), swing()
	if dmg := fieldQ(t, p.waitHitSeq(first, 0).Body, 9); dmg <= 0 {
		t.Fatal("first basic failed", dmg)
	}
	r := waitID(t, p.c, wire.MsgReject).Body
	if fieldU32(t, r, 1) != second || fieldU16(t, r, 3) != contract.CodeBusy || fieldU8(t, r, 4) != 0 || fieldU32(t, r, 10) != 0 || fieldU32(t, r, 11) != 0 || fieldU32(t, r, 12) != p.scene || fieldU16(t, r, 13) != 0 {
		t.Fatal("expected weapon-only wait")
	}
	at, left := fieldQ(t, r, 14), int64(fieldU16(t, r, 9))
	if left <= 0 || left > 20 || at+left < before+20 {
		t.Fatal("invalid basic deadline", before, at, left)
	}
	p.waitTick(at + left)
	if dmg := fieldQ(t, p.waitHitSeq(swing(), 0).Body, 9); dmg <= 0 {
		t.Fatal("missed next interval", dmg)
	}
}
