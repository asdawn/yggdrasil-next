package gate

import (
	"strings"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/directory"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/wire"
)

func legendID(track, look int) int {
	if track == contract.TrackHero {
		if _, ok := night.Heroes[look]; ok {
			return look
		}
	}
	return 0
}
func (a *actor) luckScale(v int) int {
	switch a.legend {
	case 38:
		return v / 2
	case 39:
		return v * 2
	}
	return v
}
func waterSpell(id int) bool { return id == 401 || id == 403 }
func undead(name string) bool {
	for _, kind := range []string{"骷髅", "亡灵", "僵尸", "幽灵", "尸鬼", "死灵", "不死", "骨龙", "巫妖"} {
		if strings.Contains(name, kind) {
			return true
		}
	}
	return false
}
func (sn mobSnap) elemental(name string, dmg int) int {
	if sn.aqua {
		switch name {
		case "水灵", "潮巫", "海蛇", "海将", "水母", "深海守卫", "珊瑚弓", "渊卫":
			return (dmg + 1) / 2
		}
	}
	return dmg
}

// One mutually exclusive roll in basis points. This attack bypasses both
// armour and facing mitigation. Scripted encounter transitions still run.
func flashDamage(m *night.MobActor, p strikePower, roll int) int {
	if (!m.Elite && !m.WorldBoss) || roll < 100 {
		return m.HP
	}
	if roll < 2100 {
		return max(1, m.HP/2)
	}
	return 2 * night.ResolveStrike(p.mastery.apply(p.attack), 0, p.level, night.B, true, false, false)
}

type reviveRequest struct {
	cid                int64
	scene, target, seq uint32
	zone               string
	x, y               int
}

func (r reviveRequest) eligible(a *actor, now int) bool {
	return a != nil && a.cid != r.cid && a.hp == 0 && now < a.downUntil && a.zoneKey == r.zone && a.climb == nil &&
		(r.target == 0 || directory.PeerEID(a.scene) == r.target) && cheb(a.x, a.y, r.x, r.y) <= 8
}

// Snapshot candidates without holding the caster lock. Lock and recheck
// only the chosen casualty so two clerics cannot revive the same player.
func (n *nxConn) reviveNearby(r reviveRequest) {
	var best *nxConn
	var id int64
	dist := 9
	for _, c := range n.s.fieldAudience(nil) {
		if c == n {
			continue
		}
		c.mu.Lock()
		if a := c.act; r.eligible(a, int(n.s.cap.Tick())) {
			d := cheb(a.x, a.y, r.x, r.y)
			if d < dist || d == dist && a.cid < id {
				best, id, dist = c, a.cid, d
			}
		}
		c.mu.Unlock()
	}
	ok := false
	if best != nil {
		best.mu.Lock()
		if a := best.act; r.eligible(a, int(n.s.cap.Tick())) && a.cid == id {
			p := a.fieldPlace(a.maxHP)
			if n.s.dir.SavePlace(a.cid, p.MapKey, p.X, p.Y, p.Board, p.HP, p.Layer) == nil {
				a.downUntil, a.overkill, a.hp = 0, 0, a.maxHP
				best.noteLocked()
				best.writeSnapshot()
				best.write(wire.MsgText, textBody(a.scene, 0, "复活", "阿库娅已将你原地满血复活。"))
				ok = true
			}
		}
		best.mu.Unlock()
	}
	if ok {
		n.send(wire.MsgText, textBody(r.scene, 0, "复活", "已将同伴满血复活。"))
	} else {
		n.send(wire.MsgText, textBody(r.scene, 0, "复活", "八格内没有仍在三秒救援期的同伴。"))
	}
}
