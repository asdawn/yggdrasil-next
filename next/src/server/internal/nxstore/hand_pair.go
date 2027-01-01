package nxstore

import (
	"errors"
	"reliquia/server/internal/next/attire"

	"reliquia/server/internal/next/satchel"
)

// MatchingHands checks the actual templates. A character's current school or
// Noa's permission to use a foreign weapon cannot make the wrong pair legal.
func MatchingHands(main, off int) bool {
	if main%1000 < 1 || main%1000 > 200 || off%1000 < 1 || off%1000 > 200 {
		return false
	}
	family := attire.Family(main)
	if main == 1090001 {
		family = 1001
	}
	if main == SpineBow || family == 1022 || family == 1023 {
		family = 1002
	}
	return family >= 1001 && family <= 1006 && attire.Family(off) == family+10
}

type handPair struct {
	main, off     int
	mainID, offID int64
}

func (h *handPair) worn(slot, tpl int, iid int64) {
	switch slot {
	case 1:
		h.main, h.mainID = tpl, iid
	case 2:
		h.off, h.offID = tpl, iid
	}
}

// Apply the same rule to both bag formats inside the item transaction. Other
// moves never rewrite an older character's loadout as a side effect.
func (h handPair) removeOff(move ItemMove, source int) (bool, error) {
	switch {
	case move.Verb == 2 && move.Wearer != nil && !move.Wearer.CanEquip(source, move.Target):
		return false, ErrUnmet
	case move.Verb == 2 && move.Target == 2:
		if !MatchingHands(h.main, source) {
			return false, ErrUnmet
		}
	case move.Verb == 2 && move.Target == 1:
		return h.offID != 0 && !MatchingHands(source, h.off), nil
	case move.Verb == 3 && move.Slot == 1:
		return h.offID != 0, nil
	}
	return false, nil
}

// The old main has already taken its preferred place. If that blocks the
// offhand, try other main anchors without disturbing any unrelated item.
// Never move a main the player explicitly dropped on a particular cell.
func (h handPair) stowOff(c *satchel.Catalog, after []satchel.Item, fixed bool) ([]satchel.Item, error) {
	auto := satchel.Position{Slot: satchel.Auto}
	next, err := c.Move(after, h.offID, auto)
	if !errors.Is(err, satchel.ErrSpace) || fixed || h.mainID == 0 {
		return next, err
	}
	for at := 0; at < satchel.Cells; at++ {
		shifted, err := c.Move(after, h.mainID, satchel.Position{Slot: at})
		if errors.Is(err, satchel.ErrSpace) {
			continue
		}
		if err != nil {
			return nil, err
		}
		next, err = c.Move(shifted, h.offID, auto)
		if !errors.Is(err, satchel.ErrSpace) {
			return next, err
		}
	}
	return nil, satchel.ErrSpace
}
