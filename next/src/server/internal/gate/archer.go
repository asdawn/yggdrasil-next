package gate

import "reliquia/server/internal/next/night"

const focusAvailable byte = 1 << 2

func (a *actor) fieldSkillCaps() byte {
	bits := a.stepSkills()
	if a.job == 2 {
		bits |= 1 << 7 // SELF.63: Frost Nova can bind public monsters.
	}
	if a.job == 3 && a.knows(night.PiercingShot) {
		bits |= focusAvailable
	}
	if a.job == 4 {
		bits |= divineAvailable
	}
	if a.job == 5 {
		bits |= comboAvailable
	}
	return bits
}

// fieldCharge is the value already reserved in SELF.57 for a profession
// resource. Keep it separate from the cleric, assassin and summoner counter.
func (a *actor) fieldCharge() int {
	if a.job == 3 && a.knows(night.PiercingShot) {
		return a.focus.F
	}
	return a.charge
}

// Called at most once per connection step. A delayed or repeated server
// tick cannot award multiple stacks, including after reconnect.
func (a *actor) stepFocus(now int, moving bool) {
	if a.job != 3 || !a.knows(night.PiercingShot) {
		return
	}
	if a.focusNext > now {
		return
	}
	a.focusNext = now + 1
	if a.hp <= 0 || a.climb == nil && campAt(a.mapKey, a.x, a.y) {
		a.focus.Reset()
		return
	}
	a.focus.Tick(now, moving)
}
