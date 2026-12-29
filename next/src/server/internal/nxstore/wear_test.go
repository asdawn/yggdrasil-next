package nxstore

import (
	"errors"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/progress"
)

func TestHandWearReceipt(t *testing.T) {
	db, _, _, cid, _, peer := vaultFixture(t, t.TempDir())
	if _, err := db.GiveBound(cid, 1011001, 0); err != nil {
		t.Fatal(err)
	}
	rev, err := db.Relocate(cid, 2, BoxBag, 0, BoxEquip, 2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.sql.Exec("UPDATE holding SET dur=3-slot WHERE cid=? AND container=?", cid, BoxEquip); err != nil {
		t.Fatal(err)
	}
	award := progress.Reward{Practice: true, SkillNo: 1}
	earn := func() (TrainingState, error) { return db.TrainGroupState(cid, award, map[int64]int{peer: 1}, 0, nil) }
	db.Hook = func() error { return errors.New("roll back last durability") }
	if s, err := earn(); err == nil || s.WearRev != 0 || s.HandBroken {
		t.Fatal("uncommitted hand wear", s, err)
	}
	db.Hook = nil
	for _, want := range []int64{rev + 1, rev + 2, 0} {
		s, err := earn()
		if err != nil || s.WearRev != want || s.HandBroken != (want > 0) {
			t.Fatal("expected wear once per action", want, s, err)
		}
	}
	if got, err := db.BagRev(cid); err != nil || got != rev+2 {
		t.Fatal("duplicate wear", got, err)
	}
	if holds, err := db.Holdings(peer); err != nil || len(holds) != 1 || holds[0].Dur != 1000 {
		t.Fatal("peer wear", holds, err)
	}
}

func TestCastWearScope(t *testing.T) {
	db, aid, _, cid, _, peer := vaultFixture(t, t.TempDir())
	if _, err := db.GiveDrop(cid, 1001002, 0, 1, 0); err != nil {
		t.Fatal(err)
	}
	items, err := db.Holdings(cid)
	if err != nil || len(items) != 2 {
		t.Fatal(items, err)
	}
	old := items[1]
	other, err := db.Holdings(peer)
	if err != nil || len(other) != 1 {
		t.Fatal(other, err)
	}
	earn := func(hands CastHands) (TrainingState, error) {
		return db.TrainGroupState(cid, progress.Reward{Practice: true, SkillNo: 1}, nil, 0, &hands)
	}
	if got, err := earn(CastHands{}); err != nil || got.WearRev != 0 {
		t.Fatal("unarmed cast wore replacement", got, err)
	}
	hands := CastHands{old.IID, other[0].IID}
	db.Hook = func() error { return errors.New("rollback") }
	if got, err := earn(hands); err == nil || got.WearRev != 0 {
		t.Fatal("uncommitted wear", got, err)
	}
	db.Hook = nil
	// A rolled-back wear must leave the item revision valid for storage.
	move := VaultMove{BoxBag, BoxPersonal, old.Slot, old.IID, old.Rev}
	if _, err = db.MoveVault(aid, cid, move); err != nil {
		t.Fatal(err)
	}
	if got, err := earn(hands); err != nil || got.WearRev != 0 {
		t.Fatal("wore vaulted item or another owner's weapon", got, err)
	}
	if stored, err := db.VaultItems(cid); err != nil || len(stored) != 1 || stored[0].Dur != old.Dur {
		t.Fatal("vault wear", stored, err)
	}
	for _, id := range []int64{cid, peer} {
		if equipped, err := db.Holdings(id); err != nil || len(equipped) != 1 || equipped[0].Dur != 1000 {
			t.Fatal("equipped wear", id, equipped, err)
		}
	}
}

func TestCampPenaltyBagRevision(t *testing.T) {
	db, _, grid, legacy := mixedBagFixture(t, 1, 1001001)
	for name, cid := range map[string]int64{"grid": grid, "legacy": legacy} {
		t.Run(name, func(t *testing.T) {
			hit := FieldImpact{MapKey: "grassland", X: 8, Y: 32, HP: 600, CampPenalty: true}
			starter := func() Holding { return guardItem(t, db, cid, 1001001, BindStarter) }
			bag := func() int64 {
				rev, err := db.BagRev(cid)
				if err != nil {
					t.Fatal(err)
				}
				return rev
			}
			before := bag()
			db.Hook = func() error { return errors.New("camp rollback") }
			rev, err := db.SaveImpact(cid, hit)
			db.Hook = nil
			if err == nil || rev != 0 || bag() != before || starter().Dur != 1000 {
				t.Errorf("failed impact returned a revision or wore the hand: rev %d err %v", rev, err)
			}
			if rev, err = db.SaveImpact(cid, hit); err != nil || rev != before+1 || starter().Dur != 980 {
				t.Fatal("hand-only penalty", rev, err)
			}
			if _, err = db.MoveItem(cid, satchelMove(t, db, cid, starter(), 3, BoxBag, 0)); err != nil {
				t.Fatal(err)
			}
			noWear := func(op ItemMove) {
				t.Helper()
				hit.HP++
				old := starter()
				if rev, err := db.SaveImpact(cid, hit); err != nil || rev != 0 || bag() != op.BagRev || starter() != old {
					t.Errorf("no wear: impact %d bag %d want %d err %v", rev, bag(), op.BagRev, err)
				}
				if hp, _, _, _, err := db.Trail(cid); err != nil || hp != hit.HP {
					t.Fatal("missing camp return", hp, err)
				}
				if _, err := db.MoveItem(cid, op); err != nil {
					t.Fatalf("unrelated bag action invalidated: %v", err)
				}
			}
			noWear(satchelMove(t, db, cid, starter(), 2, BoxEquip, 1))
			if err = db.SetDur(starter().IID, 0); err != nil {
				t.Fatal(err)
			}
			noWear(satchelMove(t, db, cid, starter(), 3, BoxBag, 0))
			chest := equipDrop(t, db, cid, 1042001, 4)
			if err = db.SetDur(chest.IID, 1); err != nil {
				t.Fatal(err)
			}
			before = bag()
			// The direct hit broke the only intact item. Even if there is
			// nothing left to penalize, that last point must still count.
			if rev, err = db.SaveImpact(cid, hit); err != nil || rev != before+1 || bag() != rev || guardItem(t, db, cid, chest.Tpl, chest.Bind).Dur != 0 {
				t.Fatal("lost last point of armour wear", rev, err)
			}
		})
	}
}

func TestFieldWearAndMend(t *testing.T) {
	root := t.TempDir()
	if err := Init(root, "next"); err != nil {
		t.Fatal(err)
	}
	db, err := Open(root, "next")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	acc, err := db.Register("forge", HashPass("pass"))
	if err != nil {
		t.Fatal(err)
	}
	op := make([]byte, 16)
	r, err := db.CreatePerson(acc.AID, op, op, Person{Name: "smith", Track: contract.TrackNormal, Job: 1, Look: 1, Sex: 1, Level: 1, MapKey: "royalia"}, 1001001, 1)
	if err != nil {
		t.Fatal(err)
	}
	cid := r.CID
	if _, err = db.GiveBound(cid, 1042001, 0); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Relocate(cid, 2, BoxBag, 0, BoxEquip, 4); err != nil {
		t.Fatal(err)
	}
	read := func(i int) Holding {
		rows, e := db.Holdings(cid)
		if e != nil || len(rows) != 2 {
			t.Fatal(rows, e)
		}
		return rows[i]
	}
	hand, armour := read(0), read(1)
	if hand.Dur != 1000 || armour.Dur != 1000 {
		t.Fatal(hand, armour)
	}
	award := progress.Reward{Practice: true, SkillNo: 1}
	db.Hook = func() error { return errors.New("rollback") }
	if _, err = db.Train(cid, award); err == nil || read(0).Dur != 1000 {
		t.Fatal("wear after rollback")
	}
	db.Hook = nil
	if _, err = db.Train(cid, award); err != nil || read(0).Dur != 999 {
		t.Fatal(err)
	}
	hit := FieldImpact{MapKey: "grassland", X: 21, Y: 32, HP: 30, Roll: 3}
	if _, err = db.SaveImpact(cid, hit); err != nil || read(1).Dur != 999 {
		t.Fatal(err)
	}
	_, rev, err := db.GrantCoin(cid, 10)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = db.Mend(cid, rev, armour.IID, armour.Rev, 6); err != ErrRevision {
		t.Fatal(err)
	}
	item := read(1)
	if _, _, err = db.Mend(cid, rev, item.IID, item.Rev, 12); err != ErrBalance || read(1).Dur != 999 {
		t.Fatal(err)
	}
	coin, next, err := db.Mend(cid, rev, item.IID, item.Rev, 6)
	if err != nil || coin != 4 || next != rev+1 || read(1).Dur != 1000 {
		t.Fatal(coin, next, err)
	}
	if _, _, err = db.Mend(cid, next, item.IID, item.Rev, 6); err != ErrRevision {
		t.Fatal(err)
	}
	hit.HP, hit.X, hit.CampPenalty = 240, 8, true
	db.Hook = func() error { return errors.New("failed camp save") }
	if _, err = db.SaveImpact(cid, hit); err == nil || read(0).Dur != 999 || read(1).Dur != 1000 {
		t.Fatal("equipment changed despite rollback")
	}
	db.Hook = nil
	if hp, _, _, _, err := db.Trail(cid); err != nil || hp != 30 {
		t.Fatal("partial camp save", hp, err)
	}
	if _, err = db.SaveImpact(cid, hit); err != nil || read(0).Dur != 979 || read(1).Dur != 979 {
		t.Fatal(read(0), read(1), err)
	}
	if hp, _, _, _, err := db.Trail(cid); err != nil || hp != 240 {
		t.Fatal("camp save", hp, err)
	}
}
