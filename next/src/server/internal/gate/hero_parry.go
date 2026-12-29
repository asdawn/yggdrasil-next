package gate

import (
	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/wire"
)

const (
	heroParrySkill = 9003
	parryTicks     = 10
)

func (a *actor) heroField() bool {
	return a.job == 90 && a.hp > 0 && a.climb == nil && a.maze.ID == 0 && night.OpenHunt(a.zoneKey) && !campAt(a.mapKey, a.x, a.y)
}

// Keep the first direct attack separate from the rest of this tick's
// damage. No ground marker, scripted encounter or objective can be parried.
func (sn mobSnap) canParry(now int, m *night.MobActor, marked bool) bool {
	return sn.parryUntil > now && now >= sn.parryUntil-parryTicks && !marked && m.WildSpawn() && !respawnObjective(m)
}

// Recheck the same life and window under the connection lock. Consume
// before shield absorption. Remaining hits still share a single hurt call.
func (n *nxConn) blockDirect(until int) bool {
	a := n.act
	if until == 0 || a.parryUntil != until || !a.heroField() {
		return false
	}
	a.parryUntil = 0
	if n.offered&contract.BitFieldUI != 0 {
		n.write(wire.MsgText, textBody(a.scene, 0, "回锋", "挡下了一次直击。"))
	}
	return true
}
