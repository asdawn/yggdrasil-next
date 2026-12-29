package directory

import (
	"reliquia/server/internal/next/satchel"
	"reliquia/server/internal/nxstore"
)

// A pile is a private share that the player picks up manually. It requires
// the live seat even though the recipient of an automatic party share does not.
func (d *Directory) PickCoin(aid, cid int64, conn uint64, amount int64) (int64, int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.controlsRoad(aid, cid, conn) {
		return 0, 0, nxstore.ErrOwner
	}
	return d.db.GrantCoin(cid, amount)
}

func (d *Directory) PickDrop(aid, cid int64, conn uint64, drop nxstore.FieldDrop) (int64, bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.controlsRoad(aid, cid, conn) {
		return 0, false, nxstore.ErrOwner
	}
	return d.db.PickDrop(cid, drop)
}

func (d *Directory) FitsAfterTidy(cid int64, size satchel.Size) bool {
	return d.db.FitsAfterTidy(cid, size)
}

func (d *Directory) LockerItems(cid int64) ([]nxstore.Holding, int, error) {
	return d.db.LockerItems(cid)
}

func (d *Directory) ClaimLocker(aid, cid int64, conn uint64, slot int, iid, rev int64) (int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.controlsRoad(aid, cid, conn) {
		return 0, nxstore.ErrOwner
	}
	return d.db.ClaimLocker(cid, slot, iid, rev)
}
