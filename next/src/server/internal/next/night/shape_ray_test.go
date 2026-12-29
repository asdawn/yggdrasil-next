package night

import (
	"slices"
	"testing"
)

func TestLateShapeCandidates(t *testing.T) {
	var candidates []Cand
	for i := 32; i >= 1; i-- {
		candidates = append(candidates, Cand{Eid: uint32(i), X: i * 100})
	}
	candidates = append(candidates, Cand{Eid: 40, X: 3400, Selected: true})
	original := slices.Clone(candidates)
	for _, kind := range []int{KindCircle, KindArc, KindLine} {
		sh := Shape{Kind: kind, R1: 3500, R2: 500, Cap: 3}
		got := sh.PickAlong(0, 0, 1, 0, candidates)
		want := []uint32{40, 1, 2}
		if kind == KindLine {
			want = []uint32{1, 2, 3}
		}
		if len(got) != len(want) {
			t.Fatal(kind, got)
		}
		for i, id := range want {
			if got[i].Eid != id {
				t.Fatal(kind, got)
			}
		}
		got[0].Eid = 0
		if !slices.Equal(original, candidates) {
			t.Fatal("input modified", kind)
		}
		sh.Cap = 0
		if one := sh.PickAlong(0, 0, 1, 0, candidates); len(one) != 1 || one[0].Eid != want[0] {
			t.Fatal("minimum one", kind, one)
		}
	}
}

func TestLineClosedEdges(t *testing.T) {
	sh := Shape{Kind: KindLine, R1: 5000, R2: 500, Cap: 3}
	candidates := []Cand{
		{Eid: 9, X: 3000, Y: 4000},
		{Eid: 8, X: 2600, Y: 4300}, // both boundaries
		{Eid: 1, X: 2599, Y: 4300}, // one unit beyond the side
		{Eid: 2, X: 3001, Y: 4000}, // beyond the far edge
		{Eid: 3, X: -1, Y: 0},      // behind
		{Eid: 4, X: 600, Y: 800},
		{Eid: 10, X: 3400, Y: 3700}, // opposite edge, sorted out by cap
	}
	for _, scale := range []int{1, 2, 1000} {
		got := sh.PickAlong(0, 0, 3*scale, 4*scale, candidates)
		if len(got) != 3 || got[0].Eid != 4 || got[1].Eid != 9 || got[2].Eid != 8 {
			t.Fatal("closed rectangle, stable sorting and cap", scale, got)
		}
	}
}

func TestShapeOrderByGeometry(t *testing.T) {
	for _, k := range []int{KindCircle, KindArc} {
		sh := Shape{Kind: k, R1: 5000, Cap: 2}
		got := sh.Pick(1000, 2000, 2, []Cand{
			{Eid: 1, X: 4000, Y: 5000},
			{Eid: 3, X: 5000, Y: 2000},
			{Eid: 2, X: 1000, Y: 6000},
		})
		if len(got) != 2 || got[0].Eid != 2 || got[1].Eid != 3 {
			t.Fatal("distance from centre, then EID", k, got)
		}
	}
	sh := Shape{Kind: KindLine, R1: 5000, R2: 500, Cap: 1}
	got := sh.Pick(0, 0, 2, []Cand{{Eid: 1, X: 1010}, {Eid: 2, X: 1000, Y: 500}})
	if len(got) != 1 || got[0].Eid != 2 {
		t.Fatal("line projection precedes distance from centre", got)
	}
}
