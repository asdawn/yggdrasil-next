package nxstore

import (
	"database/sql"
	"errors"

	"reliquia/server/internal/sim/road"
)

const roadSchema = chapterSchema + expeditionSchema + `
CREATE TABLE IF NOT EXISTS road_runs (
 world TEXT NOT NULL, occurrence TEXT NOT NULL, cid INTEGER NOT NULL,
 cart INTEGER NOT NULL, breaks INTEGER NOT NULL,
 PRIMARY KEY(world,occurrence,cid)
);
CREATE TABLE IF NOT EXISTS well_challenges (
 world TEXT NOT NULL, occurrence TEXT NOT NULL, cid INTEGER NOT NULL,
 layout INTEGER NOT NULL, plates INTEGER NOT NULL, elapsed INTEGER NOT NULL,
 PRIMARY KEY(world,occurrence,cid)
);
CREATE TABLE IF NOT EXISTS well_runs (
 world TEXT NOT NULL, occurrence TEXT NOT NULL, cid INTEGER NOT NULL,
 flags INTEGER NOT NULL, PRIMARY KEY(world,occurrence,cid)
);
CREATE TABLE IF NOT EXISTS road_progress (
 world TEXT NOT NULL, cid INTEGER NOT NULL, flags INTEGER NOT NULL,
 tool INTEGER NOT NULL DEFAULT 0, equipped INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(world,cid)
);
`

var ErrRoadConflict = errors.New("road outcome already committed with different values")

type roadReader interface{ QueryRow(string, ...any) *sql.Row }

func (d *DB) readRoad(db roadReader, cid int64) (road.Progress, error) {
	var p road.Progress
	err := db.QueryRow(`SELECT COALESCE(p.flags,0),COALESCE(p.tool,0),COALESCE(p.equipped,0),
	COALESCE(g.owned,0),COALESCE(g.relic,0),COALESCE(g.sites,0),r.bag_rev,
	COALESCE(c.rev,0),COALESCE(c.steps,0),COALESCE(c.bronze,0),COALESCE(c.forged,0),COALESCE(c.tempered,0),
	COALESCE(c.socket,0),COALESCE(c.vaults,0),COALESCE(c.best,0),
	(SELECT count(*) FROM expedition_rewards WHERE world=? AND cid=r.cid AND pending=1),
	(SELECT COALESCE(MAX(until_at),0) FROM expedition_paths WHERE world=?)
	FROM roster r LEFT JOIN road_progress p ON r.cid=p.cid AND p.world=?
	LEFT JOIN expedition_gear g ON r.cid=g.cid AND g.world=?
	LEFT JOIN bell_chapter c ON c.cid=r.cid AND c.world=? WHERE r.cid=?`, d.world, d.world, d.world, d.world, d.world, cid).Scan(&p.Flags, &p.Tool, &p.Equipped, &p.Owned, &p.Relic, &p.Sites, &p.BagRev,
		&p.Chapter.Revision, &p.Chapter.Steps, &p.Chapter.Bronze, &p.Chapter.Forged, &p.Chapter.Tempered, &p.Chapter.Socket, &p.Chapter.Vaults, &p.Chapter.Best, &p.Pending, &p.SharedUntil)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrMissing
	}
	return p, err
}

func (d *DB) LoadRoadOutcome(cid int64) (road.Progress, error) {
	return d.readRoad(d.sql, cid)
}

// All road changes share the same transaction boundary and pre-commit
// failure hook as the rest of the world store.
func (d *DB) changeRoad(cid int64, change func(*sql.Tx, *road.Progress) error) (road.Progress, error) {
	tx, err := d.sql.Begin()
	if err != nil {
		return road.Progress{}, err
	}
	defer tx.Rollback()
	p, err := d.changeRoadIn(tx, cid, change)
	if err != nil {
		return road.Progress{}, err
	}
	return p, d.commit(tx)
}

func (d *DB) changeRoadIn(tx *sql.Tx, cid int64, change func(*sql.Tx, *road.Progress) error) (road.Progress, error) {
	p, err := d.readRoad(tx, cid)
	if err != nil {
		return road.Progress{}, err
	}
	before := p
	if err = change(tx, &p); err != nil {
		return road.Progress{}, err
	}
	if before.Chapter != p.Chapter {
		if err = d.writeChapter(tx, cid, p.Chapter); err != nil {
			return road.Progress{}, err
		}
	}
	if before.Owned != p.Owned || before.Relic != p.Relic || before.Sites != p.Sites {
		_, err = tx.Exec(`INSERT INTO expedition_gear VALUES(?,?,?,?,?) ON CONFLICT(world,cid)
		DO UPDATE SET owned=excluded.owned,relic=excluded.relic,sites=excluded.sites`, d.world, cid, p.Owned, p.Relic, p.Sites)
		if err != nil {
			return road.Progress{}, err
		}
	}
	if before.Flags != p.Flags || before.Tool != p.Tool || before.Equipped != p.Equipped {
		_, err = tx.Exec(`INSERT INTO road_progress(world,cid,flags,tool,equipped) VALUES(?,?,?,?,?)
		ON CONFLICT(world,cid) DO UPDATE SET flags=excluded.flags,tool=excluded.tool,equipped=excluded.equipped`, d.world, cid, p.Flags, p.Tool, p.Equipped)
		if err != nil {
			return road.Progress{}, err
		}
	}
	return p, nil
}

func (d *DB) CommitRoadOutcome(occ string, cid int64, o road.Outcome) (road.Progress, error) {
	return d.changeRoad(cid, d.recordRoad(occ, cid, o))
}

func (d *DB) recordRoad(occ string, cid int64, o road.Outcome) func(*sql.Tx, *road.Progress) error {
	return func(tx *sql.Tx, p *road.Progress) error {
		if occ == "" || !o.Won || o.Cart < 0 || o.Cart > 2 || o.Breaks < 0 || o.Breaks > 2 {
			return ErrRange
		}
		v := o.Vault
		if v != (road.Vault{}) && (o.Well.Stage != "echo" || v.Layout < 1 || v.Layout > 2 || v.Plates < 1 || v.Plates > 3 || v.Elapsed <= 0 || int(uint32(v.Elapsed)) != v.Elapsed) {
			return ErrRange
		}
		if o.Well.Stage != "" {
			if o.Well.Stage != "echo" || (o.Well.Rescue != road.Lost && o.Well.Rescue != road.Saved) || o.Cart != 0 || o.Breaks != 0 {
				return ErrRange
			}
			flags := o.UnlockRoute()
			receipt, err := tx.Exec(`INSERT INTO well_runs(world,occurrence,cid,flags) VALUES(?,?,?,?) ON CONFLICT DO NOTHING`, d.world, occ, cid, flags)
			if err != nil {
				return err
			}
			var saved byte
			if err := tx.QueryRow(`SELECT flags FROM well_runs WHERE world=? AND occurrence=? AND cid=?`, d.world, occ, cid).Scan(&saved); err != nil {
				return err
			}
			if saved != flags {
				return ErrRoadConflict
			}
			n, err := receipt.RowsAffected()
			if err != nil {
				return err
			}
			if n == 0 {
				var old road.Vault
				err := tx.QueryRow("SELECT layout,plates,elapsed FROM well_challenges WHERE world=? AND occurrence=? AND cid=?", d.world, occ, cid).Scan(&old.Layout, &old.Plates, &old.Elapsed)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return err
				}
				if old.Layout != v.Layout || old.Plates != v.Plates || old.Elapsed != v.Elapsed {
					return ErrRoadConflict
				}
				return nil
			}
			if v.Layout != 0 {
				if _, err := tx.Exec("INSERT INTO well_challenges VALUES(?,?,?,?,?,?)", d.world, occ, cid, v.Layout, v.Plates, v.Elapsed); err != nil {
					return err
				}
			}
			p.Flags |= flags
			return d.award(tx, p, occ, cid, o)
		}
		var cart, broken int
		err := tx.QueryRow(`SELECT cart,breaks FROM road_runs WHERE world=? AND occurrence=? AND cid=?`, d.world, occ, cid).Scan(&cart, &broken)
		if err == nil {
			if cart != o.Cart || broken != o.Breaks {
				return ErrRoadConflict
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if _, err = tx.Exec(`INSERT INTO road_runs(world,occurrence,cid,cart,breaks) VALUES(?,?,?,?,?)`, d.world, occ, cid, o.Cart, o.Breaks); err != nil {
			return err
		}
		p.Flags |= o.UnlockRoute()
		return d.award(tx, p, occ, cid, o)
	}
}

// The chosen tool has no shop value or bag slot. It modifies future road
// encounters only. Repeated selection cannot re-equip a stored tool.
func (d *DB) ChooseRoadTool(cid int64, tool byte) (road.Progress, error) {
	if tool != road.Hook && tool != road.Boots {
		return road.Progress{}, ErrRange
	}
	return d.changeRoad(cid, func(_ *sql.Tx, p *road.Progress) error {
		if p.Flags&(road.Shortcut|road.Campfire) == 0 {
			return ErrMissing
		}
		if p.Tool != 0 && p.Tool != tool {
			return ErrRoadConflict
		}
		if p.Tool == 0 {
			p.Tool, p.Equipped = tool, true
		}
		return nil
	})
}

func (d *DB) SetRoadTool(cid int64, on bool) (road.Progress, error) {
	return d.changeRoad(cid, func(_ *sql.Tx, p *road.Progress) error {
		if p.Tool == 0 {
			return ErrMissing
		}
		p.Equipped = on
		return nil
	})
}

// The quest bit and the item must either both survive or both roll back.
// When both grids are full, players can free a slot and retry at the board.
func (d *DB) ClaimWellBook(cid int64, tpl int) (int64, bool, error) {
	if tpl <= 0 {
		return 0, false, ErrRange
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE roster SET kit=kit|8 WHERE cid=? AND (kit&12)=4 AND EXISTS
 (SELECT 1 FROM road_progress WHERE world=? AND cid=? AND (flags&?)!=0)`, cid, d.world, cid, road.WellCleared)
	if err != nil {
		return 0, false, err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return 0, false, ErrMissing
	}
	return d.commitDrop(tx, cid, FieldDrop{Tpl: tpl, Bind: BindStarter})
}
