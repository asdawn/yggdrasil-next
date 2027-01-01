package nxstore

import "math"

// A direct sale always consumes complete stacks. The quoted sum is an
// optimistic check on the displayed prices, never a source of credit.
type SaleLine struct {
	IID, Rev int64
	Qty      int
}

func (d *DB) SellBatch(cid, walletRev, expected int64, lines []SaleLine, price func(Holding) int) (int64, int64, int64, error) {
	if len(lines) == 0 || len(lines) > 48 || expected <= 0 || price == nil {
		return 0, 0, 0, ErrRange
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, 0, 0, err
	}
	defer tx.Rollback()
	items, err := readItems(tx, "cid=? AND container IN (1,3)", cid)
	if err != nil {
		return 0, 0, 0, err
	}
	owned := make(map[int64]Holding, len(items))
	for _, h := range items {
		owned[h.IID] = h
	}
	var total int64
	for _, line := range lines {
		h, ok := owned[line.IID]
		if !ok || (len(lines) > 1 && h.Container != BoxLocker) {
			return 0, 0, 0, ErrMissing
		}
		delete(owned, line.IID)
		if h.Bind != 0 {
			return 0, 0, 0, ErrBound
		}
		if h.Rev != line.Rev || h.Qty != line.Qty {
			return 0, 0, 0, ErrRevision
		}
		unit := int64(price(h))
		if h.Qty < 1 || unit <= 0 || int64(h.Qty) > (math.MaxInt64-total)/unit {
			return 0, 0, 0, ErrRange
		}
		total += unit * int64(h.Qty)
	}
	if total != expected {
		return 0, 0, 0, ErrRevision
	}
	var coin, rev int64
	if err = tx.QueryRow("SELECT coin,rev FROM wallet WHERE cid=?", cid).Scan(&coin, &rev); err != nil {
		return 0, 0, 0, err
	}
	if rev != walletRev || coin > math.MaxInt64-total {
		return 0, 0, 0, ErrRevision
	}
	res, err := tx.Exec("UPDATE wallet SET coin=?,rev=rev+1 WHERE cid=? AND rev=?", coin+total, cid, rev)
	if err != nil {
		return 0, 0, 0, err
	}
	if count, e := res.RowsAffected(); e != nil || count != 1 {
		return 0, 0, 0, ErrRevision
	}
	for _, line := range lines {
		res, err = tx.Exec("DELETE FROM holding WHERE cid=? AND iid=? AND rev=? AND qty=? AND bind=0 AND container IN (1,3)", cid, line.IID, line.Rev, line.Qty)
		if err != nil {
			return 0, 0, 0, err
		}
		if count, e := res.RowsAffected(); e != nil || count != 1 {
			return 0, 0, 0, ErrRevision
		}
	}
	bag, err := bumpBag(tx, cid)
	if err != nil {
		return 0, 0, 0, err
	}
	if err = d.commit(tx); err != nil {
		return 0, 0, 0, err
	}
	return coin + total, rev + 1, bag, nil
}
