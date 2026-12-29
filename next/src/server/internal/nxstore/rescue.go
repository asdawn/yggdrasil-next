package nxstore

import (
	"database/sql"
	"encoding/json"
	"errors"
)

// Keep old city_rescue rows untouched. A personal commission cannot advance
// the public event or claim its gifts.
const rescueSchema = `
CREATE TABLE IF NOT EXISTS rescue_round (
 world TEXT PRIMARY KEY, started INTEGER NOT NULL, state TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS rescue_gift (
 world TEXT NOT NULL, cid INTEGER NOT NULL, started INTEGER NOT NULL, city INTEGER NOT NULL,
 map_key TEXT NOT NULL, x INTEGER NOT NULL, y INTEGER NOT NULL, delivered INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(world,cid,started,city)
);`

const (
	RescueMoving = 1 + iota
	RescueStopped
	RescueHome
	RescueLost
	RescuePortal
)

type Convoy struct {
	X, Y, StartY, Direction, Phase int
	TeleportAt                     int64 // absolute Unix deadline, only in RescuePortal
	HP                             [4]int
	Killers                        [4]int64
	Gift                           DigSite
}

type RescueRound struct {
	Started int64
	Cars    [3]Convoy
}

func (d *DB) LoadRescue() (r RescueRound, err error) {
	var state string
	err = d.sql.QueryRow("SELECT started,state FROM rescue_round WHERE world=?", d.world).Scan(&r.Started, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return RescueRound{}, nil
	}
	if err != nil {
		return r, err
	}
	err = json.Unmarshal([]byte(state), &r.Cars)
	return r, err
}

// Commit the return to town and all entitlements together. A later save of
// another convoy in this round must not reissue an already delivered chart.
func (d *DB) SaveRescue(r RescueRound) error {
	state, err := json.Marshal(r.Cars)
	if err != nil {
		return err
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.Exec(`INSERT INTO rescue_round(world,started,state) VALUES (?,?,?)
        ON CONFLICT(world) DO UPDATE SET started=excluded.started,state=excluded.state
        WHERE rescue_round.started<=excluded.started`, d.world, r.Started, string(state))
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return ErrRevision
	}
	if _, err = tx.Exec("DELETE FROM rescue_gift WHERE world=? AND started<? AND delivered=1", d.world, r.Started); err != nil {
		return err
	}
	for i, c := range r.Cars {
		if c.Phase != RescueHome {
			continue
		}
		for _, cid := range c.Killers {
			if cid <= 0 || c.Gift.Map == "" || c.Gift.X <= 0 || c.Gift.Y <= 0 {
				return ErrRange
			}
			if _, err = tx.Exec(`INSERT INTO rescue_gift(world,cid,started,city,map_key,x,y)
                VALUES(?,?,?,?,?,?,?) ON CONFLICT DO NOTHING`, d.world, cid, r.Started, i+1, c.Gift.Map, c.Gift.X, c.Gift.Y); err != nil {
				return err
			}
		}
	}
	return d.commit(tx)
}

// Deliver one pending chart. Full bags, disconnects and failed commits leave
// the same gift available for the next attempt.
func (d *DB) DeliverRescue(cid int64) (city int, bag int64, err error) {
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	var started int64
	var site DigSite
	err = tx.QueryRow(`SELECT started,city,map_key,x,y FROM rescue_gift WHERE world=? AND cid=? AND delivered=0
        ORDER BY started,city LIMIT 1`, d.world, cid).Scan(&started, &city, &site.Map, &site.X, &site.Y)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	bag, err = d.giveChartIn(tx, cid, site)
	if err != nil {
		return 0, 0, err
	}
	if _, err = tx.Exec("UPDATE rescue_gift SET delivered=1 WHERE world=? AND cid=? AND started=? AND city=?", d.world, cid, started, city); err != nil {
		return 0, 0, err
	}
	return city, bag, d.commit(tx)
}
