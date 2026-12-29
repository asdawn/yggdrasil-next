package nxstore

import (
	"database/sql"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/progress"
)

// 旧库按名册等级继续，未记录的本级经验和熟练值默认为零。
const trainingSchema = `
CREATE TABLE IF NOT EXISTS training (
 cid INTEGER PRIMARY KEY, xp INTEGER NOT NULL, job INTEGER NOT NULL, gear INTEGER NOT NULL,
 s1 INTEGER NOT NULL, s2 INTEGER NOT NULL, s3 INTEGER NOT NULL, s4 INTEGER NOT NULL,
 s5 INTEGER NOT NULL, s6 INTEGER NOT NULL
);
`

type trainingReader interface {
	QueryRow(string, ...any) *sql.Row
}

// TrainingState couples the calculated values to the same roster row. Several
// level-changing transactions may commit before a party member sees any of them.
type TrainingState struct {
	progress.Training
	CharRev int64
	// Only supplied on a successful award that wore equipped gear.
	WearRev    int64
	HandBroken bool
}

func readTraining(db trainingReader, cid int64) (TrainingState, int, error) {
	var t TrainingState
	var track int
	err := db.QueryRow(`SELECT r.char_rev,r.level,r.track,COALESCE(t.xp,0),COALESCE(t.job,0),COALESCE(t.gear,0),
		COALESCE(s1,0),COALESCE(s2,0),COALESCE(s3,0),COALESCE(s4,0),COALESCE(s5,0),COALESCE(s6,0),COALESCE(n.state,0)
		FROM roster r LEFT JOIN training t ON t.cid=r.cid LEFT JOIN noa n ON n.cid=r.cid WHERE r.cid=?`, cid).
		Scan(&t.CharRev, &t.Level, &track, &t.XP, &t.Job, &t.Gear, &t.Skills[0], &t.Skills[1], &t.Skills[2], &t.Skills[3], &t.Skills[4], &t.Skills[5], &t.Noa)
	return t, track, err
}

func (d *DB) Training(cid int64) (progress.Training, error) {
	state, err := d.TrainingState(cid)
	return state.Training, err
}

func (d *DB) TrainingState(cid int64) (TrainingState, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sql == nil {
		return TrainingState{}, ErrMissing
	}
	t, _, err := readTraining(d.sql, cid)
	return t, err
}

// 名册等级、经验和熟练度同笔写入，倍率只取持久化身份。
func trainIn(tx *sql.Tx, cid int64, r progress.Reward) (TrainingState, error) {
	prev, track, err := readTraining(tx, cid)
	if err != nil {
		return prev, err
	}
	t := prev
	if prev.Noa == progress.Jobless {
		t.Training, err = trainJobless(tx, cid, prev.Training, r)
		if err != nil {
			return prev, err
		}
	} else {
		t.Training = prev.Earn(r, track == contract.TrackHero)
	}
	if t == prev {
		return t, nil
	}
	if t.Level != prev.Level {
		if _, err = tx.Exec("UPDATE roster SET level=?, char_rev=char_rev+1 WHERE cid=?", t.Level, cid); err != nil {
			return prev, err
		}
		t.CharRev++
		if _, err = tx.Exec("UPDATE account SET roster_rev=roster_rev+1 WHERE aid=(SELECT aid FROM roster WHERE cid=?)", cid); err != nil {
			return prev, err
		}
	}
	_, err = tx.Exec(`INSERT INTO training(cid,xp,job,gear,s1,s2,s3,s4,s5,s6) VALUES(?,?,?,?,?,?,?,?,?,?)
        ON CONFLICT(cid) DO UPDATE SET xp=excluded.xp,job=excluded.job,gear=excluded.gear,
        s1=excluded.s1,s2=excluded.s2,s3=excluded.s3,s4=excluded.s4,s5=excluded.s5,s6=excluded.s6`,
		cid, t.XP, t.Job, t.Gear, t.Skills[0], t.Skills[1], t.Skills[2], t.Skills[3], t.Skills[4], t.Skills[5])
	return t, err
}

func (d *DB) Train(cid int64, r progress.Reward) (progress.Training, error) {
	return d.TrainGroup(cid, r, nil, 0)
}

// The attacker's practice and all earned shares commit together. Helpers
// receive XP only: no extra weapon wear or skill practice for another hit.
func (d *DB) TrainGroup(cid int64, r progress.Reward, peers map[int64]int, recoveredHP int) (progress.Training, error) {
	state, err := d.TrainGroupState(cid, r, peers, recoveredHP, nil)
	return state.Training, err
}

func (d *DB) TrainGroupState(cid int64, r progress.Reward, peers map[int64]int, recoveredHP int, hands *CastHands) (TrainingState, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sql == nil {
		return TrainingState{}, ErrMissing
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return TrainingState{}, err
	}
	defer tx.Rollback()
	t, err := trainIn(tx, cid, r)
	if err != nil {
		return TrainingState{}, err
	}
	// Only the acting character recovered. Leave return coordinates and
	// all helpers' vitals alone, including on an instance floor.
	if recoveredHP > 0 {
		if _, err := tx.Exec("UPDATE roster SET hp=? WHERE cid=?", recoveredHP, cid); err != nil {
			return TrainingState{}, err
		}
	}
	for id, xp := range peers {
		if id == cid || xp < 0 {
			return TrainingState{}, ErrRange
		}
		if _, err = trainIn(tx, id, progress.Reward{XP: xp}); err != nil {
			return TrainingState{}, err
		}
	}
	if r.Practice {
		t.WearRev, t.HandBroken, err = wearHands(tx, cid, hands)
		if err != nil {
			return TrainingState{}, err
		}
	}
	if err := d.commit(tx); err != nil {
		return TrainingState{}, err
	}
	return t, nil
}
