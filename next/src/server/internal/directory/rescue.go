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
