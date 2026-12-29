package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/satchel"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func TestSatchelPickupSpaceHint(t *testing.T) {
	_, _, players := mazeFixture(t)
	n := players[0]
	full := &nxstore.LockerFullError{Need: 1, Size: satchel.Size{W: 2, H: 4}}
	if shopCode(full) != contract.CodeSpace {
		t.Fatal("changed failure code")
	}
	n.pickupSpaceHint(full)
	n.act.satchel = true
	n.offered &^= contract.BitFieldUI
	n.pickupSpaceHint(full)
	n.offered |= contract.BitFieldUI
	n.pickupSpaceHint(nxstore.ErrOwner)
	n.pickupSpaceHint(nxstore.ErrSpace)
	if len(n.out) != 0 || n.act.nextSpaceHint != 0 {
		t.Fatal("unexpected advice on legacy layout, old client or unrelated error")
	}
	n.pickupSpaceHint(full)
	n.pickupSpaceHint(full)
	m := leapFrame(t, n, wire.MsgText)
	msg, _ := wire.Str(m[6])
	if msg != "暂存已满。行囊留出2×4空位，或先领回1件再拾取。" ||
		len(n.out) != 0 || len(players[1].out) != 0 || n.act.nextSpaceHint != n.s.cap.Tick()+3*contract.TickHz {
		t.Fatal("missing, repeated or public advice", msg)
	}
}

func TestSatchelSelfFitsFrame(t *testing.T) {
	n := leapFixture(t)
	a := n.act
	n.offered = contract.SupportedCaps
	a.level, a.satchel, a.lockerTotal = 180, true, 1
	a.runes.first = 2000033
	a.pots.HPUntil, a.pots.MPUntil = int(n.s.cap.Tick())+500, int(n.s.cap.Tick())+500
	body := selfBody(n, a, 0)
	fs, err := wire.Parse(body)
	if err != nil || len(fs) != 64 || len(body) > wire.MaxBody {
		t.Fatalf("full SELF: %d fields %d bytes, %v, %v", len(fs), len(body), err, wire.FieldMap(fs))
	}
	m := wire.FieldMap(fs)
	for tag := byte(1); tag <= 64; tag++ {
		if _, ok := m[tag]; !ok {
			t.Fatal("missing SELF tag", tag)
		}
	}
	if layout, ok := u8(m[64]); !ok || layout != 1 {
		t.Fatal("missing satchel flag")
	}
	t.Logf("full SELF: %d/%d fields, %d/%d bytes", len(fs), wire.MaxField, len(body), wire.MaxBody)
	for _, row := range []struct {
		multi bool
		caps  uint32
		want  bool
	}{
		{false, contract.SupportedCaps, false},
		{true, contract.SupportedCaps &^ contract.BitItems, false},
		{true, contract.SupportedCaps &^ contract.BitSatchel, false},
		{true, contract.RequiredCaps | contract.BitItems | contract.BitSatchel, true},
	} {
		a.satchel, n.offered = row.multi, row.caps
		f, err := wire.Parse(selfBody(n, a, 1))
		if _, got := wire.FieldMap(f)[64]; err != nil || got != row.want {
			t.Fatalf("conditional SELF layout %+v: got=%t err=%v", row, got, err)
		}
	}
}
