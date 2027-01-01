package nxstore

import (
	"database/sql"
	"reliquia/server/internal/next/attire"
	"slices"

	"reliquia/server/internal/next/satchel"
)

// The PC wire format already uses 3 for the field overflow locker. Keep both
// vault pages separate from that locker and from worn items.
const (
	BoxPersonal = 11
	BoxShared   = 12
	VaultSlots  = 48
)

type VaultMove struct {
	From, To      int64
	Slot          int
	IID, Revision int64
}

// VaultSpaceError is only returned after validating the item and failing
// a multi-cell withdrawal. A full vault, legacy bag or stack keeps ErrSpace.
type VaultSpaceError struct {
	Size satchel.Size
}

func (e *VaultSpaceError) Error() string { return ErrSpace.Error() }
func (e *VaultSpaceError) Unwrap() error { return ErrSpace }

// Binding a field drop to its owner with a gem does not make it a starter.
// Region grades follow gate.regionLoot. Only the smith's actual equipment
// templates and grades can be deposited as character-bound results.
func personalGear(tpl, grade int) bool {
	if tpl == FeatherCloak {
		return grade == 1
	}
	if tpl == SpineBow {
		return grade == 1 || grade == 0 // legacy drops omitted the white grade
	}
	if ordinaryFieldGear(tpl, grade) || tpl == goldBoot || (guardPiece(tpl) || FieldGuardPiece(tpl)) && grade == GuardGrade {
		return true
	}
	if level := tpl % 1000; level < 1 || level > 200 {
		return false
	}
	switch tpl / 1000 {
	case 1006: // preserve the original white-weapon rule for legacy items
		return grade == 1
	case 1064: // cold cloak, both atlas tiers are green
		return grade == 2
	case 1076: // include legacy drift drops
		return grade == 1 || grade == 2
	case 1077:
		return grade == 2
	case 1078:
		return grade == 3
	default:
		return false
	}
}

func storable(tpl, bind, grade int, shared bool) bool {
	if attire.Has(tpl) {
		return bind == 0 || !shared
	}
	if tpl == LifeJewel || SocketStone(tpl) || tpl == TownScroll {
		return bind == 0 || !shared
	}
	// A hero may put their own bound starter gear away, never share it.
	if tpl >= 1090001 && tpl <= 1090003 {
		return !shared && bind == BindStarter && (grade == 0 || tpl == 1090001 && grade == 5)
	}
	if tpl == TownScroll {
		return bind == 0
	}
	// Books and proofs are not ordinary transferable gear.
	if tpl == 1071001 || tpl == 1072001 || tpl >= 1090000 && tpl < 1100000 {
		return false
	}
	if tpl >= 2100101 && tpl <= 2100136 {
		return bind == 0 || (!shared && bind == BindStarter)
	}
	if bind != 0 {
		if tpl == HarmonyShard || tpl == GemHarmony || tpl == RunePowder || tpl == ForestFeather || tpl == GuardPattern ||
			tpl == RecipeScrap || tpl >= 2000021 && tpl <= 2000023 || tpl >= 2000031 && tpl <= 2000036 {
			return !shared && bind == BindStarter && (grade == 0 || tpl == 1090001 && grade == 5)
		}
		return !shared && bind == BindStarter && (tpl == ReassignDew || personalGear(tpl, grade))
	}
	return tpl >= 1001001 && tpl < 1090000 ||
		tpl >= 2000001 && tpl <= 2000036 || tpl == 2000050 ||
		tpl >= 2100001 && tpl <= 2100021
}

// A world owns one SQLite file. Only the shared page may read a sibling
// character's item. Its cid is reassigned only on a committed withdrawal.
func (d *DB) VaultItems(cid int64) ([]Holding, error) {
	return d.items(`(cid=? AND container=?) OR (container=? AND cid IN
	(SELECT cid FROM roster WHERE aid=(SELECT aid FROM roster WHERE cid=?)))`, cid, BoxPersonal, BoxShared, cid)
}

// Only ordinary stackable items may lose their individual ID on a merge.
// Apply the same predicate to both sides of a transfer.
const plainVaultStack = `(grade=0 AND plus=0 AND rune1=0 AND rune2=0 AND dur=0 AND max_dur=0
	AND dig_map='' AND dig_x=0 AND dig_y=0)`

// MoveVault keeps the existing single-stack and free-slot choices. If the
// page is full, distribute a whole transfer across compatible stacks in slot
// order, but only when they can accept the entire source in one commit.
func (d *DB) MoveVault(aid, cid int64, move VaultMove) (int64, error) {
	vault := move.To
	if move.To == BoxBag {
		vault = move.From
	} else if move.From != BoxBag {
		return 0, ErrRange
	}
	limitFrom := VaultSlots
	if move.From == BoxBag && d.multi.Load() {
		limitFrom = satchel.Cells
	}
	if (vault != BoxPersonal && vault != BoxShared) || move.IID <= 0 || move.Revision <= 0 || move.Slot < 0 || move.Slot >= limitFrom {
		return 0, ErrRange
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var h Holding
	var plain bool
	err = tx.QueryRow(`SELECT h.cid,h.tpl,h.bind,h.rev,h.grade,h.qty,`+plainVaultStack+` FROM holding h
	JOIN roster owner ON owner.cid=h.cid JOIN roster dest ON dest.cid=? AND dest.aid=owner.aid
	WHERE owner.aid=? AND h.iid=? AND h.container=? AND h.slot=?`, cid, aid, move.IID, move.From, move.Slot).
		Scan(&h.CID, &h.Tpl, &h.Bind, &h.Rev, &h.Grade, &h.Qty, &plain)
	if err == sql.ErrNoRows {
		return 0, ErrMissing
	}
	if err != nil {
		return 0, err
	}
	if move.From != BoxShared && h.CID != cid {
		return 0, ErrOwner
	}
	if move.Revision != h.Rev {
		return 0, ErrRevision
	}
	if !storable(h.Tpl, h.Bind, h.Grade, vault == BoxShared) {
		return 0, ErrBound
	}
	rows, err := tx.Query(`SELECT slot,iid,rev,tpl,bind,qty,`+plainVaultStack+` FROM holding WHERE container=? AND
	(cid=? OR (?=? AND cid IN (SELECT cid FROM roster WHERE aid=?))) ORDER BY slot`, move.To, cid, move.To, BoxShared, aid)
	if err != nil {
		return 0, err
	}
	var used [VaultSlots]bool
	var contents [VaultSlots]int
	type fill struct {
		iid, rev int64
		qty      int
	}
	var fills []fill
	single := false
	left := h.Qty
	limit := stackCapacity(h.Tpl)
	for rows.Next() {
		var dst Holding
		var ordinary bool
		if err := rows.Scan(&dst.Slot, &dst.IID, &dst.Rev, &dst.Tpl, &dst.Bind, &dst.Qty, &ordinary); err != nil {
			rows.Close()
			return 0, err
		}
		if dst.Slot < 0 || dst.Slot >= satchel.Cells || dst.Slot >= VaultSlots && move.To != BoxBag {
			continue
		}
		if dst.Slot < VaultSlots {
			used[dst.Slot] = true
			contents[dst.Slot] = dst.Tpl
		}
		if single || !plain || !ordinary || limit <= 1 || dst.Tpl != h.Tpl || dst.Bind != h.Bind ||
			h.Qty <= 0 || h.Qty > limit || dst.Qty <= 0 || dst.Qty >= limit {
			continue
		}
		room := limit - dst.Qty
		if room >= h.Qty {
			fills = []fill{{dst.IID, dst.Rev, h.Qty}}
			single = true
		} else if left > 0 {
			add := min(left, room)
			fills = append(fills, fill{dst.IID, dst.Rev, add})
			left -= add
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	slot := -1
	if !single {
		slot = slices.Index(used[:], false)
		var blocked blockedSlot
		if move.To != BoxBag && d.table != nil && slot >= 0 {
			contents[slot] = h.Tpl
			if !vaultFits(d.table, contents) {
				slot = -1
			}
		}
		if move.To == BoxBag && d.multi.Load() {
			slot, blocked, err = d.freeBagSized(tx, cid, h.Tpl, h.Qty)
			if err == ErrSpace {
				slot = -1
			} else if err != nil {
				return 0, err
			}
		}
		if slot < 0 && (left != 0 || len(fills) == 0) {
			if blocked.size.W*blocked.size.H > 1 {
				return 0, &VaultSpaceError{Size: blocked.size}
			}
			return 0, ErrSpace
		}
	}
	var res sql.Result
	if slot < 0 {
		for _, f := range fills {
			res, err = tx.Exec(`UPDATE holding SET qty=qty+?,rev=rev+1 WHERE iid=? AND rev=?`, f.qty, f.iid, f.rev)
			if err != nil {
				return 0, err
			}
			if n, err := res.RowsAffected(); err != nil || n != 1 {
				return 0, ErrRevision
			}
		}
		res, err = tx.Exec(`DELETE FROM holding WHERE iid=? AND cid=? AND rev=? AND container=? AND slot=?`, move.IID, h.CID, move.Revision, move.From, move.Slot)
	} else {
		res, err = tx.Exec(`UPDATE holding SET cid=?,container=?,slot=?,rev=rev+1 WHERE iid=? AND cid=? AND rev=? AND container=? AND slot=?`, cid, move.To, slot, move.IID, h.CID, move.Revision, move.From, move.Slot)
	}
	if err != nil {
		return 0, err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return 0, ErrRevision
	}
	rev, err := bumpBag(tx, cid)
	if err != nil {
		return 0, err
	}
	return rev, d.commit(tx)
}
