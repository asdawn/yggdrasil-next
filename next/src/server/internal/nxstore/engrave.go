package nxstore

import (
	"database/sql"
	"errors"
	"reliquia/server/internal/next/attire"

	"reliquia/server/internal/dataspec"
)

// Etch references both the selected stack and the exact visible main hand.
// Any wear, swap, double-click or replay after the quote invalidates the edit.
type Etch struct {
	Source, SourceRev, Weapon, WeaponRev int64
	Slot, SourceQty                      int
	Clear                                bool
}

// Keep an explicitly selected stack even when the other bind class would
// take priority during automatic selection. Never substitute a stale ID.
func chosenMaterial(tx *sql.Tx, cid int64, slot int, iid, revision int64, sourceQty int) (tpl, bind int, err error) {
	var usable bool
	var qty int
	err = tx.QueryRow(`SELECT tpl,bind,qty,`+forgeStack+` FROM holding
		WHERE cid=? AND container=? AND slot=? AND iid=? AND rev=?`,
		cid, BoxBag, slot, iid, revision).Scan(&tpl, &bind, &qty, &usable)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, ErrRevision
	}
	// A single unit is the legacy request. Only internal callers may
	// omit the preview. Network requests must pass the parser first.
	if err == nil && sourceQty != 0 && sourceQty != 1 && sourceQty != qty {
		return 0, 0, ErrRevision
	}
	if err == nil && !usable {
		return 0, 0, ErrUnmet
	}
	return tpl, bind, err
}

func autoMaterial(tx *sql.Tx, cid int64, tpl int) (iid int64, bind int, err error) {
	err = tx.QueryRow(`SELECT iid,bind FROM holding WHERE cid=? AND container=? AND tpl=? AND `+
		forgeStack+forgeOrder+` LIMIT 1`, cid, BoxBag, tpl).Scan(&iid, &bind)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, ErrUnmet
	}
	return iid, bind, err
}

func (d *DB) Engrave(cid int64, op Etch, rules dataspec.NextRuneRules) (int64, error) {
	if op.Source <= 0 || op.Weapon <= 0 || op.SourceRev <= 0 || op.WeaponRev <= 0 || op.Slot < 0 || op.Slot >= 80 {
		return 0, ErrRange
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var tpl, grade, dur, r1, r2 int
	if err = tx.QueryRow("SELECT tpl,grade,dur,rune1,rune2 FROM holding WHERE cid=? AND container=? AND slot=1 AND iid=? AND rev=?", cid, BoxEquip, op.Weapon, op.WeaponRev).Scan(&tpl, &grade, &dur, &r1, &r2); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrRevision
		}
		return 0, err
	}
	source, _, err := chosenMaterial(tx, cid, op.Slot, op.Source, op.SourceRev, op.SourceQty)
	if err != nil {
		return 0, err
	}
	if grade > 1 && tpl != 1090001 || (dur <= 0 && tpl != 1090001) || tpl < 1001001 || (tpl > 1090001 && !attire.Has(tpl)) {
		return 0, ErrUnmet
	}
	powder := rules.Rule.Powder
	option := 601
	if op.Clear {
		if r1 == 0 || source != powder {
			return 0, ErrUnmet
		}
		r1, r2, option = 0, 0, 603
	} else {
		if r2 != 0 {
			return 0, ErrUnmet
		}
		ids := []int{source}
		if r1 != 0 {
			ids = []int{r1, source}
			option = 602
		}
		if _, ok := rules.Fit((tpl-1000000)/1000, ids); !ok {
			return 0, ErrUnmet
		}
		if r1 == 0 {
			r1 = source
		} else {
			r2 = source
		}
	}
	fee, ok := rules.SocketCoin(option, tpl%1000)
	if !ok || fee <= 0 {
		return 0, ErrRange
	}
	res, err := tx.Exec("UPDATE wallet SET coin=coin-?,rev=rev+1 WHERE cid=? AND coin>=?", fee, cid, fee)
	if err != nil {
		return 0, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return 0, err
	} else if n != 1 {
		return 0, ErrBalance
	}
	if !op.Clear {
		id, _, err := autoMaterial(tx, cid, powder)
		if err != nil {
			return 0, err
		}
		if err = takeOne(tx, cid, id); err != nil {
			return 0, err
		}
	}
	if err = takeOne(tx, cid, op.Source); err != nil {
		return 0, err
	}
	if _, err = tx.Exec("UPDATE holding SET rune1=?,rune2=?,bind=?,rev=rev+1 WHERE cid=? AND iid=?", r1, r2, BindStarter, cid, op.Weapon); err != nil {
		return 0, err
	}
	rev, err := bumpBag(tx, cid)
	if err != nil {
		return 0, err
	}
	if err = d.commit(tx); err != nil {
		return 0, err
	}
	return rev, nil
}

func takeOne(tx *sql.Tx, cid, iid int64) error {
	res, err := tx.Exec("DELETE FROM holding WHERE cid=? AND iid=? AND container=? AND qty=1", cid, iid, BoxBag)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 1 {
		return nil
	}
	res, err = tx.Exec("UPDATE holding SET qty=qty-1,rev=rev+1 WHERE cid=? AND iid=? AND container=? AND qty>1", cid, iid, BoxBag)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return ErrUnmet
	}
	return nil
}
