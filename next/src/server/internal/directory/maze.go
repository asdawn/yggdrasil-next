package directory

import "reliquia/server/internal/nxstore"

func (d *Directory) GiveChart(cid int64, site nxstore.DigSite) (int64, error) {
	return d.db.GiveChart(cid, site)
}
func (d *Directory) Dig(aid, cid int64, conn uint64, h nxstore.Holding, r nxstore.DigReward) (int64, bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.controlsRoad(aid, cid, conn) {
		return 0, false, nxstore.ErrMissing
	}
	return d.db.Dig(cid, h, r)
}
func (d *Directory) ExchangeGold(aid, cid int64, conn uint64, iid, rev int64, slot int) (int64, int64, int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.controlsRoad(aid, cid, conn) {
		return 0, 0, 0, nxstore.ErrMissing
	}
	return d.db.ExchangeGold(cid, iid, rev, slot)
}
func (d *Directory) MazeEvents(now int64) ([]nxstore.MazeEvent, error) { return d.db.MazeEvents(now) }
func (d *Directory) AdvanceMaze(id int64, cleared int, now int64) error {
	return d.db.AdvanceMaze(id, cleared, now)
}
func (d *Directory) ExpireMazes(now int64) error { return d.db.ExpireMazes(now) }
