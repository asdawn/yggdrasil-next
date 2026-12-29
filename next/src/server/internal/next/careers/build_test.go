package careers

import (
	"reflect"
	"testing"

	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
)

func TestCareerTree(t *testing.T) {
	doc, err := Catalog()
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Models) != 24 || len(doc.Cards) != 20 || len(doc.TotalXP) != 200 {
		t.Fatal("incomplete catalog")
	}
	names := map[string]bool{}
	tiers := [3]int{}
	for _, m := range doc.Models {
		if names[m.Key] || m.Name == "" {
			t.Fatal(m)
		}
		names[m.Key] = true
		tiers[m.Tier]++
		want := 0
		if m.Tier == 0 {
			want = 2
			if m.Base == "monk" {
				want = 1
			}
		}
		if m.Tier == 1 {
			want = 1
			if m.Key == "priest" {
				want = 2
			}
		}
		if len(Stages(m.Key)) != want {
			t.Fatal(m.Key)
		}
	}
	if tiers != [3]int{5, 9, 10} {
		t.Fatal(tiers)
	}
	if _, err := Build("priest", 1); err == nil {
		t.Fatal("accepted incomplete branch")
	}
	if _, err := Build("paladin", 0); err == nil {
		t.Fatal("accepted invalid sex")
	}
	if _, err := Build("warlock", 2); err == nil {
		t.Fatal("accepted unknown branch")
	}
	skills := map[int]string{}
	for i, c := range doc.Cards {
		if c.Sex != 1+i%2 || c.Path != doc.Cards[i^1].Path || c.Extra == "" || c.Origin.Base == doc.Cards[i^1].Origin.Base {
			t.Fatal(c.Path)
		}
		for n, s := range c.Skills {
			if prev, ok := skills[s.ID]; ok && prev != s.Name {
				t.Fatal(s)
			}
			skills[s.ID] = s.Name
			if s.Job != c.Job || s.No != n+1 || s.Level != gates[n] || s.Name == "" || s.CD < 1 || s.Coeff <= 0 || s.Reach < 1 || len(s.Segs) == 0 || s.Cap < 1 || s.MP < 1 || s.MP > 10000 {
				t.Fatal(s)
			}
			prev := -1
			for _, tick := range s.Segs {
				if tick <= prev {
					t.Fatal(s)
				}
				prev = tick
			}
			if n < 4 {
				raw, _ := night.SkillOf(s.ID)
				if (s.ID == c.Origin.Skill) != (raw.Coeff != s.Coeff || raw.CD != s.CD) {
					t.Fatal("incorrect affinity", s.ID)
				}
			}
			if n >= 4 && !reflect.DeepEqual(s, doc.Cards[i^1].Skills[n]) {
				t.Fatal("sex-locked branch")
			}
		}
		var prev Snapshot
		for j, r := range c.Rows {
			lv := j + 1
			if r.Axes[0]+r.Axes[1]+r.Axes[2]+r.Axes[3] != 40+(lv-1)*10 || r.HP <= prev.HP || r.MP <= prev.MP || r.Attack < prev.Attack || r.Luck < prev.Luck || r.Armor < prev.Armor {
				t.Fatalf("%s %d Lv%d: %+v", c.Path.Stages[2], c.Sex, lv, r)
			}
			if lv > 1 {
				a, b := c.Recommended(lv), c.Recommended(lv-1)
				for k := range a {
					if a[k]-b[k] != c.Plans[c.Stage(lv)][k] {
						t.Fatal("lost earlier points", lv)
					}
				}
			}
			prev = r
		}
		for _, lv := range []int{0, 201} {
			if _, err := c.Project(lv, progress.Axes{}); err == nil {
				t.Fatal("out of range")
			}
		}
		for _, invest := range []progress.Axes{{6, 0, 0, 0}, {-1, 0, 0, 1}, {2, 2, 1, 1}} {
			if _, err := c.Project(2, invest); err == nil {
				t.Fatal("over allocation")
			}
		}
	}
	if len(skills) != 39 {
		t.Fatal(len(skills))
	}
	for _, sex := range []int{1, 2} {
		a, _ := Build("sunpriest", sex)
		b, _ := Build("moonpriest", sex)
		for _, lv := range []int{1, 79, 80, 139} {
			x, _ := a.Project(lv, a.Recommended(lv))
			y, _ := b.Project(lv, b.Recommended(lv))
			if x != y || !reflect.DeepEqual(a.Skills[:5], b.Skills[:5]) {
				t.Fatal("faith is chosen at 140")
			}
		}
	}
	t.Log("20 builds × 200 levels, 39 skills, promotion continuity and allocation bounds passed")
}
