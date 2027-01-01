package nxstore

import "reliquia/server/internal/next/attire"

// Wearer records the actor state under the connection lock. Item identity,
// template and destination slot are resolved in the move transaction.
type Wearer struct {
	Job, Level, Sex int
	Stats           [4]int
	Jobless         bool
	SharedMage      bool
}

// GearJob is the equipment school, not the identity used for skills or XP.
func GearJob(job int) int {
	if job == 90 {
		return 1
	}
	return job
}

// JobFor allows Noa to change main hand schools only.
func (w Wearer) JobFor(tpl int) int {
	if w.Jobless {
		if required, _, ok := WeaponInfo(tpl); ok && required <= 5 {
			return required
		}
	}
	return GearJob(w.Job)
}

// 武器类别依次是剑、弓、杖。职业编号依次是战、法、弓。
func WeaponInfo(tpl int) (job, lv int, ok bool) {
	if tpl == SpineBow {
		return 3, 40, true
	}
	k, lv := attire.Family(tpl)-1000, tpl%1000
	if k >= 21 && k <= 23 && lv >= 1 && lv <= 200 {
		return [...]int{1, 3, 3}[k-21], lv, true
	}
	if k < 1 || k > 6 || lv < 1 || lv > 200 {
		return 0, 0, false
	}
	return [...]int{0, 1, 3, 2, 4, 5, 6}[k], lv, true
}

// Only known gear families can occupy equipment slots. The suffix is the
// required level, including for the single-item wing and crest families.
func (w Wearer) CanEquip(tpl, slot int) bool {
	job, level := w.JobFor(tpl), w.Level
	if attire.Noven(tpl) {
		p, _ := attire.Get(tpl)
		return w.Level >= 1 && w.Sex == p.Sex && GearJob(w.Job) == p.Job && slot == p.Slot
	}
	family, lv := tpl/1000, tpl%1000
	if lv < 1 || lv > 200 || lv > level {
		return false
	}
	if p, ok := attire.Get(tpl); ok {
		// Only the shared, ordinary mage line has a unisex fit.
		sharedMage := p.Outfit/1000 == 3 && w.SharedMage && w.Job == 2 && w.Sex == 2
		if slot != p.Slot || (p.Job != 0 && p.Job != job) || (p.Sex != 0 && p.Sex != w.Sex && !sharedMage) {
			return false
		}
		for i, v := range p.Need {
			if w.Stats[i] < v {
				return false
			}
		}
		return true
	}
	if required, _, weapon := WeaponInfo(tpl); weapon {
		return slot == 1 && required == job
	}
	var target int
	switch {
	case family >= 1011 && family <= 1016:
		// The off-hand follows its matching weapon's original school,
		// even when Noa allows a different school in the main hand.
		required, _, ok := WeaponInfo(tpl - 10000)
		return ok && job == required && slot == 2
	case family >= 1031 && family <= 1035, family >= 1051 && family <= 1055:
		target = family%10 + 2
	case family >= 1041 && family <= 1045:
		if job != 1 {
			return false
		}
		target = family%10 + 2
	case family == 1061:
		return slot == 8 || slot == 9
	case family == 1062, tpl == 1075135:
		target = 10
	case family == 1063, family == 1064, tpl == 1065140, family == 1076:
		target = 11
	case family == 1077, family == 1078:
		target = family - 1073
	case tpl == 1071001, tpl == 1072001, tpl == 1073022:
		target = 7
	default:
		return false
	}
	return target == slot
}
