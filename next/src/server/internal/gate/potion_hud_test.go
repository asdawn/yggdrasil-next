package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/wire"
)

func TestPotionCooldownHUD(t *testing.T) {
	s, _, players := mazeFixture(t)
	n := players[0]
	a := n.act
	now := int(s.cap.Tick())
	a.lockerTotal = 48
	n.offered |= contract.BitTraining
	n.offered &^= contract.BitFieldUI
	check := func(hp, mp uint16) {
		t.Helper()
		fields, err := wire.Parse(selfBody(n, a, 0))
		if err != nil || len(fields) == 0 {
			t.Fatal("invalid snapshot", err)
		}
		m := wire.FieldMap(fields)
		for tag, want := range map[byte]uint16{61: hp, 62: mp} {
			got, ok := wire.U16(m[tag])
			if got != want || ok != (want > 0) {
				t.Fatalf("tag %d: got %d (present=%v), want %d", tag, got, ok, want)
			}
		}
		if n.offered&contract.BitFieldUI != 0 {
			if total, ok := wire.U32(m[60]); !ok || total != 48 {
				t.Fatal("locker field overwritten")
			}
		}
	}
	a.pots.HPUntil, a.pots.MPUntil = now+100, now+80
	check(0, 0)
	n.offered |= contract.BitFieldUI
	check(100, 80)
	a.pots.HPUntil = now
	check(0, 80)
	a.pots.HPUntil, a.pots.MPUntil = now+1, now-1
	check(1, 0)
	a.pots.HPUntil = now
	check(0, 0)
}
