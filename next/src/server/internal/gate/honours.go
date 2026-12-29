package gate

import (
	"reliquia/server/internal/contract"
	"reliquia/server/internal/directory"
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

// Check only the hit ledger. Unrelated players and their outfits do not
// affect proof eligibility. Freeze all positions in one directory read.
func (s *NxServer) proofHelpers(a *actor, hits attackers) []int64 {
	if len(hits) < 2 || a.mapKey == "" {
		return nil
	}
	var local [8]directory.PartyVital
	rows := local[:0]
	if len(hits) > len(local) {
		rows = make([]directory.PartyVital, 0, len(hits))
	}
	for cid := range hits {
		if cid != a.cid {
			rows = append(rows, directory.PartyVital{CID: cid})
		}
	}
	s.dir.FillVitals(rows)
	var helpers []int64
	for _, p := range rows {
		if p.MapKey != a.mapKey || p.HP <= 0 {
			continue
		}
		if zoneAt(p.MapKey, p.X, p.Y) == a.zoneKey && !campAt(p.MapKey, p.X, p.Y) {
			if helpers == nil {
				helpers = make([]int64, 0, len(rows))
			}
			helpers = append(helpers, p.CID)
		}
	}
	return helpers
}

// Only the detached ledger of this spawn counts. XP can be zero or shared
// with party spectators, so its payout is not evidence of participation.
func (n *nxConn) awardBossProof(side *killSide, hits attackers, proof int) {
	helpers := n.s.proofHelpers(n.act, hits)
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
