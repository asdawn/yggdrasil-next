package careers

import "reliquia/server/internal/next/night"

// Training is local to the theorycrafting preview. Learning a skill never
// changes an account or grants a quest reward.
type Training struct {
	Level        int
	Books        [3]bool // hunter, junction, west well
	First, Final string  // only completed trials, not the previewed destination
}

// Learned resolves by ID, not slot, so cross-branch requests cannot inherit
// another path's fifth or sixth skill. The shared priest stage is intentional.
func (c *Card) Learned(s Training, id int) bool {
	if s.Level < 1 || s.Level > 200 {
		return false
	}
	for _, v := range c.Skills {
		if v.ID != id || v.Level > s.Level {
			continue
		}
		switch v.No {
		case 5:
			return s.First == c.Path.Stages[1]
		case 6:
			return s.First == c.Path.Stages[1] && s.Final == c.Path.Stages[2]
		default:
			return night.SkillKnown(c.Job, s.Level, s.Books[0], s.Books[1], s.Books[2], id)
		}
	}
	return false
}

type Hit struct {
	Tick, Damage int
}

type Estimate struct {
	Mana, Ready, Total int
	Hits               []Hit
}

// EstimateAgainst uses the normal field damage formula with no critical hit,
// random spread, block, secondary effects or temporary bonuses.
func (s Lesson) EstimateAgainst(row Snapshot, level, armor int) Estimate {
	e := Estimate{Mana: s.Cost(row.MP), Ready: night.Ready(s.Wind, s.CD)}
	for _, offset := range s.Segs {
		damage := night.Strike(row.Attack, s.Coeff, armor, level, night.B, false, false, false)
		e.Hits = append(e.Hits, Hit{s.Wind + offset, damage})
		e.Total += damage
	}
	return e
}
