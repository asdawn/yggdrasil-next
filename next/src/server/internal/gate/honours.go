package gate

import (
	"reliquia/server/internal/contract"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

// Stable storage order, independent of the order of the encounter catalogue.
// Bits 0..8 of roster.kit already encode books, promotions and tower camps.
const (
	honoursShift = 9
	towerCrown   = nxstore.TowerCrownFlag >> honoursShift
	honoursMask  = 2*towerCrown - 1
)

func bossSeal(zone string) int {
	switch zone {
	case "cave.horn":
		return 1
	case "frostvalley.grotto":
		return 2
	case "sands.temple":
		return 4
	case "wasteland.lava":
		return 8
	case "wasteland.throne":
		return 16
	}
	return 0
}

func (a *actor) honours() byte {
	seals := (a.advances >> honoursShift) & honoursMask
	// The old deep guardian credential is itself proof of this victory.
	if a.advances&32 != 0 {
		seals |= bossSeal("sands.temple")
	}
	return byte(seals)
}

func (side *killSide) addProof(cid int64, proof int) {
	if side.proofs == nil {
		side.proofs = make(map[int64]int)
	}
	side.proofs[cid] |= proof
}

// Only the detached ledger of this spawn counts. XP can be zero or shared
// with party spectators, so its payout is not evidence of participation.
func (n *nxConn) awardBossProof(side *killSide, hits attackers, proof int) {
	var helpers []int64
	if len(hits) >= 2 {
		for _, p := range n.s.dir.SeenOnMap(n.act.cid, n.act.mapKey) {
			if _, ok := hits[p.CID]; !ok || p.HP <= 0 {
				continue
			}
			if zoneAt(p.MapKey, p.X, p.Y) == n.act.zoneKey && !campAt(p.MapKey, p.X, p.Y) {
				helpers = append(helpers, p.CID)
			}
		}
	}
	if len(helpers) == 0 && n.act.advances&proof == proof {
		return
	}
	if err := n.s.dir.AddBossProof(n.aid, n.act.cid, n.conn, proof, helpers...); err != nil {
		if n.offered&contract.BitFieldUI != 0 {
			n.write(wire.MsgText, textBody(n.act.scene, 0, "猎场", "本次参战凭证保存失败。"))
		}
		return
	}
	n.act.advances |= proof
	for _, cid := range helpers {
		side.addProof(cid, proof)
	}
}
