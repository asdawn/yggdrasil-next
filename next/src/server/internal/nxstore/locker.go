package nxstore

import (
	"database/sql"

	"reliquia/server/internal/next/satchel"
)

const lockerPage = 48

// LockerFullError carries the actual shortage at the time of the failed
// pickup. Personal rewards can extend the queue beyond the visible page.
type LockerFullError struct {
	Need int
	Size satchel.Size
}

func (e *LockerFullError) Error() string { return ErrSpace.Error() }
func (e *LockerFullError) Unwrap() error { return ErrSpace }

// LockerClaimError describes a failed multi-cell claim. FitsSorted means
// including this exact instance in the layout would make it fit.
type LockerClaimError struct {
	Size       satchel.Size
	FitsSorted bool
}

func (e *LockerClaimError) Error() string { return ErrSpace.Error() }
func (e *LockerClaimError) Unwrap() error { return ErrSpace }

// A field pickup is either a single item or a bound chart. The existing
// holding table also owns overflow, separate from expedition receipts.
type FieldDrop struct {
	Tpl, Bind, Grade, Plus int
	Site                   DigSite
	TowerReward            bool
}

func (d *DB) PickDrop(cid int64, drop FieldDrop) (bag int64, stored bool, err error) {
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	return d.commitDrop(tx, cid, drop)
}

func (drop FieldDrop) valid() bool {
	if !validGrant(drop.Tpl, drop.Bind, drop.Grade, drop.Plus) {
		return false
	}
	if drop.Tpl == FieldChart {
		return drop.Bind == BindStarter && drop.Site.Map != "" && drop.Site.X > 0 && drop.Site.Y > 0
	}
	return !drop.TowerReward && drop.Site == (DigSite{})
}

// Skill book claims set the quest bit in this same transaction. Do not
// publish either the revision or destination until the commit succeeds.
func (d *DB) commitDrop(tx *sql.Tx, cid int64, drop FieldDrop) (bag int64, stored bool, err error) {
	return d.commitReward(tx, cid, drop, drop.TowerReward)
}

func (d *DB) commitReward(tx *sql.Tx, cid int64, drop FieldDrop, personal bool) (bag int64, stored bool, err error) {
	if !drop.valid() {
		return 0, false, ErrRange
	}
	if drop.Tpl == FieldChart {
		bag, err = d.giveChartIn(tx, cid, drop.Site)
	} else {
		bag, err = d.giveDropIn(tx, cid, drop.Tpl, drop.Bind, drop.Grade, drop.Plus, true)
	}
	if err == ErrSpace {
		// With both grids full, leave loot on the ground and books unclaimed.
		// A tower chart has no public ground to return to. Refusing a
		// dig prize here would let a full pack reroll every gear result.
		if !personal {
			var count int
			if err := tx.QueryRow("SELECT COUNT(*) FROM holding WHERE cid=? AND container=?", cid, BoxLocker).Scan(&count); err != nil {
				return 0, false, err
			}
			if count >= lockerPage {
				if d.table != nil {
					if size, ok := d.table.Size(drop.Tpl); ok {
						return 0, false, &LockerFullError{Need: count - lockerPage + 1, Size: size}
					}
				}
				return 0, false, ErrSpace
			}
		}
		// Legacy clients send only a uint32 slot. A character's monotonically
		// increasing bag revision is never reused, even across restarts.
		bag, err = bumpBag(tx, cid)
		if err != nil {
			return 0, false, err
		}
		if bag <= 0 || bag > 1<<32-1 {
			return 0, false, ErrRange
		}
		iid, err := d.alloc(tx)
		if err != nil {
			return 0, false, err
		}
		dur := gearDurability(drop.Tpl)
		_, err = tx.Exec(`INSERT INTO holding(iid,cid,tpl,slot,rev,bind,container,qty,dur,max_dur,grade,plus,dig_map,dig_x,dig_y)
			VALUES(?,?,?,?,1,?,?,1,?,?,?,?,?,?,?)`, iid, cid, drop.Tpl, bag, drop.Bind, BoxLocker, dur, dur, drop.Grade, drop.Plus, drop.Site.Map, drop.Site.X, drop.Site.Y)
		if err != nil {
			return 0, false, err
		}
		stored = true
	} else if err == sql.ErrNoRows {
		return 0, false, ErrMissing
	} else if err != nil {
		return 0, false, err
	}
	if err = d.commit(tx); err != nil {
		return 0, false, err
	}
	return bag, stored, nil
}

// Bound the snapshot to one grid. A claim exposes the next oldest item.
func (d *DB) LockerItems(cid int64) ([]Holding, int, error) {
	rows, err := d.items("iid IN (SELECT iid FROM holding WHERE cid=? AND container=? ORDER BY iid LIMIT ?)", cid, BoxLocker, lockerPage)
	total := len(rows)
	if err == nil && total == lockerPage {
		err = d.sql.QueryRow("SELECT COUNT(*) FROM holding WHERE cid=? AND container=?", cid, BoxLocker).Scan(&total)
	}
	return rows, total, err
}

func (d *DB) ClaimLocker(cid int64, slot int, iid, rev int64) (int64, error) {
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	return d.claimLockerIn(tx, cid, slot, iid, rev, nil)
}

// Only an explicit, version-checked satchel request supplies a state. A
// normal claim never rearranges the bag, even if the item is in the locker
// because of a previous failed fit. Prefer a merge or an existing gap first.
func (d *DB) claimLockerIn(tx *sql.Tx, cid int64, slot int, iid, rev int64, state *bagState) (int64, error) {
	h := Holding{CID: cid, Slot: slot, Container: BoxLocker, Qty: 1}
	var plain bool
	err := tx.QueryRow(`SELECT iid,rev,tpl,bind,qty,`+plainVaultStack+` FROM holding WHERE cid=? AND container=? AND slot=?`,
		cid, BoxLocker, slot).Scan(&h.IID, &h.Rev, &h.Tpl, &h.Bind, &h.Qty, &plain)
	if err == sql.ErrNoRows {
		return 0, ErrMissing
	}
	if err != nil {
		return 0, err
	}
	if (iid != 0 || rev != 0) && (iid != h.IID || rev != h.Rev) {
		return 0, ErrRevision
	}
	merged := false
	if h.Qty < 1 || h.Qty > stackCapacity(h.Tpl) {
		return 0, ErrRange
	}
	if plain && h.Qty == 1 {
		merged, err = stackOne(tx, cid, h.Tpl, h.Bind, true)
		if err != nil {
			return 0, err
		}
	}
	if merged {
		_, err = tx.Exec("DELETE FROM holding WHERE iid=?", h.IID)
	} else {
		dst, blocked, e := d.freeBagSized(tx, cid, h.Tpl, h.Qty)
		if e == ErrSpace && state != nil {
			rev, err := d.tidySatchel(tx, cid, state.bagRev, &h)
			if err == ErrSpace && blocked.size.W*blocked.size.H > 1 {
				return 0, &LockerClaimError{Size: blocked.size}
			}
			return rev, err
		}
		if e == ErrSpace && blocked.size.W*blocked.size.H > 1 {
			// A normal claim may preview verb 19 but cannot rearrange the bag.
			_, planErr := d.sortedSatchel(blocked.layout, &h)
			return 0, &LockerClaimError{Size: blocked.size, FitsSorted: planErr == nil}
		}
		if e != nil {
			return 0, e
		}
		_, err = tx.Exec("UPDATE holding SET container=?,slot=?,rev=rev+1 WHERE iid=?", BoxBag, dst, h.IID)
	}
	if err != nil {
		return 0, err
	}
	bag, err := bumpBag(tx, cid)
	if err != nil {
		return 0, err
	}
	if err := d.commit(tx); err != nil {
		return 0, err
	}
	return bag, nil
}
