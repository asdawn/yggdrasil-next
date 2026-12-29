package nxstore

import (
	"database/sql"
	"errors"
)

// A chart is a personal quest document. Carrying it never reserves a bag slot.
// The hidden cache is rolled once, not on every read or reconnect.
const treasureSchema = `
CREATE TABLE IF NOT EXISTS treasure_chart (
 world TEXT NOT NULL, cid INTEGER NOT NULL, rev INTEGER NOT NULL,
 city INTEGER NOT NULL, stage INTEGER NOT NULL, done INTEGER NOT NULL,
 stone_x INTEGER NOT NULL, stone_y INTEGER NOT NULL,
 chest_x INTEGER NOT NULL, chest_y INTEGER NOT NULL,
 PRIMARY KEY(world,cid)
);
`

const (
	TreasureSync byte = iota
	TreasureTake
	TreasureTrace
	TreasureDig
)

type ChartSites struct{ StoneX, StoneY, ChestX, ChestY int }

type Treasure struct {
	Rev               uint32
	City, Stage, Done byte
	ChartSites
}

func (t Treasure) Point() (int, int) {
	if t.Stage == TreasureTrace {
		return t.ChestX, t.ChestY
	}
	return t.StoneX, t.StoneY
}

func TreasureRune(city byte) int {
	return map[byte]int{1: 2000033, 2: 2000031, 3: 2000035}[city]
}

type chartReader interface {
	QueryRow(string, ...any) *sql.Row
}

func (d *DB) readChart(q chartReader, cid int64) (t Treasure, err error) {
	err = q.QueryRow(`SELECT COALESCE(t.rev,0),COALESCE(t.city,0),COALESCE(t.stage,0),COALESCE(t.done,0),
		COALESCE(t.stone_x,0),COALESCE(t.stone_y,0),COALESCE(t.chest_x,0),COALESCE(t.chest_y,0)
		FROM roster r LEFT JOIN treasure_chart t ON t.cid=r.cid AND t.world=? WHERE r.cid=?`, d.world, cid).
		Scan(&t.Rev, &t.City, &t.Stage, &t.Done, &t.StoneX, &t.StoneY, &t.ChestX, &t.ChestY)
	if errors.Is(err, sql.ErrNoRows) {
		return Treasure{}, ErrMissing
	}
	return t, err
}

func (d *DB) LoadTreasure(cid int64) (Treasure, error) { return d.readChart(d.sql, cid) }

// Site selection and distance checks belong to the gate. Revision, stage,
// the two rewards and the permanent completion bit commit in one transaction.
func (d *DB) ApplyTreasure(cid int64, rev uint32, action, city byte, sites ChartSites) (Treasure, int64, error) {
	if city < 1 || city > 3 {
		return Treasure{}, 0, ErrRange
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return Treasure{}, 0, err
	}
	defer tx.Rollback()
	t, err := d.readChart(tx, cid)
	if err != nil {
		return Treasure{}, 0, err
	}
	if rev != t.Rev {
		return t, 0, ErrRevision
	}
	bit := byte(1 << (city - 1))
	if t.Done&bit != 0 || action != t.Stage+1 || (t.City != 0 && t.City != city) {
		return t, 0, ErrRange
	}
	var bag int64
	switch action {
	case TreasureTake:
		if sites.StoneX <= 0 || sites.StoneY <= 0 || sites.ChestX <= 0 || sites.ChestY <= 0 ||
			(sites.StoneX == sites.ChestX && sites.StoneY == sites.ChestY) {
			return t, 0, ErrRange
		}
		t.Stage, t.City, t.ChartSites = TreasureTake, city, sites
	case TreasureTrace:
		t.Stage = TreasureTrace
	case TreasureDig:
		state, err := d.bagState(tx, cid)
		if err != nil {
			return t, 0, err
		}
		for _, tpl := range []int{GemSoul, TreasureRune(city)} {
			if state.multi {
				err = d.placeDropIn(tx, cid, tpl, BindStarter, 0, 0, false)
			} else {
				bag, err = d.giveIn(tx, cid, tpl, BindStarter)
			}
			if err != nil {
				return t, 0, err
			}
		}
		if state.multi {
			if bag, err = bumpBag(tx, cid); err != nil {
				return t, 0, err
			}
		}
		t = Treasure{Rev: t.Rev, Done: t.Done | bit}
	default:
		return t, 0, ErrRange
	}
	t.Rev++
	_, err = tx.Exec(`INSERT INTO treasure_chart
		(world,cid,rev,city,stage,done,stone_x,stone_y,chest_x,chest_y)
		VALUES(?,?,?,?,?,?,?,?,?,?) ON CONFLICT(world,cid) DO UPDATE SET
		rev=excluded.rev,city=excluded.city,stage=excluded.stage,done=excluded.done,
		stone_x=excluded.stone_x,stone_y=excluded.stone_y,chest_x=excluded.chest_x,chest_y=excluded.chest_y`,
		d.world, cid, t.Rev, t.City, t.Stage, t.Done, t.StoneX, t.StoneY, t.ChestX, t.ChestY)
	if err != nil {
		return Treasure{}, 0, err
	}
	if err = d.commit(tx); err != nil {
		return Treasure{}, 0, err
	}
	return t, bag, nil
}
