package nxstore

import (
	"database/sql"
	"reliquia/server/internal/sim/road"
)

// Additive migration. Saves created before the expedition have no row.
const chapterSchema = `
CREATE TABLE IF NOT EXISTS bell_chapter(
 world TEXT NOT NULL, cid INTEGER NOT NULL, rev INTEGER NOT NULL,
 steps INTEGER NOT NULL, bronze INTEGER NOT NULL, forged INTEGER NOT NULL,
 tempered INTEGER NOT NULL, socket INTEGER NOT NULL, vaults INTEGER NOT NULL, best INTEGER NOT NULL,
 PRIMARY KEY(world,cid)
);
`

func (d *DB) chapterAction(tx *sql.Tx, cid int64, p *road.Progress, action byte, revision int64) error {
	if int64(p.Chapter.Revision) != revision {
		return ErrRoadConflict
	}
	if !p.Advance(action) {
		return ErrRange
	}
	if action == road.BuyRed || action == road.BuyBlue {
		tpl := supplies
		if action == road.BuyBlue {
			tpl = 2100011
		}
		rev, err := d.giveExpeditionPotion(tx, cid, tpl)
		if err != nil {
			return err
		}
		p.BagRev = rev
	}
	return nil
}

func (d *DB) ChapterAction(cid int64, action byte, revision int64) (road.Progress, error) {
	return d.changeRoad(cid, func(tx *sql.Tx, p *road.Progress) error {
		return d.chapterAction(tx, cid, p, action, revision)
	})
}

func (d *DB) writeChapter(tx *sql.Tx, cid int64, c road.Chapter) error {
	_, err := tx.Exec(`INSERT INTO bell_chapter VALUES(?,?,?,?,?,?,?,?,?,?)
	ON CONFLICT(world,cid) DO UPDATE SET rev=excluded.rev,steps=excluded.steps,bronze=excluded.bronze,
	forged=excluded.forged,tempered=excluded.tempered,socket=excluded.socket,vaults=excluded.vaults,best=excluded.best`,
		d.world, cid, c.Revision, c.Steps, c.Bronze, c.Forged, c.Tempered, c.Socket, c.Vaults, c.Best)
	return err
}
