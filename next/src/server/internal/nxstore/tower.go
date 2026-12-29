package nxstore

import (
	"database/sql"

	"reliquia/server/internal/next/progress"
)

// Solo climbs are strictly ordered. One row per participant covers all
// (occurrence, floor) receipts. Starting a new climb invalidates every
// earlier occurrence, without forgetting which floors paid a first clear.
const towerSchema = `
CREATE TABLE IF NOT EXISTS tower_progress (
    cid INTEGER PRIMARY KEY, occurrence INTEGER NOT NULL,
    cleared INTEGER NOT NULL, highest INTEGER NOT NULL
);
`

const TowerCrownFlag = 1 << 14

func TowerCheckpoint(kit int) int {
	for segment := 3; segment > 0; segment-- {
		if kit&(1<<(5+segment)) != 0 {
			return 3*segment + 1
		}
	}
	return 1
}

type TowerEntry struct {
	Occurrence int64
	Floor      int
}

type TowerClear struct {
	Training        TrainingState
	Gain, Flag, Tpl int
	First, Stored   bool
	BagRev          int64
}

// Even on resume the starting floor is derived from the durable camp flags.
// For older worlds only the three camps and crown prove prior clears.
func (d *DB) BeginTower(cid int64, resume bool) (TowerEntry, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sql == nil {
		return TowerEntry{}, ErrMissing
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return TowerEntry{}, err
	}
	defer tx.Rollback()
	var kit int
	if err = tx.QueryRow("SELECT kit FROM roster WHERE cid=?", cid).Scan(&kit); err != nil {
		if err == sql.ErrNoRows {
			err = ErrMissing
		}
		return TowerEntry{}, err
	}
	camp := TowerCheckpoint(kit)
	start := TowerEntry{Floor: 1}
	if resume {
		start.Floor = camp
	}
	previous := camp - 1
	if kit&TowerCrownFlag != 0 {
		previous = progress.TowerHeight
	}
	err = tx.QueryRow(`INSERT INTO tower_progress(cid,occurrence,cleared,highest) VALUES(?,1,?,?)
        ON CONFLICT(cid) DO UPDATE SET occurrence=tower_progress.occurrence+1,cleared=excluded.cleared,
        highest=CASE WHEN tower_progress.highest>excluded.highest THEN tower_progress.highest ELSE excluded.highest END RETURNING occurrence`, cid, start.Floor-1, previous).Scan(&start.Occurrence)
	if err != nil {
		return TowerEntry{}, err
	}
	if err = d.commit(tx); err != nil {
		return TowerEntry{}, err
	}
	return start, nil
}

// ClearTower advances the receipt, training, camp or crown, and any material
// together. A full locker or interrupted commit leaves the same exit payable.
func (d *DB) ClearTower(cid int64, entry TowerEntry) (TowerClear, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sql == nil {
		return TowerClear{}, ErrMissing
	}
	floor := entry.Floor
	if floor < 1 || floor > progress.TowerHeight || entry.Occurrence < 1 {
		return TowerClear{}, ErrRange
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return TowerClear{}, err
	}
	defer tx.Rollback()
	var highest int
	err = tx.QueryRow(`UPDATE tower_progress SET cleared=?
        WHERE cid=? AND occurrence=? AND cleared=? RETURNING highest`, floor, cid, entry.Occurrence, floor-1).Scan(&highest)
	if err != nil {
		if err == sql.ErrNoRows {
			err = ErrRevision
		}
		return TowerClear{}, err
	}
	c := TowerClear{First: floor > highest}
	if c.First {
		if _, err = tx.Exec("UPDATE tower_progress SET highest=? WHERE cid=?", floor, cid); err != nil {
			return TowerClear{}, err
		}
	}
	before, _, err := readTraining(tx, cid)
	if err != nil {
		return TowerClear{}, err
	}
	c.Training, err = trainIn(tx, cid, progress.Reward{XP: progress.TowerXP(before.Level, floor, c.First)})
	if err != nil {
		return TowerClear{}, err
	}
	c.Gain = progress.Total(c.Training.Level) - progress.Total(before.Level) + c.Training.XP - before.XP
	if floor == progress.TowerHeight {
		c.Flag, c.Tpl = TowerCrownFlag, GuardPattern
	} else if floor%3 == 0 {
		c.Flag, c.Tpl = 1<<(5+floor/3), HarmonyShard
	}
	if c.Tpl != 0 {
		if _, err = tx.Exec("UPDATE roster SET kit=kit|? WHERE cid=?", c.Flag, cid); err != nil {
			return TowerClear{}, err
		}
		// commitDrop commits this transaction including the writes above.
		c.BagRev, c.Stored, err = d.commitDrop(tx, cid, FieldDrop{Tpl: c.Tpl, Bind: BindStarter})
	} else {
		err = d.commit(tx)
	}
	if err != nil {
		return TowerClear{}, err
	}
	return c, nil
}
