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
		// RETURNING does not promise row order. Restore the requested party
		// order before merging balances across successive kills.
		var paid [4]PartyWallet
		if err := payShare(tx, share, &paid); err != nil {
			return nil, err
		}
		for index, cid := range share.Members {
			w := paid[index]
			if w.CID == 0 {
				continue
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

// payShare updates every eligible wallet for one kill in a single SQL
// round trip. The prevalidated member list is unique and contains 1-4 IDs.
// Missing and capped wallets stay untouched. Never merge separate kills:
// whether a later share fits depends on the previous balance.
func payShare(tx *sql.Tx, share PartyShare, paid *[4]PartyWallet) error {
	const update = "UPDATE wallet SET coin=coin+?,rev=rev+1 WHERE coin<=? AND cid "
	const result = " RETURNING cid,coin,rev"
	queries := [...]string{
		update + "=?" + result,
		update + "IN (?,?)" + result,
		update + "IN (?,?,?)" + result,
		update + "IN (?,?,?,?)" + result,
	}
	n := len(share.Members)
	args := [6]any{share.Amount, int64(1<<62) - share.Amount}
	for i, cid := range share.Members {
		args[i+2] = cid
	}
	rows, err := tx.Query(queries[n-1], args[:2+n]...)
	if err != nil {
		return err
	}
	defer rows.Close()
	var w PartyWallet
	for rows.Next() {
		if err := rows.Scan(&w.CID, &w.Coins, &w.Rev); err != nil {
			return err
		}
		i := slices.Index(share.Members, w.CID)
		if i < 0 || paid[i].CID != 0 {
			return ErrOwner
		}
		paid[i] = w
	}
	return rows.Err()
}
