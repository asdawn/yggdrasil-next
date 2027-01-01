package gate

import (
	"encoding/binary"
	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func resaleUnit(h nxstore.Holding) int {
	if h.Bind != 0 || h.Qty < 1 || (h.Container != nxstore.BoxBag && h.Container != nxstore.BoxLocker) {
		return 0
	}
	if h.Tpl == nxstore.TownScroll {
		return nxstore.ScrollPrice / 4
	}
	if p, ok := potionPrice(int64(h.Tpl)); ok {
		return p / 4
	}
	if _, lv, gear := weaponInfo(h.Tpl); gear {
		return 50 + 20*lv
	}
	// Both containers use the same prices. Never change the stored container.
	h.Container = nxstore.BoxBag
	p, _ := merchantResale(h)
	return p
}

// Little endian: scene, wallet revision, total, then 1..48 (id,rev,count).
func (n *nxConn) onDirectSale(body []byte) {
	n.mu.Lock()
	defer n.mu.Unlock()
	a := n.act
	reject := func(code int) { n.write(wire.MsgReject, rejectBody(0, nil, code, 0, 0)) }
	if a == nil || n.offered&contract.BitItems == 0 {
		reject(contract.CodeClosed)
		return
	}
	if len(body) < 40 || len(body) > 980 || len(body)%20 != 0 {
		reject(contract.CodeFormat)
		return
	}
	le := binary.LittleEndian
	if le.Uint32(body) != uint32(a.scene) {
		reject(contract.CodeScene)
		return
	}
	if n.roadID != 0 || a.hp <= 0 || a.layer != 0 || !dataspec.Town(a.mapKey) ||
		(!n.s.nearSite(a.x, a.y, a.mapKey+".potion") && !n.s.nearSite(a.x, a.y, a.mapKey+".smith")) {
		reject(contract.CodeRange)
		return
	}
	lines := make([]nxstore.SaleLine, 0, len(body)/20-1)
	for b := body[20:]; len(b) > 0; b = b[20:] {
		lines = append(lines, nxstore.SaleLine{IID: int64(le.Uint64(b)), Rev: int64(le.Uint64(b[8:])), Qty: int(le.Uint32(b[16:]))})
	}
	coin, rev, bag, err := n.s.dir.SellBatch(n.aid, a.cid, n.conn, int64(le.Uint64(body[4:])), int64(le.Uint64(body[12:])), lines, resaleUnit)
	if n.shopDone(err, coin, rev, bag) {
		a.quoteUntil = 0
		n.writeSnapshot()
	}
}
