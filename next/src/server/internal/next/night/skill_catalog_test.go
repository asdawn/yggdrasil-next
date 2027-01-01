package night

import (
	"strconv"
	"testing"
)

func TestFieldSkillCatalog(t *testing.T) {
	jobs := []int{1, 2, 3, 4, 5, 6, 90}
	if len(fieldSkills) != len(jobs)*6 {
		t.Fatal("skill count", len(fieldSkills))
	}
	for _, job := range jobs {
		for slot := 1; slot <= 6; slot++ {
			id := job*100 + slot
			row, ok := SkillOf(id)
			if !ok || row.ID != id || row.Job != job || row.No != slot || len(row.Segs) == 0 {
				t.Fatalf("skill %d: %+v", id, row)
			}
			cd, coeff := row.CD, row.Coeff
			row.CD, row.Coeff = 0, 0
			if next, _ := SkillOf(id); next.CD != cd || next.Coeff != coeff {
				t.Fatal("modifying cast power changed the next lookup", id)
			}
		}
	}
	for _, id := range []int{-1, 0, 100, 107, 701, 9000, 9008} {
		if _, ok := SkillOf(id); ok {
			t.Fatal("unexpected skill", id)
		}
	}
}

func BenchmarkFieldSkillLookup(b *testing.B) {
	for _, id := range []int{101, 203, 302, 402, 9001, -1} {
		b.Run(strconv.Itoa(id), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				_, _ = SkillOf(id)
			}
		})
	}
}
