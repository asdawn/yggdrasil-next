package directory

import "reliquia/server/internal/nxstore"

func (d *Directory) ElvenCraft(aid, cid int64, conn uint64, op nxstore.ElvenOrder) (int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.controlsRoad(aid, cid, conn) {
		return 0, nxstore.ErrOwner
	}
	return d.db.ElvenCraft(cid, op)
}
