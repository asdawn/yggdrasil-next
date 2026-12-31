package gate

import (
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/nxstore"
)

type accessoryBonus struct{ life, mana, luck int }

func (a *actor) equipmentLuck() int { return a.runes.luck + a.accessories.luck }

func (a *actor) addAccessory(h nxstore.Holding) {
	if h.MaxDur <= 0 || h.Dur <= 0 || !nxstore.FieldAccessory(h) || !canEquip(h.Tpl, a.job, a.level, h.Slot) {
		return
	}
	value := 5 + max(h.Tpl%1000, h.Blessing)
	if h.Tpl/1000 == 1061 {
		a.accessories.life += value
	} else {
		a.accessories.mana += value
	}
	if h.Grade == night.QGreen {
		a.accessories.luck += 10
	}
}

// Use one draw so that the original ring and crest outcomes never move.
// Above the Lv50 horn pool, plain white weapons can also become a matching
// offhand. Elite pools and personal guarantees never reach this function.
func rollFieldGear(weapon *night.Grant, level, roll int, allowOffhand bool) {
	if level < 1 || level > 200 || roll < 0 || roll >= 2750 || weapon.Bind != 0 || weapon.Plus != 0 ||
		weapon.Grade < night.QWhite || weapon.Grade > night.QGreen {
		return
	}
	family := weapon.Tpl/1000 - 1000
	if family < 1 || family > 5 {
		return
	}
	switch {
	case roll < 1000:
		weapon.Tpl = night.Gear(61, level)
	case roll < 1250:
		weapon.Tpl = night.Gear(62, level)
	case allowOffhand && level > 50 && weapon.Grade == night.QWhite:
		weapon.Tpl = night.Gear(family+10, level)
	}
}
