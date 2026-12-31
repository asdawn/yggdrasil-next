package directory

import "reliquia/server/internal/nxstore"

func (d *Directory) LoadRescue() (nxstore.RescueRound, error) {
	return d.db.LoadRescue()
}
func (d *Directory) SaveRescue(r nxstore.RescueRound) error {
	return d.db.SaveRescue(r)
}
func (d *Directory) DeliverRescue(cid int64) (int, int64, error) {
	return d.db.DeliverRescue(cid)
}

func (d *Directory) RescueOffers(cid, started int64) ([3]nxstore.RescueOffer, error) {
	return d.db.RescueOffers(cid, started)
}

func (d *Directory) ClaimRescue(aid, cid int64, conn uint64, started int64, city, job, level int) (int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.controlsRoad(aid, cid, conn) {
		return 0, nxstore.ErrOwner
	}
	return d.db.ClaimRescue(cid, started, city, job, level)
}
