package gate

import (
	"slices"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/wire"
)

const (
	spawnRemoved byte = iota
	spawnAlive
	spawnWaiting
	spawnNearSelf
	spawnNearOther
)

func respawnObjective(m *night.MobActor) bool {
	return m.Elite && (m.WorldBoss && bossSeal(m.Zone) != 0 || m.Zone == "elfwood.post" && m.Name == "破门兽")
}

func blocksRespawn(x, y, bornX, bornY int) bool {
	dx, dy := x-bornX, y-bornY
	return dx*dx+dy*dy <= 9
}

// This projection never contains a live monster, player identity, corpse
// coordinates or attack target. Only the public spawn coordinates are sent.
type respawnView struct {
	eid        uint32
	name       string
	x, y, left int
	dead       bool
}

type respawnStamp struct {
	state   byte
	seconds int
}

func (v respawnView) stamp(a *actor) respawnStamp {
	switch {
	case !v.dead:
		return respawnStamp{state: spawnAlive}
	case v.left > 0:
		return respawnStamp{state: spawnWaiting, seconds: (v.left + contract.TickHz - 1) / contract.TickHz}
	case a.hp > 0 && blocksRespawn(a.x, a.y, v.x, v.y):
		return respawnStamp{state: spawnNearSelf}
	default:
		return respawnStamp{state: spawnNearOther}
	}
}

func (n *nxConn) sendRespawnsLocked(views []respawnView) {
	a := n.act
	const required = contract.BitMobView | contract.BitRespawn
	if n.offered&required != required || a.maze.ID != 0 || n.roadID != 0 || a.climb != nil {
		return
	}
	for eid := range a.lastRespawn {
		if !slices.ContainsFunc(views, func(v respawnView) bool { return v.eid == eid }) {
			n.writeRespawn(respawnView{eid: eid}, spawnRemoved)
			delete(a.lastRespawn, eid)
		}
	}
	for _, v := range views {
		stamp := v.stamp(a)
		if a.lastRespawn[v.eid] == stamp {
			continue
		}
		if a.lastRespawn == nil {
			a.lastRespawn = make(map[uint32]respawnStamp, len(views))
		}
		a.lastRespawn[v.eid] = stamp
		n.writeRespawn(v, stamp.state)
	}
}

func (n *nxConn) writeRespawn(v respawnView, state byte) {
	var b wire.Builder
	b.U32(1, n.act.scene)
	_ = b.Str(2, n.act.zoneKey)
	b.U32(3, v.eid)
	_ = b.Str(4, v.name)
	b.U16(5, uint16(v.x))
	b.U16(6, uint16(v.y))
	b.U8(7, state)
	b.U16(8, uint16(v.left))
	body, _ := b.Bytes()
	n.write(wire.MsgRespawn, body)
}
