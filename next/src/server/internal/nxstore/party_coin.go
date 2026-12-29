package nxstore

import (
	"database/sql"
	"slices"
)

// PartyWallet is the balance after one automatic party award.
type PartyWallet struct {
	CID, Coins, Rev int64
}

// PartyShare holds one kill's eligible teammates and the amount per player.
// The killer's private pile and remainder are separate.
type PartyShare struct {
	Members []int64
	Amount  int64
}

func (d *DB) GrantPartyCoin(members []int64, delta int64) ([]PartyWallet, error) {
	return d.GrantPartyCoinBatch([]PartyShare{{Members: members, Amount: delta}})
}

// GrantPartyCoinBatch commits the teammate shares from one damage segment.
// Preserve kill order: an earlier award can fit even if the next one cannot,
// and a later smaller one can still fit. Only successful awards advance rev.
func (d *DB) GrantPartyCoinBatch(shares []PartyShare) ([]PartyWallet, error) {
	if len(shares) == 0 {
		return nil, ErrRange
	}
	for _, share := range shares {
		if share.Amount <= 0 || len(share.Members) == 0 || len(share.Members) > 4 {
			return nil, ErrRange
		}
		for i, cid := range share.Members {
			if cid <= 0 || slices.Contains(share.Members[:i], cid) {
				return nil, ErrRange
			}
		}
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	wallets := make([]PartyWallet, 0, len(shares[0].Members))
	for _, share := range shares {
		for _, cid := range share.Members {
			w := PartyWallet{CID: cid}
			err = tx.QueryRow(`UPDATE wallet SET coin=coin+?,rev=rev+1
                WHERE cid=? AND coin<=? RETURNING coin,rev`, share.Amount, cid, int64(1<<62)-share.Amount).Scan(&w.Coins, &w.Rev)
			if err == sql.ErrNoRows {
				continue
			}
			if err != nil {
				return nil, err
			}
			if i := slices.IndexFunc(wallets, func(v PartyWallet) bool { return v.CID == cid }); i >= 0 {
				wallets[i] = w
			} else {
				wallets = append(wallets, w)
			}
		}
	}
	if len(wallets) == 0 {
		return nil, nil
	}
	if err = d.commit(tx); err != nil {
		return nil, err
	}
	return wallets, nil
}
