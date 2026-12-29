package nxstore

import "database/sql"

const (
	FieldChart = 2000051
	GoldCoin   = 2000052
	GoldValue  = 1000
)

const mazeSchema = `
CREATE TABLE IF NOT EXISTS maze_event (
 world TEXT NOT NULL, id INTEGER NOT NULL, map_key TEXT NOT NULL, x INTEGER NOT NULL, y INTEGER NOT NULL,
 plan TEXT NOT NULL, cleared INTEGER NOT NULL DEFAULT 0, expires INTEGER NOT NULL,
 PRIMARY KEY(world,id)
);`

type DigSite struct {
	Map  string
	X, Y int
}

// The consumed chart's globally unique IID identifies the event. Each digit
// selects one floor prefab. An empty plan denotes a collapsed entrance.
type MazeEvent struct {
	ID      int64
	Site    DigSite
	Plan    string
	Cleared int
	Expires int64
}

func (d *DB) GiveChart(cid int64, site DigSite) (int64, error) {
	if site.Map == "" || site.X <= 0 || site.Y <= 0 {
		return 0, ErrRange
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	bag, err := d.giveChartIn(tx, cid, site)
	if err != nil {
		return 0, err
	}
	return bag, d.commit(tx)
}

func (d *DB) giveChartIn(tx *sql.Tx, cid int64, site DigSite) (int64, error) {
	slot, err := d.freeBag(tx, cid, FieldChart, 1)
	if err != nil {
		return 0, err
	}
	iid, err := d.alloc(tx)
	if err != nil {
		return 0, err
	}
	_, err = tx.Exec(`INSERT INTO holding(iid,cid,tpl,slot,rev,bind,container,dur,max_dur,dig_map,dig_x,dig_y)
        VALUES(?,?,?,?,1,?,?,0,0,?,?,?)`, iid, cid, FieldChart, slot, BindStarter, BoxBag, site.Map, site.X, site.Y)
	if err != nil {
		return 0, err
	}
	return bumpBag(tx, cid)
}

type DigReward struct {
	Tpl, Grade int
	Event      MazeEvent
}

// Check the exact bag instance again inside the write transaction. Releasing
// its slot first permits digging even with all 48 cells occupied. Multi-cell
// gear may need the locker even after releasing the chart's single square.
func (d *DB) Dig(cid int64, chart Holding, r DigReward) (int64, bool, error) {
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`DELETE FROM holding WHERE cid=? AND iid=? AND rev=? AND container=? AND slot=? AND tpl=?
        AND dig_map=? AND dig_x=? AND dig_y=? AND dig_map<>''`, cid, chart.IID, chart.Rev, BoxBag, chart.Slot, FieldChart, chart.Site.Map, chart.Site.X, chart.Site.Y)
	if err != nil {
		return 0, false, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return 0, false, ErrRevision
	}
	if r.Tpl != 0 {
		if r.Event != (MazeEvent{}) || r.Tpl == FieldChart {
			return 0, false, ErrRange
		}
		return d.commitReward(tx, cid, FieldDrop{Tpl: r.Tpl, Bind: BindStarter, Grade: r.Grade}, true)
	}
	e := r.Event
	if r.Grade != 0 || e.ID != chart.IID || e.Site != chart.Site || e.Expires <= 0 || !e.validPlan() {
		return 0, false, ErrRange
	}
	if _, err = tx.Exec(`INSERT INTO maze_event(world,id,map_key,x,y,plan,expires) VALUES(?,?,?,?,?,?,?)`, d.world, e.ID, e.Site.Map, e.Site.X, e.Site.Y, e.Plan, e.Expires); err != nil {
		return 0, false, err
	}
	bag, err := bumpBag(tx, cid)
	if err != nil {
		return 0, false, err
	}
	if err := d.commit(tx); err != nil {
		return 0, false, err
	}
	return bag, false, nil
}

func (e MazeEvent) validPlan() bool {
	if len(e.Plan) > 10 || e.Cleared < 0 || e.Cleared > len(e.Plan) {
		return false
	}
	for _, c := range e.Plan {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func (d *DB) ExchangeGold(cid, iid, revision int64, slot int) (coin, rev, bag int64, err error) {
	tx, err := d.sql.Begin()
	if err != nil {
		return
	}
	defer tx.Rollback()
	var qty int
	err = tx.QueryRow(`SELECT qty FROM holding WHERE cid=? AND iid=? AND rev=? AND container=? AND slot=? AND tpl=?`, cid, iid, revision, BoxBag, slot, GoldCoin).Scan(&qty)
	if err == sql.ErrNoRows {
		return 0, 0, 0, ErrRevision
	}
	if err != nil {
		return
	}
	if qty == 1 {
		_, err = tx.Exec("DELETE FROM holding WHERE iid=?", iid)
	} else if qty > 1 {
		_, err = tx.Exec("UPDATE holding SET qty=qty-1,rev=rev+1 WHERE iid=?", iid)
	} else {
		return 0, 0, 0, ErrRange
	}
	if err != nil {
		return
	}
	err = tx.QueryRow(`UPDATE wallet SET coin=coin+?,rev=rev+1 WHERE cid=? AND coin<=? RETURNING coin,rev`, GoldValue, cid, int64(1<<62)-GoldValue).Scan(&coin, &rev)
	if err != nil {
		return
	}
	bag, err = bumpBag(tx, cid)
	if err == nil {
		err = d.commit(tx)
	}
	return
}

func (d *DB) MazeEvents(now int64) ([]MazeEvent, error) {
	if err := d.ExpireMazes(now); err != nil {
		return nil, err
	}
	rows, err := d.sql.Query("SELECT id,map_key,x,y,plan,cleared,expires FROM maze_event WHERE world=? ORDER BY id", d.world)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []MazeEvent
	for rows.Next() {
		var e MazeEvent
		if err = rows.Scan(&e.ID, &e.Site.Map, &e.Site.X, &e.Site.Y, &e.Plan, &e.Cleared, &e.Expires); err != nil {
			return nil, err
		}
		if !e.validPlan() {
			return nil, ErrRange
		}
		events = append(events, e)
	}
	return events, rows.Err()
}
func (d *DB) ExpireMazes(now int64) error {
	_, err := d.sql.Exec("DELETE FROM maze_event WHERE world=? AND expires<=?", d.world, now)
	return err
}

func (d *DB) AdvanceMaze(id int64, cleared int, now int64) error {
	// The final challenge is distinct from clearing the last floor.
	res, err := d.sql.Exec(`UPDATE maze_event SET cleared=cleared+1 WHERE world=? AND id=? AND cleared=? AND cleared<length(plan) AND expires>?`, d.world, id, cleared, now)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 1 {
		return nil
	}
	res, err = d.sql.Exec(`DELETE FROM maze_event WHERE world=? AND id=? AND cleared=? AND cleared=length(plan) AND cleared>0 AND expires>?`, d.world, id, cleared, now)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrRevision
	}
	return nil
}
