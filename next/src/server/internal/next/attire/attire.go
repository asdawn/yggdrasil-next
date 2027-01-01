// Package attire indexes the fixed-level outfits and monster equipment.
package attire

type Piece struct {
	Outfit, Slot, Job, Sex, Family int
	Need                           [4]int
	Source                         string
}

var pieces = map[int]Piece{
	1090001: {Slot: 1, Job: 1, Sex: 2, Family: 1090},
	1090002: {Slot: 4, Job: 1, Sex: 2, Family: 1090},
	1090003: {Slot: 11, Job: 1, Sex: 2, Family: 1090},
}
var relics []int
var legends []int

type Bonus struct{ Luck, Steal, Life, Mana, Reduce, Reflect, Stun int }

var bonuses = map[int]Bonus{}

func (s Suit) Special() Bonus {
	if s.Mask != 31 {
		return Bonus{}
	}
	return bonuses[s.ID]
}

// Noven has three slots (weapon, dress, cloak) at Lv.1. The last
// digit is a piece index for these legacy IDs, not the level.
func Noven(id int) bool { return id >= 1090001 && id <= 1090003 }
func Named(id int) bool {
	return Noven(id) || pieces[id].Outfit >= 7000
}
func ValidGrade(id, grade int) bool {
	return !Named(id) || grade == 5 || grade == 7
}
func NamedGrade(roll int) int {
	if roll < 1000 {
		return 7
	}
	return 5
}

func addSet(line, lv, job, sex, family int, need [4]int) {
	for i := range 5 {
		id := (1101+(line-1)*5+i)*1000 + lv
		pieces[id] = Piece{line*1000 + lv, i + 3, job, sex, family + i + 1, need, ""}
		if line > 6 {
			legends = append(legends, id)
		}
	}
}
func addRelic(id, slot, job, family int, source string) {
	pieces[id] = Piece{Slot: slot, Job: job, Family: family, Source: source}
	relics = append(relics, id)
}
func Get(id int) (Piece, bool) { p, ok := pieces[id]; return p, ok }
func Has(id int) bool          { _, ok := pieces[id]; return ok }
func Family(id int) int {
	if p, ok := pieces[id]; ok {
		return p.Family
	}
	return id / 1000
}
func Plain(id int) bool {
	p, ok := pieces[id]
	return ok && p.Outfit > 0 && p.Outfit < 7000 && id%1000 <= 60
}
func Standard(job, sex, level, piece int) int {
	line := map[int]int{1: 1, 2: 3, 3: 4, 4: 5, 5: 6, 90: 2}[job]
	if job == 1 && sex == 2 {
		line = 2
	}
	if line == 0 || piece < 0 || piece >= 5 {
		return 0
	}
	return (1101+(line-1)*5+piece)*1000 + max(1, min(200, level)/20*20)
}
func Legend(level, roll int) int {
	n := 0
	for _, id := range legends {
		if id%1000 <= level {
			n++
		}
	}
	if n == 0 {
		return 0
	}
	return legends[roll%n]
}
func Relic(name string, level, roll int) int {
	n := 0
	for _, id := range relics {
		if id%1000 > level {
			continue
		}
		if pieces[id].Source == name {
			return id
		}
		n++
	}
	if n == 0 {
		return 0
	}
	return relics[roll%n]
}

type Suit struct{ ID, Mask, Minimum int }

func (s *Suit) Add(p Piece, plus int) {
	if p.Outfit == 0 {
		return
	}
	if s.Mask == 0 {
		s.ID, s.Minimum = p.Outfit, plus
	}
	if p.Outfit != s.ID {
		return
	}
	s.Mask |= 1 << (p.Slot - 3)
	s.Minimum = min(s.Minimum, plus)
}
func (s Suit) Bonus() int {
	switch {
	case s.Mask != 31:
		return 0
	case s.Minimum >= 15:
		return 20
	case s.Minimum >= 9:
		return 15
	default:
		return 5
	}
}
