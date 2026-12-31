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
);
CREATE TABLE IF NOT EXISTS rescue_reward (
 world TEXT NOT NULL, cid INTEGER NOT NULL, started INTEGER NOT NULL, city INTEGER NOT NULL,
 x INTEGER NOT NULL, y INTEGER NOT NULL, delivered INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(world,cid,started,city)
);`

const (
	RescueMoving = 1 + iota
	RescueStopped
	RescueHome
	RescueLost
	RescuePortal
	RescueWaiting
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
	if err = json.Unmarshal([]byte(state), &r.Cars); err != nil {
		return r, err
	}
	// A crash after the first item commit but before the world tick must not
	// strand a rescued NPC. Other rescuers retain their personal handoff.
	for i, c := range r.Cars {
		if c.Phase != RescueWaiting {
			continue
		}
		var claimed int
		if err = d.sql.QueryRow("SELECT COUNT(*) FROM rescue_reward WHERE world=? AND started=? AND city=? AND delivered=1", d.world, r.Started, i+1).Scan(&claimed); err != nil {
			return r, err
		}
		if claimed > 0 {
			r.Cars[i].ReturnHome()
		}
	}
	return r, nil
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
	if _, err = tx.Exec("DELETE FROM rescue_reward WHERE world=? AND started<? AND delivered=1", d.world, r.Started); err != nil {
		return err
	}
	for i, c := range r.Cars {
		if c.Phase == RescueWaiting {
			for _, cid := range c.Killers {
				if cid <= 0 {
					return ErrRange
				}
				if _, err = tx.Exec("INSERT INTO rescue_reward(world,cid,started,city,x,y) VALUES(?,?,?,?,?,?) ON CONFLICT DO NOTHING", d.world, cid, r.Started, i+1, c.X, c.Y); err != nil {
					return err
				}
			}
		}
		if c.Phase != RescueHome || c.Gift.Map == "" {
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

func (c *Convoy) ReturnHome() {
	c.Phase, c.X, c.Y, c.TeleportAt = RescueHome, 45, 32, 0
	c.Gift = DigSite{}
}

type RescueOffer struct {
	X, Y  int
	Older int64
}

// Retain the oldest unclaimed previous round per city at its guild board.
func (d *DB) RescueOffers(cid, started int64) (out [3]RescueOffer, err error) {
	rows, err := d.sql.Query("SELECT city,started,x,y FROM rescue_reward WHERE world=? AND cid=? AND started<=? AND delivered=0 ORDER BY started", d.world, cid, started)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var city, x, y int
		var stamp int64
		if err = rows.Scan(&city, &stamp, &x, &y); err != nil {
			return out, err
		}
		if city < 1 || city > 3 {
			return out, ErrRange
		}
		o := &out[city-1]
		if stamp == started {
			o.X, o.Y = x, y
		} else if o.Older == 0 {
			o.Older = stamp
		}
	}
	return out, rows.Err()
}

const RescueGrade, RescuePlus = 4, 3

// The caller supplies the live server actor's school and level, never a client template.
func (d *DB) ClaimRescue(cid, started int64, city, job, level int) (int64, error) {
	job = GearJob(job)
	if job < 1 || job > 6 || level < 1 || level > 200 || city < 1 || city > 3 {
		return 0, ErrRange
	}
	tpl := 1000000 + 1000*[...]int{0, 1, 3, 2, 4, 5, 6}[job] + level
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	result, err := tx.Exec("UPDATE rescue_reward SET delivered=1 WHERE world=? AND cid=? AND started=? AND city=? AND delivered=0", d.world, cid, started, city)
	if err != nil {
		return 0, err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return 0, ErrRevision
	}
	bag, err := d.giveDropIn(tx, cid, tpl, 0, RescueGrade, RescuePlus, false)
	if err != nil {
		return 0, err
	}
	return bag, d.commit(tx)
}
