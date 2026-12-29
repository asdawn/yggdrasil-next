package gate

import (
	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

// Only the first charm in bag-slot order is active. Never persist a
// transient bonus on the character or count items in either vault.
func (r *inscription) applyCharm(holds []nxstore.Holding) {
	slot, tpl := 48, 0
	for _, h := range holds {
		if h.Container == nxstore.BoxBag && h.Slot >= 0 && h.Slot < slot && h.Tpl >= dataspec.FirstCharm && h.Tpl <= dataspec.LastCharm && h.Qty > 0 {
			slot, tpl = h.Slot, h.Tpl
		}
	}
	stat, v := dataspec.ElvenCharm(tpl)
	switch stat {
	case "hp":
		r.life += v
	case "armor":
		r.armour += v
	case "haste_bp":
		r.haste += v
	case "resist_bp":
		r.resist += v
	case "skill":
		r.skill += v
	case "luck":
		r.luck += v
	}
}

func (n *nxConn) elvenCraft(r itemRequest) {
	a := n.act
	if r.verb != 15 || r.srcBox != nxstore.BoxBag || r.dstBox != nxstore.BoxBag || a == nil || n.roadID != 0 || a.hp <= 0 || a.layer != 0 || a.mapKey != "sylvan" || cheb(a.x, a.y, 27, 35) > 2 || n.s.pack == nil {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeRange, 0, 0))
		return
	}
	op := nxstore.ElvenOrder{Source: r.iid, SourceRev: r.revision, Slot: int(r.srcSlot), SourceQty: int(r.qty),
		Pattern: r.q16, Output: int(r.dstSlot), Fee: r.q22}
	bag, err := n.s.dir.ElvenCraft(n.aid, a.cid, n.conn, op)
	if err != nil {
		n.write(wire.MsgReject, rejectBody(0, nil, shopCode(err), 0, 0))
		return
	}
	a.bagRev = bag
	if coin, rev, err := n.s.dir.Wallet(a.cid); err == nil {
		a.coins, a.walletRev = coin, rev
	}
	n.writeSnapshot()
}
