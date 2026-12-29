package directory

import "reliquia/server/internal/nxstore"

// Only live attackers who are still in the sanctuary share its blessing.
func (d *Directory) BlessNoa(cid int64, scene uint32, place string, helpers map[int64]bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	controlled := false
	ids := []int64{cid}
	for _, other := range d.live {
		if other.Conn == 0 || other.MapKey != place {
			continue
		}
		if other.CID == cid {
			controlled = other.Scene == scene
		} else if helpers[other.CID] {
			ids = append(ids, other.CID)
		}
	}
	if !controlled {
		return nxstore.ErrMissing
	}
	return d.db.BlessNoa(ids)
}

func (d *Directory) ChooseJobless(aid, cid int64, conn uint64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.controlsRoad(aid, cid, conn) {
		return nxstore.ErrMissing
	}
	return d.db.ChooseJobless(cid)
}
