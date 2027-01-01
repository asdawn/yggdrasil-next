package nxstore

// Prices, quantities and item identities are constructed by the gate.
type CityOrder struct {
	Tpl, Grade, Plus, Input, Book, Bless int
	Price, Wallet, Bag                   int64
}

func (d *DB) CityTrade(cid int64, o CityOrder) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var balance, rev, bag int64

	if err = tx.QueryRow("SELECT coin,rev FROM wallet WHERE cid=?", cid).Scan(&balance, &rev); err != nil {
		return err
	}
	if err = tx.QueryRow("SELECT bag_rev FROM roster WHERE cid=?", cid).Scan(&bag); err != nil {
		return err
	}
	if o.Wallet != rev || o.Bag != bag {
		return ErrRevision
	}
	if o.Price < 0 || balance < o.Price {
		return ErrBalance
	}
	if o.Bless != 0 {
		return ErrUnmet
	}
	{
		if o.Price == 0 || o.Tpl <= 0 {
			return ErrRange
		}
		bind := 0
		if o.Input > 0 {
			if !SocketStone(o.Input) || o.Input%10 >= 5 || o.Tpl != o.Input+1 {
				return ErrRange
			}
			for i := 0; i < 3; i++ {
				id, b, e := autoMaterial(tx, cid, o.Input)
				if e != nil {
					return e
				}
				bind = max(bind, b)
				if e = takeOne(tx, cid, id); e != nil {
					return e
				}
			}
		}
		if o.Book > 0 {
			if o.Book < 2 || o.Book > 4 || o.Tpl != 2200030+o.Book {
				return ErrUnmet
			}
			var kit int
			if err = tx.QueryRow("SELECT kit FROM roster WHERE cid=?", cid).Scan(&kit); err != nil {
				return err
			}
			mask := []int{0, 0, 3, 4, 8}[o.Book]
			if kit&mask != 0 {
				return ErrUnmet
			}
			bit := mask
			if bit == 3 {
				bit = 1
			}
			if _, err = tx.Exec("UPDATE roster SET kit=kit|? WHERE cid=?", bit, cid); err != nil {
				return err
			}
			bind = BindStarter
		}
		if err = d.placeDropIn(tx, cid, o.Tpl, bind, o.Grade, o.Plus, false); err != nil {
			return err
		}
		if _, err = tx.Exec("UPDATE wallet SET coin=coin-?,rev=rev+1 WHERE cid=?", o.Price, cid); err != nil {
			return err
		}
	}
	if _, err = bumpBag(tx, cid); err != nil {
		return err
	}
	return d.commit(tx)
}
