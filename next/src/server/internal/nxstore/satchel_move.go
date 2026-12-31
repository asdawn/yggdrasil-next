package nxstore

import (
	"database/sql"
	"errors"

	"reliquia/server/internal/next/satchel"
)

type bagState struct {
	multi           bool
	charRev, bagRev int64
}

// A world can host both layouts. Only the persisted character setting decides
// capacity, never the client or the presence of multi-cell gear in a vault.
func (d *DB) bagState(tx *sql.Tx, cid int64) (bagState, error) {
	var b bagState
	if !d.multi.Load() {
		return b, nil
	}
	err := tx.QueryRow("SELECT satchel,char_rev,bag_rev FROM roster WHERE cid=?", cid).Scan(&b.multi, &b.charRev, &b.bagRev)
	if errors.Is(err, sql.ErrNoRows) {
		return b, ErrMissing
	}
	return b, err
}

func carriedItems(tx *sql.Tx, cid int64) ([]Holding, []satchel.Item, error) {
	items, err := readItems(tx, "cid=? AND container IN (?,?)", cid, BoxBag, BoxEquip)
	if err != nil {
		return nil, nil, err
	}
	layout := make([]satchel.Item, len(items))
	for i, h := range items {
		if h.Qty < 1 || h.Qty > stackCapacity(h.Tpl) {
			return nil, nil, ErrRange
		}
		layout[i] = satchel.Item{IID: h.IID, Tpl: h.Tpl, Position: satchel.Position{Worn: h.Container == BoxEquip, Slot: h.Slot}}
	}
	return items, layout, nil
}

// Check the current transaction, including slots released by earlier inputs
// and rectangles already occupied by other outputs in the same award.
func (d *DB) freeBag(tx *sql.Tx, cid int64, tpl, qty int) (int, error) {
	slot, _, err := d.freeBagSized(tx, cid, tpl, qty)
	return slot, err
}

// Preserve the actual layout on a miss for a read-only claim preview.
// Legacy slots never report dimensions, even in a mixed-layout world.
type blockedSlot struct {
	size   satchel.Size
	layout []satchel.Item
}

func (d *DB) freeBagSized(tx *sql.Tx, cid int64, tpl, qty int) (int, blockedSlot, error) {
	var none blockedSlot
	state, err := d.bagState(tx, cid)
	if err != nil {
		return 0, none, err
	}
	if !state.multi {
		at, err := freeSingleSlot(tx, cid)
		return at, none, err
	}
	size, ok := d.table.Size(tpl)
	if !ok || qty < 1 || qty > stackCapacity(tpl) {
		return 0, none, ErrRange
	}
	_, layout, err := carriedItems(tx, cid)
	if err != nil {
		return 0, none, err
	}
	grid, err := d.table.Inspect(layout)
	if err != nil {
		return 0, none, ErrRange
	}
	at := grid.First(size)
	if at == satchel.Auto {
		return 0, blockedSlot{size, layout}, ErrSpace
	}
	return at, none, nil
}

func (d *DB) sortedSatchel(layout []satchel.Item, extra *Holding) ([]satchel.Item, error) {
	if _, err := d.table.Inspect(layout); err != nil {
		return nil, ErrRange
	}
	if extra != nil {
		// The locker slot and bag anchor are separate namespaces. Use
		// a temporary last anchor only as the stable tie-break for Tidy.
		layout = append(layout, satchel.Item{IID: extra.IID, Tpl: extra.Tpl, Position: satchel.Position{Slot: satchel.Cells}})
	}
	// Verb 18 must also accept any arrangement made by verb 19.
	next, err := d.table.TidyBag(layout)
	if errors.Is(err, satchel.ErrSpace) {
		return nil, ErrSpace
	}
	if err != nil {
		return nil, ErrRange
	}
	return next, nil
}

func (d *DB) tidySatchel(tx *sql.Tx, cid, rev int64, extra *Holding) (int64, error) {
	items, layout, err := carriedItems(tx, cid)
	if err != nil {
		return 0, err
	}
	next, err := d.sortedSatchel(layout, extra)
	if err != nil {
		return 0, err
	}
	if extra != nil {
		items = append(items, *extra)
	}
	return d.saveLayout(tx, cid, items, next, rev, false)
}

func (d *DB) moveSatchel(tx *sql.Tx, cid int64, move ItemMove, state bagState) (int64, error) {
	if move.CharRev != state.charRev || move.BagRev != state.bagRev {
		return 0, ErrRevision
	}
	swap := move.TargetIID != 0 || move.TargetRevision != 0
	if swap && (move.Verb != 1 || move.TargetIID <= 0 || move.TargetRevision <= 0 || move.IID == move.TargetIID) {
		return 0, ErrRevision
	}
	if move.Verb == 18 {
		if move.From != BoxBag || move.To != BoxBag || move.Slot != 0 || move.Target != 0 || move.IID != 0 || move.Revision != 0 {
			return 0, ErrRange
		}
		return d.tidySatchel(tx, cid, state.bagRev, nil)
	}
	if move.IID <= 0 || move.Revision <= 0 {
		return 0, ErrRevision
	}
	switch move.Verb {
	case 1:
		if move.From != BoxBag || move.To != BoxBag || move.Target < 0 || move.Target >= satchel.Cells {
			return 0, ErrRange
		}
	case 2:
		if move.From != BoxBag || move.To != BoxEquip || move.Target < 1 || move.Target > 11 {
			return 0, ErrRange
		}
	case 3:
		if move.From != BoxEquip || move.To != BoxBag || move.Target < satchel.Auto || move.Target >= satchel.Cells {
			return 0, ErrRange
		}
	case 19:
		if move.From != BoxLocker || move.Slot <= 0 || move.To != BoxBag || move.Target != 0 {
			return 0, ErrRange
		}
		return d.claimLockerIn(tx, cid, move.Slot, move.IID, move.Revision, &state)
	default:
		return 0, ErrRange
	}
	if move.From == move.To && move.Slot == move.Target {
		return 0, ErrUnmet
	}
	items, layout, err := carriedItems(tx, cid)
	if err != nil {
		return 0, err
	}
	found, foundTarget := false, false
	var hands handPair
	var source int
	for _, h := range items {
		if h.IID == move.IID && h.Rev == move.Revision && int64(h.Container) == move.From && h.Slot == move.Slot {
			found = true
			source = h.Tpl
		}
		if h.Container == BoxEquip {
			hands.worn(h.Slot, h.Tpl, h.IID)
		}
		if swap && h.IID == move.TargetIID && h.Rev == move.TargetRevision && h.Container == BoxBag && h.Slot == move.Target {
			foundTarget = true
		}
	}
	if !found || swap && !foundTarget {
		return 0, ErrRevision
	}
	removeOff, err := hands.removeOff(move, source)
	if err != nil {
		return 0, err
	}
	var next []satchel.Item
	if swap {
		next, err = d.table.SwapBag(layout, move.IID, move.TargetIID)
	} else {
		next, err = d.table.Move(layout, move.IID, satchel.Position{Worn: move.To == BoxEquip, Slot: move.Target})
		if err == nil && removeOff {
			next, err = hands.stowOff(d.table, next, move.Verb == 3 && move.Target != satchel.Auto)
		}
	}
	if errors.Is(err, satchel.ErrSpace) {
		return 0, ErrSpace
	}
	if err != nil {
		return 0, ErrRange
	}
	return d.saveLayout(tx, cid, items, next, state.bagRev, false)
}

// Keep M0's virtual item receipts for unconverted characters. A transfer
// involving a multi-cell bag must move the whole instance, never equip it.
func (d *DB) transferHolding(tx *sql.Tx, from, to, iid, rev int64) error {
	src, err := d.bagState(tx, from)
	if err != nil {
		return err
	}
	dst, err := d.bagState(tx, to)
	if err != nil {
		return err
	}
	if !src.multi && !dst.multi {
		_, err := tx.Exec("UPDATE holding SET cid=?, rev=? WHERE iid=? AND rev=?", to, rev+1, iid, rev)
		return err
	}
	var tpl, qty, box int
	if err := tx.QueryRow("SELECT tpl,qty,container FROM holding WHERE cid=? AND iid=?", from, iid).Scan(&tpl, &qty, &box); err != nil {
		return err
	}
	if _, ok := d.table.Size(tpl); !ok || from == to || box != BoxBag || qty < 1 || qty > stackCapacity(tpl) {
		return ErrRange
	}
	at, err := d.freeBag(tx, to, tpl, qty)
	if err != nil {
		return err
	}
	res, err := tx.Exec("UPDATE holding SET cid=?,slot=?,rev=rev+1 WHERE cid=? AND iid=? AND rev=? AND container=?",
		to, at, from, iid, rev, BoxBag)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return ErrRevision
	}
	if _, err = bumpBag(tx, from); err != nil {
		return err
	}
	_, err = bumpBag(tx, to)
	return err
}

// Tidy and equipment swaps preserve input order and identity. Only changed
// rows are revised, with a single bag revision for the entire operation.
func (d *DB) saveLayout(tx *sql.Tx, cid int64, items []Holding, next []satchel.Item, rev int64, converted bool) (int64, error) {
	if len(items) != len(next) {
		return 0, ErrRange
	}
	changed := converted
	for i, pos := range next {
		h := items[i]
		if pos.IID != h.IID || pos.Tpl != h.Tpl {
			return 0, ErrRange
		}
		box := BoxBag
		if pos.Worn {
			box = BoxEquip
		}
		if h.Slot == pos.Slot && h.Container == box {
			continue
		}
		bind := h.Bind
		if pos.Worn && BindsOnEquip(h.Tpl, h.Grade) {
			bind = BindStarter
		}
		res, err := tx.Exec(`UPDATE holding SET container=?,slot=?,bind=?,rev=rev+1
			WHERE cid=? AND iid=? AND rev=?`, box, pos.Slot, bind, cid, h.IID, h.Rev)
		if err != nil {
			return 0, err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return 0, ErrRevision
		}
		changed = true
	}
	if changed {
		var err error
		rev, err = bumpBag(tx, cid)
		if err != nil {
			return 0, err
		}
	}
	if err := d.commit(tx); err != nil {
		return 0, err
	}
	return rev, nil
}

// convertSatchel keeps every instance, including equipped items, and only
// changes the layout after the whole legacy bag has been packed successfully.
func (d *DB) convertSatchel(cid int64, m ItemMove) (int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.table == nil || m.From != BoxBag || m.To != BoxBag || m.Slot != 0 || m.Target != 0 || m.IID != 0 || m.Revision != 0 || m.TargetIID != 0 || m.TargetRevision != 0 {
		return 0, ErrRange
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	state, err := d.bagState(tx, cid)
	if err != nil {
		return 0, err
	}
	if !d.multi.Load() {
		if err := tx.QueryRow("SELECT char_rev,bag_rev FROM roster WHERE cid=?", cid).Scan(&state.charRev, &state.bagRev); err != nil {
			return 0, err
		}
	}
	if state.multi || m.CharRev != state.charRev || m.BagRev != state.bagRev {
		return 0, ErrRevision
	}
	items, layout, err := carriedItems(tx, cid)
	if err != nil {
		return 0, err
	}
	next, err := d.table.TidyBag(layout)
	// Automatic PC upgrade only. Move excess stacks intact to the claim
	// locker, preserving instance identity, binding, durability and sockets.
	// The legacy explicit conversion (21) still fails without moving a thing.
	for m.Verb == 23 && errors.Is(err, satchel.ErrSpace) {
		drop := -1
		for i := len(items) - 1; i >= 0; i-- {
			if items[i].Container == BoxBag {
				drop = i
				break
			}
		}
		if drop < 0 {
			return 0, ErrSpace
		}
		h := items[drop]
		state.bagRev, err = bumpBag(tx, cid)
		if err != nil {
			return 0, err
		}
		if state.bagRev > 1<<32-1 {
			return 0, ErrRange
		}
		if _, err = tx.Exec("UPDATE holding SET slot=?,container=?,rev=rev+1 WHERE iid=? AND cid=?", state.bagRev, BoxLocker, h.IID, cid); err != nil {
			return 0, err
		}
		items = append(items[:drop], items[drop+1:]...)
		layout = append(layout[:drop], layout[drop+1:]...)
		next, err = d.table.TidyBag(layout)
	}
	if errors.Is(err, satchel.ErrSpace) {
		return 0, ErrSpace
	}
	if err != nil {
		return 0, ErrRange
	}
	if err := d.enableSatchel(tx, cid); err != nil {
		return 0, err
	}
	// Empty bags or already-valid anchors still change their layout version.
	rev, err := d.saveLayout(tx, cid, items, next, state.bagRev, true)
	if err != nil {
		return 0, err
	}
	d.multi.Store(true)
	return rev, nil
}
