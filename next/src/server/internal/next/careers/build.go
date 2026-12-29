package careers

import (
	"fmt"

	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
)

var gates = [6]int{1, 10, 20, 30, 80, 140}
var gear = map[int]string{1011001: "盾", 1043001: "重甲护手", 1031001: "中甲头盔", 1013001: "法器",
	1012001: "箭袋", 1053001: "轻甲护手", 1062001: "纹章", 1063001: "披风", 1055001: "轻甲厚靴", 1015001: "护刃"}

type Card struct {
	Job, Sex                      int
	City, Weapon, Extra, Resource string
	Origin                        progress.Origin
	Growth                        progress.Axes
	MainAxis                      int
	Path                          Path
	Plans                         [3]progress.Axes
	Skills                        [6]Lesson
	// One stationary, same-level reference target from night.Mob at Lv140.
	Trial140 [6]Estimate
	// Per-level projection of the suggested build. No equipment, runes or mastery.
	Rows []Snapshot
}
type Snapshot struct {
	Axes                        progress.Axes
	HP, MP, Attack, Armor, Luck int
}
type Atlas struct {
	Models  []Model
	Cards   []Card
	TotalXP []int
}

// Stages returns legal successors, independent of sex. A class ID is never
// re-used for a specialisation or for the independently unlocked hero.
func Stages(key string) []string {
	var out []string
	for _, p := range promotions {
		if p.parent == key {
			out = append(out, p.key)
		}
	}
	return out
}

func find(key string) (promotion, bool) {
	for _, p := range promotions {
		if p.key == key {
			return p, true
		}
	}
	return promotion{}, false
}

func model(key string) (Model, bool) {
	for i, s := range schools {
		if key == s.key {
			return Model{Key: key, Name: s.name, Base: s.key, Style: key, Job: i + 1}, true
		}
	}
	p, ok := find(key)
	if !ok {
		return Model{}, false
	}
	parent, ok := model(p.parent)
	if !ok {
		return Model{}, false
	}
	return Model{p.key, p.name, parent.Base, p.style, parent.Tier + 1, parent.Job, p.passive, p.bonus}, true
}

func (c *Card) Stage(level int) int {
	if level >= 140 {
		return 2
	}
	if level >= 80 {
		return 1
	}
	return 0
}

// Recommended preserves all earlier choices. On a promotion level only
// the new five points follow the next allocation; no retroactive respec.
func (c *Card) Recommended(level int) progress.Axes {
	var points progress.Axes
	for i, n := range [3]int{min(level, 79) - 1, max(0, min(level, 139)-79), max(0, level-139)} {
		for j, v := range c.Plans[i] {
			points[j] += n * v
		}
	}
	return points
}

// Project accepts either the recommended allocation or a custom one.
// The preview assumes completed trials for unlocked tiers.
func (c *Card) Project(level int, invest progress.Axes) (Snapshot, error) {
	naked, ok := progress.Naked(c.Job, c.Sex, level)
	if !ok {
		return Snapshot{}, fmt.Errorf("invalid level or origin")
	}
	sum := 0
	for _, x := range invest {
		if x < 0 || x > progress.Budget(level) {
			return Snapshot{}, fmt.Errorf("invalid investment")
		}
		sum += x
	}
	if sum > progress.Budget(level) {
		return Snapshot{}, fmt.Errorf("investment exceeds budget")
	}
	a := naked
	for i := range a {
		a[i] += invest[i]
	}
	luck, _ := progress.Luck(c.Job, c.Sex, level)
	power, _ := progress.MainAttack(c.Job, naked, invest, 0)
	if c.Job == 2 || c.Job == 4 {
		power = power * (100 + min(23, max(0, level-75)/2)) / 100
	}
	var b [4]int
	for tier := 1; tier <= c.Stage(level); tier++ {
		m, _ := model(c.Path.Stages[tier])
		for i, n := range m.Bonus {
			b[i] += n
		}
	}
	return Snapshot{a, progress.MaxHP(level, a[2], 0) * (100 + b[1]) / 100,
		progress.MaxMP(level, a[3], 0) * (100 + b[2]) / 100, power * (100 + b[0]) / 100,
		progress.Armor(a[2], 0) * (100 + b[3]) / 100, luck}, nil
}

func Build(final string, sex int) (Card, error) {
	last, ok := model(final)
	if !ok || last.Tier != 2 {
		return Card{}, fmt.Errorf("unknown final stage %q", final)
	}
	origin, ok := progress.OriginOf(last.Job, sex)
	if !ok {
		return Card{}, fmt.Errorf("invalid sex %d", sex)
	}
	second, _ := find(final)
	first, _ := find(second.parent)
	s := schools[last.Job-1]
	main, _ := progress.MainAxis(last.Job)
	c := Card{Job: last.Job, Sex: sex, City: s.city, Weapon: s.weapon, Extra: gear[origin.Tpl], Resource: s.resource,
		Origin: origin, MainAxis: main, Path: Path{[3]string{s.key, first.key, second.key}, second.tactic},
		Plans: [3]progress.Axes{s.plan, first.plan, second.plan}}
	lv2, _ := progress.Naked(last.Job, sex, 2)
	for i, x := range lv2 {
		c.Growth[i] = x - origin.Base[i]
	}
	for slot, text := range s.spells {
		row, ok := night.SkillOf(last.Job*100 + slot + 1)
		if !ok {
			return Card{}, fmt.Errorf("missing skill for job %d slot %d", last.Job, slot+1)
		}
		if row.Cap == 0 {
			row.Cap = 1
		}
		if row.ID == origin.Skill {
			if origin.Bonus > 0 {
				row.Coeff = row.Coeff * (100 + origin.Bonus) / 100
			} else {
				row.CD = max(1, (row.CD*(100+origin.Bonus)+50)/100)
			}
		}
		c.Skills[slot] = Lesson{row, text[0], text[1], gates[slot]}
	}
	for i, p := range []promotion{first, second} {
		lesson := p.lesson
		lesson.Job, lesson.No, lesson.Level = last.Job, 5+i, gates[4+i]
		c.Skills[4+i] = lesson
	}
	for i := range c.Skills {
		c.Skills[i].Segs = append([]int(nil), c.Skills[i].Segs...)
	}
	return c, nil
}

func Catalog() (Atlas, error) {
	var atlas Atlas
	for _, s := range schools {
		m, _ := model(s.key)
		atlas.Models = append(atlas.Models, m)
	}
	for lv := 1; lv <= 200; lv++ {
		atlas.TotalXP = append(atlas.TotalXP, progress.Total(lv))
	}
	for _, p := range promotions {
		m, ok := model(p.key)
		if !ok {
			return Atlas{}, fmt.Errorf("unknown model %s", p.key)
		}
		atlas.Models = append(atlas.Models, m)
		if m.Tier != 2 {
			continue
		}
		for sex := 1; sex <= 2; sex++ {
			card, err := Build(p.key, sex)
			if err != nil {
				return Atlas{}, err
			}
			for lv := 1; lv <= 200; lv++ {
				snap, err := card.Project(lv, card.Recommended(lv))
				if err != nil {
					return Atlas{}, err
				}
				card.Rows = append(card.Rows, snap)
			}
			_, armor, _ := night.Mob(140)
			for slot, lesson := range card.Skills {
				card.Trial140[slot] = lesson.EstimateAgainst(card.Rows[139], 140, armor)
			}
			atlas.Cards = append(atlas.Cards, card)
		}
	}
	return atlas, nil
}
