package nxstore

import (
	"database/sql"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/progress"
)

// Keep the creation profile intact for appearance, learned techniques and old
// receipts. No row is the default for old worlds and all new characters.
const noaSchema = `
CREATE TABLE IF NOT EXISTS noa (
 cid INTEGER PRIMARY KEY REFERENCES roster(cid),
 state INTEGER NOT NULL CHECK(state IN (1,2)),
 xp10 INTEGER NOT NULL DEFAULT 0, hits10 INTEGER NOT NULL DEFAULT 0,
 skill1 INTEGER NOT NULL DEFAULT 0, skill2 INTEGER NOT NULL DEFAULT 0,
 skill3 INTEGER NOT NULL DEFAULT 0, skill4 INTEGER NOT NULL DEFAULT 0,
 skill5 INTEGER NOT NULL DEFAULT 0, skill6 INTEGER NOT NULL DEFAULT 0,
 gear10 INTEGER
);`

// The whole kill commits together. A repeated kill cannot undo a conversion.
func (d *DB) BlessNoa(ids []int64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sql == nil {
		return ErrMissing
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, cid := range ids {
		res, err := tx.Exec("INSERT INTO noa(cid,state) VALUES(?,?) ON CONFLICT(cid) DO NOTHING", cid, progress.NoaBlessed)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 1 {
			if err := bumpNoa(tx, cid); err != nil {
				return err
			}
		}
	}
	return d.commit(tx)
}

func bumpNoa(tx *sql.Tx, cid int64) error {
	if _, err := tx.Exec("UPDATE roster SET char_rev=char_rev+1 WHERE cid=?", cid); err != nil {
		return err
	}
	_, err := tx.Exec("UPDATE account SET roster_rev=roster_rev+1 WHERE aid=(SELECT aid FROM roster WHERE cid=?)", cid)
	return err
}

func (d *DB) ChooseJobless(cid int64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sql == nil {
		return ErrMissing
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE noa SET state=? WHERE cid=? AND state=?
		AND EXISTS(SELECT 1 FROM roster WHERE cid=? AND track=?)`,
		progress.Jobless, cid, progress.NoaBlessed, cid, contract.TrackNormal)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrRange
	}
	if err := bumpNoa(tx, cid); err != nil {
		return err
	}
	return d.commit(tx)
}

func trainJobless(tx *sql.Tx, cid int64, t progress.Training, r progress.Reward) (progress.Training, error) {
	var c progress.Tenths
	s := &c.Skills
	// Legacy worlds shared hits10 for job and main hand. Inherit the remainder
	// exactly once, before the first award can split those two counters.
	err := tx.QueryRow("SELECT xp10,hits10,COALESCE(gear10,hits10),skill1,skill2,skill3,skill4,skill5,skill6 FROM noa WHERE cid=?", cid).
		Scan(&c.XP, &c.Hits, &c.Gear, &s[0], &s[1], &s[2], &s[3], &s[4], &s[5])
	if err != nil {
		return t, err
	}
	t = t.EarnJobless(r, &c)
	_, err = tx.Exec("UPDATE noa SET xp10=?,hits10=?,gear10=?,skill1=?,skill2=?,skill3=?,skill4=?,skill5=?,skill6=? WHERE cid=?",
		c.XP, c.Hits, c.Gear, s[0], s[1], s[2], s[3], s[4], s[5], cid)
	return t, err
}
