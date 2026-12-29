package gate

import (
	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

// Gems are an independent bonus roll on XP-bearing kills. Do not displace
// the region, equipment, potion or inscription rolls.
func gemRewards(level int, elite, firstGem bool, roll func(string) int) []night.Grant {
	if firstGem {
		return []night.Grant{{Tpl: nxstore.GemLife}}
	}
	chance := 200
	if elite {
		chance = 2000
	}
	if roll("gem.drop") >= chance {
		return nil
	}
	tpl := nxstore.GemLife
	kind := roll("gem.type")
	switch {
	case level >= 40 && kind < 1500:
		tpl = nxstore.GemHarmony
	case level >= 10 && kind < 4000:
		tpl = nxstore.GemSoul
	}
	return []night.Grant{{Tpl: tpl}}
}

func (n *nxConn) applyGem(r itemRequest) bool {
	if n.roadID != 0 || n.act.hp <= 0 || r.srcBox != nxstore.BoxBag {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeRange, 0, 0))
		return false
	}
	bag, err := n.s.dir.ApplyGem(n.aid, n.act.cid, n.conn, nxstore.GemUpgrade{
		Source: r.iid, SourceRev: r.revision, Slot: int(r.srcSlot), SourceQty: int(r.qty),
		Target: r.q16, TargetRev: r.q22, Box: r.dstBox, TargetSlot: int(r.dstSlot),
	})
	if err != nil {
		n.write(wire.MsgReject, rejectBody(0, nil, shopCode(err), 0, 0))
		return false
	}
	n.act.bagRev = bag
	n.writeSnapshot()
	return r.dstBox == nxstore.BoxEquip
}
