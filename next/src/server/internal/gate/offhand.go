package gate

import "reliquia/server/internal/next/attire"

import "reliquia/server/internal/nxstore"

// Offhand bonuses apply only while both hands are usable. The gear table and
// the network protocol use different mage and archer IDs.
type handBonus struct {
	armour, mana, crit, skill int
}

func (a *actor) offhandBonus(main, off int) handBonus {
	if !nxstore.MatchingHands(main, off) || !a.wearer().CanEquip(main, 1) || !a.wearer().CanEquip(off, 2) {
		return handBonus{}
	}
	level := off % 1000
	switch attire.Family(off) {
	case 1011:
		return handBonus{armour: (3*level + 10 + 9) / 10, skill: 104}
	case 1012:
		// The beta resolves hit_bp through the same crit roll as inscriptions.
		return handBonus{crit: 200, skill: 301}
	case 1013:
		return handBonus{mana: 10 + level, skill: 202}
	case 1014:
		return handBonus{mana: 10 + level, skill: 402}
	case 1015:
		return handBonus{crit: 150, skill: 501}
	}
	return handBonus{}
}
