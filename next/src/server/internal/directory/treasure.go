package directory

import "reliquia/server/internal/nxstore"

func (d *Directory) LoadTreasure(cid int64) (nxstore.Treasure, error) {
	return d.db.LoadTreasure(cid)
}

func (d *Directory) ApplyTreasure(aid, cid int64, conn uint64, rev uint32, action, city byte, sites nxstore.ChartSites) (nxstore.Treasure, int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.controlsRoad(aid, cid, conn) {
		return nxstore.Treasure{}, 0, nxstore.ErrMissing
	}
	return d.db.ApplyTreasure(cid, rev, action, city, sites)
}
