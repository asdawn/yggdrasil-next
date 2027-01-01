package nxstore

import (
	"database/sql"
	"errors"
	"time"

	"reliquia/server/internal/next/progress"
)

const (
	ReassignDew = 2000050
	DewPrice    = 50000
)

// ReassignQuote is private to an active connection. Keep the historical
// vector, level and revisions from one database snapshot together with
// the exact bound stack. A zero count still allows a read-only preview.
type ReassignQuote struct {
	Before, Target    progress.Axes
	CharRev, BagRev   int64
	Level, Have       int
	cid, iid, itemRev int64
}

func planReassignment(tx *sql.Tx, cid int64, target progress.Axes) (ReassignQuote, error) {
	q := ReassignQuote{cid: cid, Target: target}
	err := tx.QueryRow(`SELECT str_n,agi_n,vit_n,spi_n,level,char_rev,bag_rev FROM roster WHERE cid=?`, cid).
		Scan(&q.Before[0], &q.Before[1], &q.Before[2], &q.Before[3], &q.Level, &q.CharRev, &q.BagRev)
	if errors.Is(err, sql.ErrNoRows) {
		return q, ErrMissing
	}
	if err != nil {
		return q, err
	}
	if !progress.CanReassign(q.Before, q.Target) {
		return q, ErrUnmet
	}
	err = tx.QueryRow(`SELECT iid,rev,sum(qty) OVER () FROM holding
		WHERE cid=? AND tpl=? AND container=? AND bind=? AND slot BETWEEN 0 AND 79
		AND qty BETWEEN 1 AND ? AND `+plainVaultStack+` ORDER BY slot LIMIT 1`,
		cid, ReassignDew, BoxBag, BindStarter, shopStack).Scan(&q.iid, &q.itemRev, &q.Have)
	if errors.Is(err, sql.ErrNoRows) {
		return q, nil
	}
	return q, err
}

func (d *DB) QuoteReassignment(cid int64, target progress.Axes) (ReassignQuote, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.sql.Begin()
	if err != nil {
		return ReassignQuote{}, err
	}
	defer tx.Rollback()
	return planReassignment(tx, cid, target)
}

// CommitReassignment cannot double as an allocation, heal, or upgrade.
// The fee is the bound item already bought, never a second wallet charge.
func (d *DB) CommitReassignment(cid int64, quote ReassignQuote, hp int, untilMS int64) (int64, error) {
	if cid != quote.cid {
		return 0, ErrOwner
	}
	if hp <= 0 || quote.Have <= 0 {
		return 0, ErrUnmet
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	curr, err := planReassignment(tx, cid, quote.Target)
	if time.Now().UnixMilli() >= untilMS {
		return 0, ErrQuoteExpired
	}
	if curr.CharRev != quote.CharRev || curr.BagRev != quote.BagRev || curr.Before != quote.Before {
		return 0, ErrRevision
	}
	if err != nil {
		return 0, err
	}
	if curr != quote {
		return 0, ErrRevision
	}
	if err = takeOne(tx, cid, curr.iid); err != nil {
		return 0, err
	}
	res, err := tx.Exec(`UPDATE roster SET str_n=?,agi_n=?,vit_n=?,spi_n=?,hp=?,char_rev=char_rev+1
		WHERE cid=? AND char_rev=? AND bag_rev=?`, curr.Target[0], curr.Target[1], curr.Target[2], curr.Target[3], hp, cid, curr.CharRev, curr.BagRev)
	if err != nil {
		return 0, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return 0, err
	} else if n != 1 {
		return 0, ErrRevision
	}
	if _, err = tx.Exec(`UPDATE account SET roster_rev=roster_rev+1 WHERE aid=(SELECT aid FROM roster WHERE cid=?)`, cid); err != nil {
		return 0, err
	}
	bag, err := bumpBag(tx, cid)
	if err != nil {
		return 0, err
	}
	if err = d.commit(tx); err != nil {
		return 0, err
	}
	return bag, nil
}
