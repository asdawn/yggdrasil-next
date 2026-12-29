package nxstore

import (
	"context"
	"database/sql"
	"errors"
	"slices"

	"reliquia/server/internal/next/satchel"
)

// SatchelPreview is a point-in-time proposal, never a write authorization.
// Items preserve every instance and field except for candidate bag anchors.
type SatchelPreview struct {
	BagRev int64
	Items  []Holding
	cid    int64
	table  satchel.Catalog
}

// FitsAfterTidy checks the actual verb 18 layout without the ground item.
// Including the item in the sort would instead preview a locker claim (19).
// The caller rate-limits this extra read to one hint per character.
func (d *DB) FitsAfterTidy(cid int64, size satchel.Size) bool {
	if !d.multi.Load() || size.W*size.H <= 1 {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sql == nil || d.table == nil {
		return false
	}
	tx, err := d.sql.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return false
	}
	defer tx.Rollback()
	state, err := d.bagState(tx, cid)
	if err != nil || !state.multi {
		return false
	}
	_, layout, err := carriedItems(tx, cid)
	if err != nil {
		return false
	}
	grid, err := d.table.Inspect(layout)
	if err != nil || grid.First(size) != satchel.Auto {
		return false
	}
	sorted, err := d.table.TidyBag(layout)
	if err != nil {
		return false
	}
	grid, err = d.table.Inspect(sorted)
	return err == nil && grid.First(size) != satchel.Auto
}

// PreviewSatchel reads the roster and all carried items in one snapshot.
// It does not activate a new layout, bump revisions or move overflow to storage.
func (d *DB) PreviewSatchel(cid int64, table satchel.Catalog) (SatchelPreview, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sql == nil {
		return SatchelPreview{}, ErrMissing
	}
	tx, err := d.sql.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return SatchelPreview{}, err
	}
	defer tx.Rollback()
	return previewSatchel(tx, cid, table)
}

func previewSatchel(tx *sql.Tx, cid int64, table satchel.Catalog) (SatchelPreview, error) {
	var rev int64
	err := tx.QueryRow("SELECT bag_rev FROM roster WHERE cid=?", cid).Scan(&rev)
	if errors.Is(err, sql.ErrNoRows) {
		return SatchelPreview{}, ErrMissing
	}
	if err != nil {
		return SatchelPreview{}, err
	}
	items, layout, err := carriedItems(tx, cid)
	if err != nil {
		return SatchelPreview{}, err
	}
	sorted, err := table.Tidy(layout)
	if errors.Is(err, satchel.ErrSpace) {
		return SatchelPreview{}, ErrSpace
	}
	if err != nil {
		return SatchelPreview{}, ErrRange
	}
	for i, it := range sorted {
		items[i].Slot = it.Slot
	}
	return SatchelPreview{BagRev: rev, Items: items, cid: cid, table: table}, nil
}

// PlanDrops returns the anchor of each delivery, including merges into an
// earlier stack in the same batch. Lack of space rejects the entire proposal.
func (p SatchelPreview) PlanDrops(drops ...FieldDrop) ([]int, error) {
	return p.plan(slices.Clone(p.Items), drops, true)
}

// PlanForge uses the smith's existing server-side quote and exact instance
// choices. A partially consumed stack still occupies its rectangle.
func (p SatchelPreview) PlanForge(q GuardQuote) ([]int, error) {
	if p.cid != q.cid || p.BagRev != q.bagRev {
		return nil, ErrRevision
	}
	items := slices.Clone(p.Items)
	for _, in := range q.inputs {
		if in.id == 0 {
			continue
		}
		i := slices.IndexFunc(items, func(h Holding) bool { return h.IID == in.id })
		if i < 0 || items[i].Container != BoxBag || items[i].Rev != in.revision || in.take <= 0 || in.take > items[i].Qty {
			return nil, ErrRevision
		}
		items[i].Qty -= in.take
	}
	drops := []FieldDrop{{Tpl: q.Tpl, Bind: q.Bind, Grade: int(q.Grade)}}
	if q.Second != 0 {
		drops = append(drops, FieldDrop{Tpl: q.Second, Bind: q.Bind})
	}
	return p.plan(items, drops, false)
}

func (p SatchelPreview) plan(items []Holding, drops []FieldDrop, fromField bool) ([]int, error) {
	var grid satchel.Grid
	for _, h := range items {
		if h.Container == BoxBag && h.Qty > 0 {
			size, ok := p.table.Size(h.Tpl)
			if !ok || !grid.Place(size, h.Slot) {
				return nil, ErrRange
			}
		}
	}
	anchors := make([]int, 0, len(drops))
	for _, drop := range drops {
		size, known := p.table.Size(drop.Tpl)
		if !known || !drop.valid() {
			return nil, ErrRange
		}
		if i := mergeTarget(items, drop, fromField); i >= 0 {
			items[i].Qty++
			anchors = append(anchors, items[i].Slot)
			continue
		}
		at := grid.First(size)
		if !grid.Place(size, at) {
			return nil, ErrSpace
		}
		items = append(items, Holding{Tpl: drop.Tpl, Container: BoxBag, Slot: at, Qty: 1, Bind: drop.Bind,
			Grade: drop.Grade, Plus: drop.Plus, Site: drop.Site})
		anchors = append(anchors, at)
	}
	return anchors, nil
}

// Match openStackSQL and plainVaultStack, choosing the smallest bag anchor.
func mergeTarget(items []Holding, drop FieldDrop, fromField bool) int {
	limit := deliveryLimit(drop.Tpl, drop.Bind, fromField)
	if limit <= 1 || drop.Grade != 0 || drop.Plus != 0 {
		return -1
	}
	best := -1
	for i, h := range items {
		if h.Container == BoxBag && h.Tpl == drop.Tpl && h.Bind == drop.Bind && h.Qty > 0 && h.Qty < limit &&
			h.Grade == 0 && h.Plus == 0 && h.Rune1 == 0 && h.Rune2 == 0 && h.Dur == 0 && h.MaxDur == 0 &&
			h.Site == (DigSite{}) && (best < 0 || h.Slot < items[best].Slot) {
			best = i
		}
	}
	return best
}
