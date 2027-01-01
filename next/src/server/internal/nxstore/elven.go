package nxstore

import "reliquia/server/internal/dataspec"

type ElvenOrder struct {
	Source, SourceRev, Pattern, Fee int64
	Slot, Output, SourceQty         int
}

// ElvenCraft consumes the selected first stack and then uses the smith's
// selection order. Repeated ingredients are resolved after each removal. A
// replay cannot match the old stack revision. All changes commit together.
func (d *DB) ElvenCraft(cid int64, op ElvenOrder) (int64, error) {
	if op.Source <= 0 || op.SourceRev <= 0 || op.Slot < 0 || op.Slot >= 80 {
		return 0, ErrRange
	}
	inputs, ok := dataspec.ElvenFormula(op.Pattern, op.Output, op.Fee)
	if !ok {
		return 0, ErrUnmet
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	first, bind, err := chosenMaterial(tx, cid, op.Slot, op.Source, op.SourceRev, op.SourceQty)
	if err != nil {
		return 0, err
	}
	if len(inputs) == 0 || inputs[0] != first {
		return 0, ErrRevision
	}
	if err = takeOne(tx, cid, op.Source); err != nil {
		return 0, err
	}
	for _, tpl := range inputs[1:] {
		iid, bound, err := autoMaterial(tx, cid, tpl)
		if err != nil {
			return 0, err
		}
		if bound != 0 {
			bind = BindStarter
		}
		if err = takeOne(tx, cid, iid); err != nil {
			return 0, err
		}
	}
	result, err := tx.Exec("UPDATE wallet SET coin=coin-?,rev=rev+1 WHERE cid=? AND coin>=?", op.Fee, cid, op.Fee)
	if err != nil {
		return 0, err
	}
	if n, err := result.RowsAffected(); err != nil {
		return 0, err
	} else if n != 1 {
		return 0, ErrBalance
	}
	bag, err := d.giveIn(tx, cid, op.Output, bind)
	if err != nil {
		return 0, err
	}
	if err = d.commit(tx); err != nil {
		return 0, err
	}
	return bag, nil
}
