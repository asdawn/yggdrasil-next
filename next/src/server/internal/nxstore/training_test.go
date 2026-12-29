package nxstore

import (
	"errors"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/sim/road"
)

func TestTrainingRecovery(t *testing.T) {
	root := t.TempDir()
	if err := Init(root, "next"); err != nil {
		t.Fatal(err)
	}
	db, err := Open(root, "next")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { db.Close() }()
	a, err := db.Register("training", HashPass("pass"))
	if err != nil {
		t.Fatal(err)
	}
	makePerson := func(track, job, look int, name string) int64 {
		op := make([]byte, 16)
		op[0] = byte(track)
		p := Person{Name: name, Track: track, Job: job, Look: look, Sex: 2, Level: 1, MapKey: "royalia"}
		r, err := db.CreatePerson(a.AID, op, op, p, 1000001+job*1000, 1)
		if err != nil {
			t.Fatal(err)
		}
		return r.CID
	}
	ordinary := makePerson(contract.TrackNormal, 1, 1, "normal")
	hero := makePerson(contract.TrackHero, 90, 16, "hero")
	award := progress.Reward{XP: 110, Practice: true, SkillNo: 1}
	if err := db.SavePlace(hero, "royalia", 48, 28, 0, 20); err != nil {
		t.Fatal(err)
	}
	db.Hook = func() error { return errors.New("rollback") }
	if _, err := db.TrainGroup(hero, award, map[int64]int{ordinary: 55}, 71); err == nil {
		t.Fatal("commit survived")
	}
	db.Hook = nil
	if hp, _, _, _, err := db.Trail(hero); err != nil || hp != 20 {
		t.Fatal("interrupted training leaked recovery", hp, err)
	}
	if got, err := db.Training(ordinary); err != nil || got != (progress.Training{Level: 1}) {
		t.Fatal("shared XP escaped rollback", got, err)
	}
	if got, err := db.Training(hero); err != nil || got != (progress.Training{Level: 1}) {
		t.Fatal(got, err)
	}
	for _, id := range []int64{ordinary, hero} {
		if _, err := db.Train(id, award); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(root, "next")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{ordinary, hero} {
		want := (progress.Training{Level: 1}).Earn(award, id == hero)
		if got, err := db.Training(id); err != nil || got != want {
			t.Fatal(got, err)
		}
		if p, err := db.Person(id); err != nil || p.Level != want.Level {
			t.Fatal(p, err)
		}
		win := road.Outcome{Won: true, Credit: road.Credit{Damage: 12}}
		for range 2 {
			if _, err := db.CommitRoadOutcome("round", id, win); err != nil {
				t.Fatal(err)
			}
		}
		want = want.Earn(progress.Reward{XP: 1320, Practice: true}, id == hero)
		if got, err := db.Training(id); err != nil || got != want {
			t.Fatal("replayed victory", got, want, err)
		}
	}
}
