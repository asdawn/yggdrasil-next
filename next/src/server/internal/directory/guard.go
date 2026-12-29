package directory

import "reliquia/server/internal/nxstore"

func (d *Directory) QuoteGuard(aid, cid int64, conn uint64, recipe int64) (nxstore.GuardQuote, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.controlsRoad(aid, cid, conn) {
		return nxstore.GuardQuote{}, nxstore.ErrOwner
	}
	return d.db.QuoteGuard(cid, recipe)
}

func (d *Directory) ForgeGuard(aid, cid int64, conn uint64, quote nxstore.GuardQuote, until int64) (int64, int64, int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.controlsRoad(aid, cid, conn) {
		return 0, 0, 0, nxstore.ErrOwner
	}
	return d.db.ForgeGuard(cid, quote, until)
}
