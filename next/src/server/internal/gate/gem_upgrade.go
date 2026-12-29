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

// onItem has already verified the scene and the source descriptor.
func (n *nxConn) applyGem(body []byte, box int64, slot uint32, iid, revision int64) bool {
	if n.roadID != 0 || n.act.hp <= 0 || box != nxstore.BoxBag {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeRange, 0, 0))
		return false
	}
	fs, err := wire.Parse(body)
	m := wire.FieldMap(fs)
	target, okID := qOf(m, 16)
	targetRev, okRev := qOf(m, 22)
	dstBox, okBox := qOf(m, 19)
	dstSlot, okSlot := wire.U32(m[21])
	if err != nil || !okID || !okRev || !okBox || !okSlot {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeFormat, 0, 0))
		return false
	}
	bag, err := n.s.dir.ApplyGem(n.aid, n.act.cid, n.conn, nxstore.GemUpgrade{
		Source: iid, SourceRev: revision, Slot: int(slot),
		Target: target, TargetRev: targetRev, Box: dstBox, TargetSlot: int(dstSlot),
	})
	if err != nil {
		n.write(wire.MsgReject, rejectBody(0, nil, shopCode(err), 0, 0))
		return false
	}
	n.act.bagRev = bag
	n.writeSnapshot()
	return dstBox == nxstore.BoxEquip
}
