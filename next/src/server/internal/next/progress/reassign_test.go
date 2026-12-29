package progress

import "testing"

func TestReassignHistoricalPoints(t *testing.T) {
	before := Axes{398, 299, 199, 99}
	target := Axes{398, 299, 99, 199}
	if !CanReassign(before, target) {
		t.Fatal("valid redistribution")
	}
	value, pending, free := Effective(target, 22)
	if value != (Axes{42, 32, 10, 21}) || pending != (Axes{356, 267, 89, 178}) || free != 0 {
		t.Fatal(value, pending, free)
	}
	if CanReassign(before, value) || CanReassign(before, before) || CanReassign(before, Axes{995, 1}) ||
		CanReassign(Axes{996}, Axes{0, 996}) || CanReassign(Axes{10}, Axes{-1, 11}) ||
		CanReassign(Axes{10}, Axes{0, 11}) || CanReassign(Axes{10}, Axes{0, 9}) {
		t.Fatal("invalid point change")
	}
	if _, ok := Allocate(before, 22, target); ok {
		t.Fatal("ordinary allocation spent historical points")
	}
	for level := 1; level <= 200; level++ {
		cur, rest, unused := Effective(target, level)
		if unused != 0 {
			t.Fatal(level)
		}
		for i, n := range target {
			if cur[i]+rest[i] != n {
				t.Fatal(level, cur, rest)
			}
		}
	}
}
