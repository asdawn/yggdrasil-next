package careers

import (
	"reliquia/server/internal/next/night"
	"testing"
)

func TestBranchSkillAccess(t *testing.T) {
	atlas, err := Catalog()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range atlas.Cards {
		path := c.Path.Stages
		for _, s := range c.Skills {
			training := Training{s.Level, [3]bool{true, true, true}, path[1], path[2]}
			if !c.Learned(training, s.ID) {
				t.Fatal("eligible", s.ID)
			}
			training.Level--
			if c.Learned(training, s.ID) {
				t.Fatal("early unlock", s.ID)
			}
			if s.No > 1 && c.Learned(Training{Level: 200}, s.ID) {
				t.Fatal("missing prerequisite", s.ID)
			}
			for _, other := range atlas.Cards {
				if other.Path.Stages[1] != path[1] && c.Learned(Training{Level: 200, First: other.Path.Stages[1], Final: path[2]}, c.Skills[4].ID) {
					t.Fatal("wrong first")
				}
				if other.Path.Stages[2] != path[2] && c.Learned(Training{Level: 200, First: path[1], Final: other.Path.Stages[2]}, c.Skills[5].ID) {
					t.Fatal("wrong final")
				}
			}
			for lv := s.Level; lv <= 200; lv++ {
				_, armor, _ := night.Mob(lv)
				e := s.EstimateAgainst(c.Rows[lv-1], lv, armor)
				if e.Mana < 1 || e.Mana > c.Rows[lv-1].MP || len(e.Hits) != len(s.Segs) || e.Total < 1 || e.Ready <= s.Wind {
					t.Fatal(s.Name, lv, e)
				}
			}
		}
	}
}
