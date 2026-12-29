package nxstore

import (
	"database/sql"
	"errors"
	"time"

	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/sim/road"
)

const expeditionSchema = `
CREATE TABLE IF NOT EXISTS expedition_gear (
 world TEXT NOT NULL, cid INTEGER NOT NULL, owned INTEGER NOT NULL, relic INTEGER NOT NULL, sites INTEGER NOT NULL,
 PRIMARY KEY(world,cid)
);
CREATE TABLE IF NOT EXISTS expedition_rewards (
 world TEXT NOT NULL, occurrence TEXT NOT NULL, cid INTEGER NOT NULL, damage INTEGER NOT NULL, counters INTEGER NOT NULL,
 objectives INTEGER NOT NULL, pending INTEGER NOT NULL, PRIMARY KEY(world,occurrence,cid)
);
CREATE INDEX IF NOT EXISTS expedition_pending ON expedition_rewards(world,cid,pending);
CREATE TABLE IF NOT EXISTS expedition_paths (
 world TEXT NOT NULL, occurrence TEXT NOT NULL, until_at INTEGER NOT NULL, PRIMARY KEY(world,occurrence)
);
CREATE INDEX IF NOT EXISTS expedition_expiry ON expedition_paths(world,until_at);
`

const supplies = 2100001

// A satchel accepts the same plain bound doses as a field pickup. A legacy
// bag still needs a separate slot. Use the character's stored layout even
// when a teammate is settling the expedition for an offline member.
func (d *DB) giveExpeditionPotion(tx *sql.Tx, cid int64, tpl int) (int64, error) {
	state, err := d.bagState(tx, cid)
	if err != nil {
		return 0, err
	}
	return d.giveDropIn(tx, cid, tpl, BindStarter, 0, 0, state.multi)
}

// The occurrence row doubles as a receipt. A full bag changes only the
// destination. There is no moment where a potion exists in both places.
func (d *DB) award(tx *sql.Tx, p *road.Progress, occ string, cid int64, o road.Outcome) error {
	if !o.Credit.Earned() {
		return nil
	}
	// 私场用独立武器组，无怪物等级。按 C01 的首领系数和一级基数结算，
	// 每次合资格胜利计一次职业和主手练习，不冒记野外技能。
	if _, err := trainIn(tx, cid, progress.Reward{XP: 12 * progress.FieldXP(1, 1, false), Practice: true}); err != nil {
		return err
	}
	c := o.Credit
	if o.Breaks > 0 {
		if _, err := tx.Exec(`INSERT INTO expedition_paths VALUES(?,?,?) ON CONFLICT(world,occurrence) DO NOTHING`, d.world, occ, time.Now().Unix()+600); err != nil {
			return err
		}
		if err := tx.QueryRow(`SELECT MAX(until_at) FROM expedition_paths WHERE world=?`, d.world).Scan(&p.SharedUntil); err != nil {
			return err
		}
	}
	rev, err := d.giveExpeditionPotion(tx, cid, supplies)
	pending := errors.Is(err, ErrSpace)
	if pending {
		p.Pending++
	} else if err != nil {
		return err
	} else {
		p.BagRev = rev
	}
	p.Owned |= o.Finds()
	if o.Vault.Layout != 0 {
		p.Chapter.Vaults++
		elapsed := uint32(o.Vault.Elapsed)
		if p.Chapter.Best == 0 || elapsed < p.Chapter.Best {
			p.Chapter.Best = elapsed
		}
		bonus := uint32(2)
		if o.Vault.Plates == 3 {
			bonus++
		}
		p.Chapter.Earn(bonus)
	} else {
		p.Chapter.Earn(1)
	}
	_, err = tx.Exec(`INSERT INTO expedition_rewards(world,occurrence,cid,damage,counters,objectives,pending) VALUES(?,?,?,?,?,?,?)`, d.world, occ, cid, c.Damage, c.Counters, c.Objectives, pending)
	return err
}

// Reissuing a claim after a lost response cannot claim a different potion.
// The bag revision is advanced inside the same transaction as the receipt.
func (d *DB) ClaimSupplies(cid, expected int64) (road.Progress, error) {
	return d.changeRoad(cid, func(tx *sql.Tx, p *road.Progress) error {
		if p.BagRev != expected {
			return ErrRoadConflict
		}
		if p.Pending == 0 {
			return ErrMissing
		}
		var err error
		if p.BagRev, err = d.giveExpeditionPotion(tx, cid, supplies); err != nil {
			return err
		}
		r, err := tx.Exec(`UPDATE expedition_rewards SET pending=0 WHERE rowid=(SELECT rowid FROM expedition_rewards
 WHERE world=? AND cid=? AND pending=1 ORDER BY rowid LIMIT 1)`, d.world, cid)
		if err != nil {
			return err
		}
		if n, err := r.RowsAffected(); err != nil || n != 1 {
			return ErrRoadConflict
		}
		p.Pending--
		return nil
	})
}

func (d *DB) EquipRelic(cid int64, slot byte) (road.Progress, error) {
	return d.changeRoad(cid, func(tx *sql.Tx, p *road.Progress) error {
		if slot > 8 || slot != 0 && p.Owned&(1<<(slot-1)) == 0 {
			return ErrMissing
		}
		p.Relic = slot
		return nil
	})
}

func (d *DB) Discover(cid int64, site byte) (road.Progress, error) {
	return d.changeRoad(cid, func(tx *sql.Tx, p *road.Progress) error {
		if site >= 4 {
			return ErrRange
		}
		if p.Sites&(1<<site) == 0 {
			p.Chapter.Earn(1)
		}
		p.Sites |= 1 << site
		if p.Sites&1 != 0 {
			p.Owned |= 8
		}
		if p.Sites&14 == 14 {
			p.Owned |= 128
		}
		return nil
	})
}

// Settle the frozen roster together, including disconnected, unexpired
// seats. Disconnects cannot split a victory into different reward sets.
func (d *DB) CommitExpedition(occ string, state road.State) (map[int]road.Progress, error) {
	if !state.Done || state.Bull != 0 || len(state.Players) < 1 || len(state.Players) > 3 {
		return nil, ErrRange
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	out := map[int]road.Progress{}
	for _, a := range state.Players {
		if _, duplicate := out[a.ID]; duplicate || a.ID <= 0 {
			return nil, ErrRange
		}
		cid := int64(a.ID)
		o := road.SummarizeFor(state, a.ID)
		if !o.Credit.Earned() {
			out[a.ID], err = d.readRoad(tx, cid)
		} else {
			out[a.ID], err = d.changeRoadIn(tx, cid, d.recordRoad(occ, cid, o))
		}
		if err != nil {
			return nil, err
		}
	}
	if err = d.commit(tx); err != nil {
		return nil, err
	}
	return out, nil
}
