package gate

import "reliquia/server/internal/next/night"

// Access is serialized by presenceMu across selection, takeover and teardown.
// Only deadlines and mana carry over. Pending input and damage never do.
type fieldHolds struct {
	byCID map[int64]fieldHold
	sweep uint64
}

type fieldHold struct {
	expires                          uint64
	level, mp                        int
	hpUntil, mpUntil                 int
	castNext, castCD, busyUntil      int
	wardReady, wardUntil, rallyReady int
	swing                            night.Swing
}

func (h *fieldHolds) store(a *actor, tick uint64) {
	if tick >= h.sweep {
		for cid, v := range h.byCID {
			if tick >= v.expires {
				delete(h.byCID, cid)
			}
		}
		h.sweep = tick + seatLifetime
	}
	// Discard unlanded strikes without changing the live recovery window.
	busy, _ := a.committedRecovery()
	if a.mp == a.maxMP && max(busy, a.castNext, a.pots.HPUntil, a.pots.MPUntil) <= int(tick) &&
		max(a.wardReady, a.rallyReady) <= int(tick) &&
		(!a.swing.Ready || a.swing.NextAt() <= int(tick)) {
		delete(h.byCID, a.cid)
		return
	}
	if h.byCID == nil {
		h.byCID = make(map[int64]fieldHold)
	}
	h.byCID[a.cid] = fieldHold{
		expires: tick + seatLifetime, level: a.level, mp: a.mp,
		hpUntil: a.pots.HPUntil, mpUntil: a.pots.MPUntil,
		castNext: a.castNext, castCD: a.castCD, busyUntil: busy,
		wardReady: a.wardReady, wardUntil: a.wardUntil, rallyReady: a.rallyReady,
		swing: a.swing,
	}
}

func (h *fieldHolds) restore(a *actor, tick uint64) {
	v, found := h.byCID[a.cid]
	delete(h.byCID, a.cid)
	if !found || tick >= v.expires {
		return
	}
	// A level gain while away retains its normal full refill.
	if a.level == v.level {
		a.mp = min(v.mp, a.maxMP)
	}
	now := int(tick)
	if v.hpUntil > now {
		a.pots.HPUntil = v.hpUntil
	}
	if v.mpUntil > now {
		a.pots.MPUntil = v.mpUntil
	}
	if v.castNext > now {
		a.castNext, a.castCD = v.castNext, v.castCD
	}
	if v.busyUntil > now {
		a.busyUntil = v.busyUntil
	}
	if v.wardReady > now {
		a.wardReady, a.wardUntil = v.wardReady, v.wardUntil
	}
	if v.rallyReady > now {
		a.rallyReady = v.rallyReady
	}
	if v.swing.Ready && v.swing.NextAt() > now {
		a.swing = v.swing
	}
}
