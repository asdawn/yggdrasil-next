package nxstore

import (
	"database/sql"
	"errors"
)

// SalvageQuote binds the destructive action to the displayed instance, the
// slot it occupied, and the previewed output. Never accept a template as an ID.
type SalvageQuote struct {
	IID, Revision      int64
	Slot, Bind, Powder int
	AllowGuard         bool // both training and items were negotiated
}

// A starter can share a template with a rolled item, but has grade zero.
// Keep ordinary equipment eligible for storage and salvage in sync.
func ordinaryFieldGear(tpl, grade int) bool {
	k, level := tpl/1000-1000, tpl%1000
	weapon := k >= 1 && k <= 5 || k >= 21 && k <= 23
	armour := k >= 31 && k <= 35 || k >= 41 && k <= 45 || k >= 51 && k <= 55
	return (weapon || armour) && level >= 1 && level <= 200 && grade >= 1 && grade <= 7
}

// FieldAccessory is the released ring and crest pool. In particular a
// named crest, a fabricated grade or a socketed item is never recycled as
// an ordinary field piece. Both rings can use the same template.
func FieldAccessory(h Holding) bool {
	family, level := h.Tpl/1000, h.Tpl%1000
	return (family == 1061 || family == 1062) && level >= 1 && level <= 200 &&
		(h.Grade == 1 || h.Grade == 2) && h.Bind == 0 && h.Plus == 0 && h.Rune1 == 0 && h.Rune2 == 0 && h.Qty == 1
}

// I02 §3.2 uses quality 5 for both cyan subtypes. GuardGrade (6)
// distinguishes the set subtype in storage. The camp drop is tier 2,
// the citadel and the three smith recipes are tier 3.
func guardPowder(h Holding) int {
	if h.Grade != GuardGrade || h.Rune1 != 0 || h.Rune2 != 0 || h.MaxDur != 1000 ||
		h.Dur < 0 || h.Dur > h.MaxDur {
		return 0
	}
	switch {
	case h.Tpl == 1077155:
		return 6 + h.Plus/3
	case h.Tpl == 1078195 || guardPiece(h.Tpl):
		return 7 + h.Plus/3
	}
	return 0
}

// SalvagePowder applies I02 to ordinary field gear. The three regional
// class pools can also supply a plain, unbound white offhand. Never let
// a bound starter sharing its template through this exception.
func SalvagePowder(h Holding) int {
	if FieldAccessory(h) {
		return h.Grade
	}
	if k := h.Tpl / 1000; k >= 1011 && k <= 1015 {
		lv := h.Tpl % 1000
		if lv >= 1 && lv <= 200 && h.Bind == 0 && h.Grade == 1 && h.Plus == 0 && h.Rune1 == 0 && h.Rune2 == 0 && h.Qty == 1 {
			return 1
		}
		return 0
	}
	if h.Plus < 0 || h.Plus > 15 || h.Bind != 0 && h.Bind != BindStarter || h.Qty != 1 {
		return 0
	}
	if !ordinaryFieldGear(h.Tpl, h.Grade) {
		return guardPowder(h)
	}
	return h.Grade + h.Plus/3
}

func (d *DB) Salvage(cid int64, q SalvageQuote) (int64, error) {
	if q.IID <= 0 || q.Revision <= 0 || q.Slot < 0 || q.Slot >= 80 || q.Powder < 1 {
		return 0, ErrRange
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var h Holding
	err = tx.QueryRow(`SELECT rev,tpl,qty,bind,grade,plus,rune1,rune2,dur,max_dur FROM holding
		WHERE cid=? AND iid=? AND container=? AND slot=?`, cid, q.IID, BoxBag, q.Slot).
		Scan(&h.Rev, &h.Tpl, &h.Qty, &h.Bind, &h.Grade, &h.Plus, &h.Rune1, &h.Rune2, &h.Dur, &h.MaxDur)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrMissing
	}
	if err != nil {
		return 0, err
	}
	if h.Rev != q.Revision {
		return 0, ErrRevision
	}
	if !q.AllowGuard && (guardPiece(h.Tpl) || FieldGuardPiece(h.Tpl)) {
		return 0, ErrUnmet
	}
	amount := SalvagePowder(h)
	if amount != q.Powder || h.Bind != q.Bind {
		return 0, ErrUnmet
	}
	// The unique consumed iid remains in the log even after the item is gone.
	if _, err = tx.Exec(`INSERT INTO salvage_log(iid,cid,rev,tpl,grade,plus,rune1,rune2,bind,powder)
		VALUES(?,?,?,?,?,?,?,?,?,?)`, q.IID, cid, h.Rev, h.Tpl, h.Grade, h.Plus, h.Rune1, h.Rune2, h.Bind, amount); err != nil {
		return 0, err
	}
	if err = takeOne(tx, cid, q.IID); err != nil {
		return 0, err
	}
	// At most twelve powder. Fill existing stacks of the same binding first.
	// The removed piece always leaves room for a partial or new stack.
	limit := stackCapacity(RunePowder)
	for amount > 0 {
		var id int64
		var qty int
		err = tx.QueryRow(fillStackSQL, cid, BoxBag, RunePowder, h.Bind, limit).Scan(&id, &qty)
		if errors.Is(err, sql.ErrNoRows) {
			id, err = d.alloc(tx)
			if err != nil {
				return 0, err
			}
			if _, err = tx.Exec(`INSERT INTO holding(iid,cid,tpl,slot,rev,bind,container,qty,dur,max_dur) VALUES(?,?,?,?,1,?,?,?,0,0)`, id, cid, RunePowder, q.Slot, h.Bind, BoxBag, amount); err != nil {
				return 0, err
			}
			break
		}
		if err != nil {
			return 0, err
		}
		add := min(limit-qty, amount)
		if _, err = tx.Exec("UPDATE holding SET qty=qty+?,rev=rev+1 WHERE iid=?", add, id); err != nil {
			return 0, err
		}
		amount -= add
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
