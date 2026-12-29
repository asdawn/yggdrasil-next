package nxstore

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/progress"
)

func TestNoaLegacyHandCarry(t *testing.T) {
	root := t.TempDir()
	raw, err := sql.Open("sqlite", filepath.Join(root, "world.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	// Match the old schema. A partially earned point belonged to both tracks.
	if _, err := raw.Exec(`CREATE TABLE noa (
		cid INTEGER PRIMARY KEY, state INTEGER NOT NULL,
		xp10 INTEGER DEFAULT 0, hits10 INTEGER DEFAULT 0,
		skill1 INTEGER DEFAULT 0, skill2 INTEGER DEFAULT 0, skill3 INTEGER DEFAULT 0,
		skill4 INTEGER DEFAULT 0, skill5 INTEGER DEFAULT 0, skill6 INTEGER DEFAULT 0)`); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	db, _, _, cid, _, _ := vaultFixture(t, root)
	if err := db.BlessNoa([]int64{cid}); err != nil {
		t.Fatal(err)
	}
	if err := db.ChooseJobless(cid); err != nil {
		t.Fatal(err)
	}
	if _, err := db.sql.Exec("UPDATE noa SET xp10=9,hits10=9,skill1=9 WHERE cid=?", cid); err != nil {
		t.Fatal(err)
	}
	empty := progress.Reward{XP: 1, Practice: true, SkillNo: 1, Unarmed: true}
	first, err := db.TrainGroupState(cid, empty, nil, 0, &CastHands{})
	if err != nil || first.Job != 1 || first.Gear != 0 || first.Skills[0] != 1 || first.XP != 1 || first.WearRev != 0 {
		t.Fatal("unarmed tenth", first, err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(root, "next")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	armed := progress.Reward{XP: 1, Practice: true, SkillNo: 1}
	db.Hook = func() error { return errors.New("rollback") }
	if _, err := db.Train(cid, armed); err == nil {
		t.Fatal("award did not roll back")
	}
	db.Hook = nil
	for i := 1; i <= 11; i++ {
		got, err := db.Train(cid, armed)
		if err != nil || got.Job != 1+i/10 || got.Gear != (9+i)/10 || got.Skills[0] != 1+i/10 || got.XP != 1+i/10 {
			t.Fatalf("armed hit %d: %v %v", i, got, err)
		}
	}
}

func TestNoaTrainingRestart(t *testing.T) {
	root := t.TempDir()
	if err := Init(root, "next"); err != nil {
		t.Fatal(err)
	}
	db, err := Open(root, "next")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { db.Close() }()
	a, err := db.Register("noa", HashPass("pw"))
	if err != nil {
		t.Fatal(err)
	}
	create := func(track, job int) int64 {
		op := make([]byte, 16)
		op[0] = byte(track)
		p, err := db.CreatePerson(a.AID, op, op, Person{Name: "travel", Track: track, Job: job, Level: 1, Look: track, Sex: 1, MapKey: "royalia"}, 1001001, 1)
		if err != nil {
			t.Fatal(err)
		}
		return p.CID
	}
	cid, hero := create(1, 1), create(contract.TrackHero, contract.HeroJob)
	if db.ChooseJobless(cid) == nil {
		t.Fatal("unblessed")
	}
	if err := db.BlessNoa([]int64{cid, hero}); err != nil {
		t.Fatal(err)
	}
	if db.ChooseJobless(hero) == nil {
		t.Fatal("hero track")
	}
	if _, err := db.Train(cid, progress.Reward{XP: 4}); err != nil {
		t.Fatal(err)
	}
	if err := db.ChooseJobless(cid); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		if _, err := db.Train(cid, progress.Reward{XP: 1, SkillNo: 1 + i%2, Practice: true}); err != nil {
			t.Fatal(err)
		}
	}
	first, _ := db.Training(cid)
	if first.Job != 1 || first.Gear != 1 || first.XP != 5 || first.Skills[0] != 0 || first.Skills[1] != 0 {
		t.Fatal(first)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(root, "next")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.BlessNoa([]int64{cid}); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		if _, err := db.Train(cid, progress.Reward{XP: 1, SkillNo: 1, Practice: true}); err != nil {
			t.Fatal(err)
		}
	}
	h, err := db.TrainGroup(hero, progress.Reward{XP: 10}, map[int64]int{cid: 5}, 71)
	if err != nil || h.XP != 20 {
		t.Fatal(h, err)
	}
	if hp, _, _, _, err := db.Trail(hero); err != nil || hp != 71 {
		t.Fatal("hero recovery must not double", hp, err)
	}
	if hp, _, _, _, err := db.Trail(cid); err != nil || hp != 0 {
		t.Fatal("healing incorrectly shared with helper", hp, err)
	}
	last, _ := db.Training(cid)
	if last.Noa != progress.Jobless || last.XP != 6 || last.Skills[0] != 1 || last.Skills[1] != 0 || last.Gear != 1 || last.Job != 1 {
		t.Fatal(last)
	}
}
