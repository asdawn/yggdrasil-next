package directory

import "reliquia/server/internal/nxstore"

func (d *Directory) BeginTower(aid, cid int64, conn uint64, resume bool) (nxstore.TowerEntry, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.controlsRoad(aid, cid, conn) {
		return nxstore.TowerEntry{}, nxstore.ErrOwner
	}
	return d.db.BeginTower(cid, resume)
}

func (d *Directory) ClearTower(aid, cid int64, conn uint64, entry nxstore.TowerEntry) (nxstore.TowerClear, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.controlsRoad(aid, cid, conn) {
		return nxstore.TowerClear{}, nxstore.ErrOwner
	}
	return d.db.ClearTower(cid, entry)
}
