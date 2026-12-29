package directory

import (
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
)

func (d *Directory) QuoteReassignment(aid, cid int64, conn uint64, target progress.Axes) (nxstore.ReassignQuote, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.controlsRoad(aid, cid, conn) {
		return nxstore.ReassignQuote{}, nxstore.ErrOwner
	}
	return d.db.QuoteReassignment(cid, target)
}

func (d *Directory) CommitReassignment(aid, cid int64, conn uint64, quote nxstore.ReassignQuote, hp int, untilMS int64) (int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.controlsRoad(aid, cid, conn) {
		return 0, nxstore.ErrOwner
	}
	return d.db.CommitReassignment(cid, quote, hp, untilMS)
}
