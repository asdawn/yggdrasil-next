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
	var tier int
	if err = tx.QueryRow("SELECT coin,rev FROM wallet WHERE cid=?", cid).Scan(&balance, &rev); err != nil {
		return err
	}
	if err = tx.QueryRow("SELECT bag_rev,fairy_tier FROM roster WHERE cid=?", cid).Scan(&bag, &tier); err != nil {
		return err
	}
	if o.Wallet != rev || o.Bag != bag {
		return ErrRevision
	}
	if o.Price < 0 || balance < o.Price {
		return ErrBalance
	}
	if o.Bless > 0 {
		if o.Bless < 10 || o.Bless > 200 || o.Bless/10 <= tier {
			return ErrUnmet
		}
		items, e := readItems(tx, "cid=? AND container=?", cid, BoxEquip)
		if e != nil {
			return e
		}
		changed := false
		for _, h := range items {
			if h.Dur <= 0 || h.Blessing >= o.Bless || (gemGearSlot(h.Tpl) == 0 && h.Slot != 2 && !FieldAccessory(h)) {
				continue
			}
			if h.Tpl%1000 > o.Bless && h.Tpl < 1090000 {
				continue
			}
			if _, err = tx.Exec("UPDATE holding SET blessing=?,rev=rev+1 WHERE cid=? AND iid=?", o.Bless, cid, h.IID); err != nil {
				return err
			}
			changed = true
		}
		if !changed {
			return ErrUnmet
		}
		if _, err = tx.Exec("UPDATE roster SET fairy_tier=? WHERE cid=?", o.Bless/10, cid); err != nil {
			return err
		}
	} else {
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
