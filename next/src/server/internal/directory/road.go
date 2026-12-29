package directory

import (
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/sim/road"
)

func (d *Directory) LoadRoadOutcome(cid int64) (road.Progress, error) {
	return d.db.LoadRoadOutcome(cid)
}

// A reconnect may replace a live connection. Only the current controller
// may settle or select equipment, even if the old TCP stream is still open.
func (d *Directory) controlsRoad(aid, cid int64, conn uint64) bool {
	p := d.live[aid]
	return p != nil && p.CID == cid && p.Conn == conn && conn != 0
}

func (d *Directory) CommitRoadOutcome(aid, cid int64, conn uint64, occ string, o road.Outcome) (road.Progress, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.controlsRoad(aid, cid, conn) {
		return road.Progress{}, nxstore.ErrMissing
	}
	return d.db.CommitRoadOutcome(occ, cid, o)
}

func (d *Directory) RoadTool(aid, cid int64, conn uint64, action byte) (road.Progress, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.controlsRoad(aid, cid, conn) {
		return road.Progress{}, nxstore.ErrMissing
	}
	switch action {
	case 0, 3:
		return d.db.SetRoadTool(cid, action == 3)
	default:
		return d.db.ChooseRoadTool(cid, action)
	}
}

func (d *Directory) ClaimWellBook(aid, cid int64, conn uint64, tpl int) (int64, bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.controlsRoad(aid, cid, conn) {
		return 0, false, nxstore.ErrMissing
	}
	return d.db.ClaimWellBook(cid, tpl)
}

// Only the world clock supplies this snapshot. No request body is accepted.
func (d *Directory) CommitExpedition(occ string, state road.State) (map[int]road.Progress, error) {
	return d.db.CommitExpedition(occ, state)
}

func (d *Directory) ExpeditionAction(aid, cid int64, conn uint64, action byte, rev int64) (road.Progress, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.controlsRoad(aid, cid, conn) {
		return road.Progress{}, nxstore.ErrMissing
	}
	switch {
	case action >= road.AcceptLetter && action <= road.Unfit:
		return d.db.ChapterAction(cid, action, rev)
	case action <= 8:
		return d.db.EquipRelic(cid, action)
	case action == 9:
		return d.db.ClaimSupplies(cid, rev)
	case action >= 10 && action <= 13:
		return d.db.Discover(cid, action-10)
	}
	return road.Progress{}, nxstore.ErrRange
}
