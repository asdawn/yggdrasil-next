package nxstore

// RideCoach commits the quoted wallet revision and landing together.
func (d *DB) RideCoach(cid, rev, price int64, p FieldPlace) error {
	if price <= 0 || p.HP <= 0 || p.Layer != 0 {
		return ErrRange
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sql == nil {
		return ErrMissing
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var coin, version int64
	if err = tx.QueryRow("SELECT coin,rev FROM wallet WHERE cid=?", cid).Scan(&coin, &version); err != nil {
		return err
	}
	if version != rev {
		return ErrRevision
	}
	if coin < price {
		return ErrBalance
	}
	if _, err = tx.Exec("UPDATE wallet SET coin=coin-?,rev=rev+1 WHERE cid=?", price, cid); err != nil {
		return err
	}
	if err = saveLayer(tx, cid, p.MapKey, p.X, p.Y, p.Board, p.HP, 0); err != nil {
		return err
	}
	return d.commit(tx)
}
