package nxstore

import (
	"errors"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/progress"
)

func TestTowerReceiptAcrossRestart(t *testing.T) {
	root := t.TempDir()
	if err := Init(root, "next"); err != nil {
		t.Fatal(err)
	}
	db, err := Open(root, "next")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { db.Close() }()
	account, err := db.Register("climber", HashPass("local"))
	if err != nil {
		t.Fatal(err)
	}
	create := func(name string, track, job, look int) int64 {
		t.Helper()
		op := make([]byte, 16)
		copy(op, name)
		p := Person{Name: name, Track: track, Job: job, Look: look, Sex: 2, Level: 1, MapKey: "royalia"}
		r, err := db.CreatePerson(account.AID, op, op, p, 1000001+job*1000, 1)
		if err != nil {
			t.Fatal(err)
		}
		if err = db.SetLevel(r.CID, 100); err != nil {
			t.Fatal(err)
		}
		return r.CID
	}
	normal := create("mortal", contract.TrackNormal, 1, 1)
	spirit := create("spirit", contract.TrackHero, 90, 16)
	first := map[int64]TowerEntry{}
	for _, cid := range []int64{normal, spirit} {
		start, err := db.BeginTower(cid, true)
		if err != nil || start.Floor != 1 {
			t.Fatal(start, err)
		}
		first[cid] = start
		for _, skip := range []int{0, 2, 10, 11} {
			if _, err = db.ClearTower(cid, TowerEntry{start.Occurrence, skip}); err == nil {
				t.Fatal("jumped to", skip)
			}
		}
		scale := 1
		if cid == spirit {
			scale = 2
		}
		for i, xp := range []int{2910, 4848, 12360} {
			start.Floor = i + 1
			before, err := db.TrainingState(cid)
			if err != nil {
				t.Fatal(err)
			}
			db.Hook = func() error { return errors.New("interrupted exit") }
			if c, err := db.ClearTower(cid, start); err == nil || c != (TowerClear{}) {
				t.Fatal("partial result", c, err)
			}
			db.Hook = nil
			if after, err := db.TrainingState(cid); err != nil || after != before {
				t.Fatal("lost rollback", before, after, err)
			}
			if _, _, _, kit, err := db.Trail(cid); err != nil || TowerCheckpoint(kit) != 1 {
				t.Fatal("early camp", kit, err)
			}
			c, err := db.ClearTower(cid, start)
			if err != nil || !c.First || c.Gain != scale*xp || c.Training.XP != before.XP+scale*xp || c.Training.Job != 0 || c.Training.Gear != 0 || c.Training.Skills != before.Skills {
				t.Fatal("receipt", cid, start, c, err)
			}
			if _, err := db.ClearTower(cid, start); err != ErrRevision {
				t.Fatal("duplicate", start, err)
			}
		}
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(root, "next")
	if err != nil {
		t.Fatal(err)
	}
	for _, cid := range []int64{normal, spirit} {
		last := first[cid]
		last.Floor = 3
		if _, err := db.ClearTower(cid, last); err != ErrRevision {
			t.Fatal("replayed after restart", err)
		}
		scale := 1
		if cid == spirit {
			scale = 2
		}
		if tr, err := db.Training(cid); err != nil || tr.XP != 20118*scale {
			t.Fatal("stored XP", tr, err)
		}
		rows, err := db.Holdings(cid)
		if err != nil {
			t.Fatal(err)
		}
		qty := 0
		for _, h := range rows {
			if h.Tpl == HarmonyShard && h.Bind == BindStarter {
				qty += h.Qty
			}
		}
		if qty != 1 {
			t.Fatal("stored shards", qty)
		}
		next, err := db.BeginTower(cid, true)
		if err != nil || next.Floor != 4 || next.Occurrence <= last.Occurrence {
			t.Fatal("resume", next, err)
		}
		last.Floor = 4
		if _, err = db.ClearTower(cid, last); err != ErrRevision {
			t.Fatal("obsolete climb", err)
		}
		c, err := db.ClearTower(cid, next)
		if err != nil || !c.First || c.Gain != 10600*scale {
			t.Fatal("first after resume", c, err)
		}
		// Floor 4 was cleared after the latest camp, still once per character.
		next, err = db.BeginTower(cid, true)
		if err != nil || next.Floor != 4 {
			t.Fatal("resume", next, err)
		}
		c, err = db.ClearTower(cid, next)
		if err != nil || c.First || c.Gain != 4240*scale {
			t.Fatal("repeated floor", c, err)
		}
	}
}

func TestTowerLegacyProgressAndCap(t *testing.T) {
	db, _, grid, old := mixedBagFixture(t, 1, 1001001)
	for _, cid := range []int64{grid, old} {
		if err := db.SetLevel(cid, 115); err != nil {
			t.Fatal(err)
		}
		kit := 1<<8 | 1<<12 | 31
		if cid == old {
			kit |= TowerCrownFlag
		}
		if err := db.SaveTrail(cid, 23, 4, kit); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 2; i++ {
			entry, err := db.BeginTower(cid, true)
			if err != nil || entry.Floor != 10 {
				t.Fatal("old camp", entry, err)
			}
			c, err := db.ClearTower(cid, entry)
			first := cid == grid && i == 0
			gain := 6300
			if first {
				gain = 30240
			}
			if err != nil || c.First != first || c.Gain != gain || c.Flag != TowerCrownFlag || c.Tpl != 2000011 || c.Stored || c.BagRev == 0 {
				t.Fatal("summit", first, c, err)
			}
			if _, err := db.ClearTower(cid, entry); err != ErrRevision {
				t.Fatal("replayed summit", err)
			}
		}
		if _, b, f, flags, err := db.Trail(cid); err != nil || b != 23 || f != 4 || flags != kit|TowerCrownFlag {
			t.Fatal("rewrote trail", b, f, flags, err)
		}
		if _, err := db.Train(cid, progress.Reward{XP: progress.Total(200)}); err != nil {
			t.Fatal(err)
		}
		entry, err := db.BeginTower(cid, false)
		if err != nil || entry.Floor != 1 {
			t.Fatal("restart", entry, err)
		}
		c, err := db.ClearTower(cid, entry)
		if err != nil || c.Gain != 0 || c.First || c.Training.Level != 200 || c.Training.XP != 0 {
			t.Fatal("level cap", c, err)
		}
	}
}

func TestTowerJoblessRemainder(t *testing.T) {
	db, _, cid, _ := mixedBagFixture(t, 1, 1001001)
	if err := db.SetLevel(cid, 100); err != nil {
		t.Fatal(err)
	}
	if err := db.BlessNoa([]int64{cid}); err != nil {
		t.Fatal(err)
	}
	if err := db.ChooseJobless(cid); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Train(cid, progress.Reward{XP: 3}); err != nil {
		t.Fatal(err)
	}
	entry, err := db.BeginTower(cid, false)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []int{291, 485} {
		entry.Floor = i + 1
		c, err := db.ClearTower(cid, entry)
		if err != nil || c.Gain != want || c.Training.Noa != progress.Jobless {
			t.Fatal(c, err)
		}
		if _, err := db.ClearTower(cid, entry); err != ErrRevision {
			t.Fatal(err)
		}
	}
	if tr, err := db.Train(cid, progress.Reward{XP: 9}); err != nil || tr.XP != 777 {
		t.Fatal(tr, err)
	}
}
