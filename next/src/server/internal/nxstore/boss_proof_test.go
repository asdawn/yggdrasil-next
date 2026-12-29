package nxstore

import (
	"errors"
	"testing"
)

func TestBossProofBatch(t *testing.T) {
	db, _, grid, old := mixedBagFixture(t, 1, 1001001)
	const guardian = 32 | 4<<9
	before := map[int64]int{grid: 1 | 4 | 16 | 64, old: 2 | 4 | 8 | 256 | TowerCrownFlag}
	for cid, kit := range before {
		if err := db.SaveTrail(cid, 21, 5, kit); err != nil {
			t.Fatal(err)
		}
	}
	check := func(extra int) {
		t.Helper()
		for cid, original := range before {
			_, beasts, fangs, kit, err := db.Trail(cid)
			if err != nil || beasts != 21 || fangs != 5 || kit != original|extra {
				t.Fatalf("unexpected hunt progress for %d: %d %d %d %v", cid, beasts, fangs, kit, err)
			}
		}
	}
	for _, bad := range []int{0, 1, 8, 64, TowerCrownFlag, guardian | TowerCrownFlag, -1} {
		if err := db.AddBossProof(grid, bad, old); !errors.Is(err, ErrRange) {
			t.Fatalf("accepted %d: %v", bad, err)
		}
	}
	if err := db.AddBossProof(grid, guardian, old, -1); !errors.Is(err, ErrMissing) {
		t.Fatal("missing assistant", err)
	}
	check(0)
	interrupted := errors.New("interrupted proof")
	db.Hook = func() error { return interrupted }
	err := db.AddBossProof(grid, guardian, old)
	db.Hook = nil
	if !errors.Is(err, interrupted) {
		t.Fatal(err)
	}
	check(0)
	for i := 0; i < 2; i++ {
		if err := db.AddBossProof(grid, guardian, old); err != nil {
			t.Fatal(err)
		}
		check(guardian)
	}
	if err := db.AddBossProof(old, 16, grid); err != nil {
		t.Fatal(err)
	}
	for cid, kit := range before {
		if err := db.SaveTrail(cid, 21, 5, kit); err != nil {
			t.Fatal(err)
		}
	}
	check(guardian | 16)
}
