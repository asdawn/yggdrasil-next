package gate

import (
	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/wire"
)

const (
	starterSuppliesVerb    = 16
	starterSuppliesService = 32 // SCENE.45
)

func (n *nxConn) starterSupplyGate(a *actor) int {
	const need = contract.BitCombat | contract.BitItems | contract.BitFieldUI
	if n.offered&need != need {
		return contract.CodeClosed
	}
	if !dataspec.Town(a.mapKey) || a.hp <= 0 || a.layer != 0 || a.maze.ID != 0 || a.climb != nil || n.roadID != 0 {
		return contract.CodeRange
	}
	return 0
}

func (n *nxConn) claimStarterSupplies(seq uint32) {
	a := n.act
	if code := n.starterSupplyGate(a); code != 0 {
		n.write(wire.MsgReject, rejectBody(seq, nil, code, 0, 0))
		return
	}
	rev, granted, err := n.s.dir.ClaimStarterSupplies(n.aid, a.cid, n.conn)
	if err != nil {
		code := shopCode(err)
		n.write(wire.MsgReject, rejectBody(seq, nil, code, 0, 0))
		if code == contract.CodeSpace {
			n.write(wire.MsgText, textBody(a.scene, 0, "补给", "行囊空间不足，补给已保留。腾出两格后再领。"))
		}
		return
	}
	a.starterPending = false
	if !granted {
		n.write(wire.MsgReject, rejectBody(seq, nil, contract.CodeClaimed, 0, 0))
		return
	}
	a.bagRev = rev
	n.writeSnapshot()
	n.write(wire.MsgText, textBody(a.scene, 0, "补给", "已领取绑定小红药 ×5、小蓝药 ×3。"))
}
