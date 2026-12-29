package gate

import (
	"testing"

	"reliquia/server/internal/next/night"
)

func TestFieldHolds(t *testing.T) {
	const tick = 100
	old := &actor{
		cid: 12, level: 80, mp: 0, maxMP: 500,
		castNext: tick + 90, castCD: 90, busyUntil: tick + 6,
		wardReady: tick + 160, wardUntil: tick + 60, rallyReady: tick + 120,
		segs: []pendSeg{{at: tick + 20, skill: 203}},
		pots: night.Pots{HPUntil: tick + 100, MPUntil: tick + 80},
	}
	old.swing.BeginWeapon(tick, 24)
	fresh := func() *actor { return &actor{cid: 12, level: 80, mp: 500, maxMP: 500} }
	var h fieldHolds
	h.store(old, tick)
	other := fresh()
	other.cid++
	h.restore(other, tick)
	if other.mp != other.maxMP || other.castNext != 0 || other.pots.HPUntil != 0 {
		t.Fatal("another character inherited the hold")
	}
	a := fresh()
	h.restore(a, tick+5)
	if a.mp != 0 || a.busyUntil != tick+6 || a.casting || len(a.segs) != 0 || a.castNext != tick+90 || a.castCD != 90 {
		t.Fatal("pending hits must clear without erasing the lock or restoring mana")
	}
	a.runes.first = 2000033
	if a.runicHit(100, tick+5) != 88 || a.wardReady != tick+160 || a.rallyReady != tick+120 {
		t.Fatal("active ward or rally cooldown restarted")
	}
	if a.swing.BeginWeapon(tick+23, 17) || !a.swing.BeginWeapon(tick+24, 17) {
		t.Fatal("reconnect or weapon switch changed the previous interval")
	}
	if a.pots.HPUntil != tick+100 || a.pots.MPUntil != tick+80 || len(h.byCID) != 0 {
		t.Fatal("not consumed exactly once", a.pots, h.byCID)
	}
	h.store(a, tick+30)
	b := fresh()
	h.restore(b, tick+90)
	if b.pots.HPUntil != tick+100 || b.pots.MPUntil != 0 || b.castNext != 0 || b.busyUntil != 0 || b.swing.Ready || b.mp != 0 {
		t.Fatal("repeated disconnect extended a deadline or refilled mana")
	}
	b.runes.first = 2000033
	if b.runicHit(100, tick+90) != 100 || b.runicHit(100, tick+160) != 88 {
		t.Fatal("ward did not keep its original deadline")
	}
	h.store(old, tick)
	up := fresh()
	up.level++
	h.restore(up, tick+4)
	if up.mp != up.maxMP || up.castNext != tick+90 {
		t.Fatal("level-up refill and cooldown must remain independent")
	}
	withRune := fresh()
	withRune.maxMP += 12
	withRune.mp = withRune.maxMP - 2
	h.store(withRune, tick)
	noRune := fresh()
	h.restore(noRune, tick+1)
	if noRune.mp != noRune.maxMP {
		t.Fatal("restored mana exceeded the current equipment limit")
	}
	h.store(old, tick)
	expired := fresh()
	h.restore(expired, tick+seatLifetime)
	if expired.mp != expired.maxMP || expired.castNext != 0 || len(h.byCID) != 0 {
		t.Fatal("expired field hold")
	}
	h.store(old, tick)
	h.store(other, tick+seatLifetime)
	if len(h.byCID) != 0 {
		t.Fatal("inactive accounts accumulated", h.byCID)
	}
}
