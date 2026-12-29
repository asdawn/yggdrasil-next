package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/wire"
)

func windFixture(t *testing.T) *nxConn {
	t.Helper()
	n := leapFixture(t)
	a := n.act
	a.job, a.sex, a.x, a.y = 3, 2, 20, 32
	if err := n.s.dir.SaveTrail(a.cid, 10, 5, 13); err != nil {
		t.Fatal(err)
	}
	n.loadTrail()
	updateLimits(a)
	a.hp, a.mp = a.maxHP, a.maxMP
	if !a.knows(windSkill) || a.stepSkills() != 2 || !a.leapRoute(n.s, 20, 35) {
		t.Fatal("unexpected archer ability or farm route")
	}
	return n
}

func sendWind(t *testing.T, n *nxConn, xq, yq int, eid, origin uint32) {
	t.Helper()
	sendGroundStep(t, n, windSkill, xq, yq, eid, origin)
}

func sendGroundStep(t *testing.T, n *nxConn, skill uint32, xq, yq int, eid, origin uint32) {
	t.Helper()
	var b wire.Builder
	b.U32(1, n.act.scene)
	b.U32(2, n.act.seq+1)
	b.U32(3, 1)
	b.U8(4, 1)
	b.U8(5, 1)
	b.U8(6, 0)
	b.U32(7, skill)
	b.U8(8, 4)
	b.U32(9, eid)
	b.U16(10, uint16(xq))
	b.U16(11, uint16(yq))
	if origin != 0 {
		b.U32(12, origin)
	}
	body, err := b.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	n.onAction(body)
}

func TestWindStepGroundAndEnemy(t *testing.T) {
	n := windFixture(t)
	s, a := n.s, n.act
	s.mobs = []night.MobActor{leapMob(21, 33)}
	origin, training, mp := sceneOrigin(t, n), a.training, a.mp
	row, _ := night.SkillOf(windSkill)
	cost := a.skillCost(row)
	a.charge = 2
	fieldMove(t, n, 2, 22, 32, origin)
	if len(a.path) == 0 {
		t.Fatal("expected initial walk")
	}
	sendWind(t, n, 82, 142, 0, origin)
	msg := leapFrame(t, n, wire.MsgCast)
	x, _ := wire.U16(msg[18])
	y, _ := wire.U16(msg[19])
	if !a.casting || a.castE != 1 || a.mp != mp || x != 82 || y != 142 || len(a.path) != 0 {
		t.Fatal("invalid windup or coordinates", a.casting, a.castE, x, y)
	}
	a.castE = 0
	n.step()
	scene := leapFrame(t, n, wire.MsgScene)
	next, _ := wire.U32(scene[43])
	self := leapFrame(t, n, wire.MsgSelf)
	caps, _ := u8(self[63])
	shield, _ := wire.U32(self[58])
	if a.x != 20 || a.y != 35 || next == origin || next != a.moveOrigin() || caps != 2|gearMasteryAvailable || a.barrier != a.maxHP/8 || int(shield) != a.barrier {
		t.Fatal("missing position, shield or ability", a.x, a.y, next, caps, a.barrier, shield)
	}
	if a.training != training || a.charge != 2 || a.mp != mp-cost || a.castNext != row.CD || a.busyUntil != row.Rec || len(a.segs) > 0 || s.mobs[0].HP != 10000 {
		t.Fatal("ground step cannot hit, train or bypass cooldown", a.training, a.charge, a.mp, a.castNext)
	}
	hit := leapFrame(t, n, wire.MsgHit)
	damage, _ := wire.U32(hit[9])
	flags, _ := wire.U16(hit[8])
	eid, _ := wire.U32(hit[4])
	if damage != 0 || flags != 0 || eid != a.eid {
		t.Fatal("invalid movement acknowledgement")
	}
	sendWind(t, n, 82, 130, 0, next)
	if a.casting {
		t.Fatal("bypassed cooldown")
	}
	a.castNext, a.busyUntil = 0, 0
	sendWind(t, n, 82, 130, 0, origin)
	if a.casting {
		t.Fatal("replayed request from previous location")
	}
	sendFieldAction(t, n, 1, windSkill)
	if !a.casting || a.castStep {
		t.Fatal("original enemy attack disabled")
	}
	msg = leapFrame(t, n, wire.MsgCast)
	if msg[18].Val != nil || msg[19].Val != nil {
		t.Fatal("enemy attack advertised a step")
	}
	a.castE = 0
	n.step()
	if s.mobs[0].HP == 10000 || a.x != 20 || a.y != 35 || a.moveOrigin() != next || a.training.Skills[3] == training.Skills[3] {
		t.Fatal("enemy attack lost damage or practice", s.mobs[0].HP, a.training)
	}
}

func TestWindStepRevalidation(t *testing.T) {
	n := windFixture(t)
	s, a := n.s, n.act
	origin := a.moveOrigin()
	for _, mode := range []string{"same", "tooFar", "badCell", "enemy", "legacy", "book", "occupied", "after", "web", "move", "mana", "wrongClass"} {
		t.Run(mode, func(t *testing.T) {
			n.offered = contract.SupportedCaps
			a.job, a.hunt.Book4, a.mp, a.path = 3, true, a.maxMP, nil
			s.mobs = []night.MobActor{leapMob(21, 33)}
			x, y, eid := 82, 142, uint32(0)
			switch mode {
			case "same":
				y = 130
			case "tooFar":
				x = 86
			case "badCell":
				y = 141
			case "enemy":
				eid = 1
			case "legacy":
				n.offered &^= contract.BitFieldUI
			case "book":
				a.hunt.Book4 = false
			case "occupied":
				s.mobs[0].X, s.mobs[0].Y = 20, 35
			case "wrongClass":
				a.job = 2
			}
			sendWind(t, n, x, y, eid, 0)
			mustBegin := mode == "after" || mode == "web" || mode == "move" || mode == "mana"
			if a.casting != mustBegin {
				t.Fatal("wrong preflight", a.casting)
			}
			switch mode {
			case "after":
				s.mobs[0].X, s.mobs[0].Y = 20, 35
			case "web":
				m := &s.mobs[0]
				m.Tactic, m.AimX, m.AimY, m.Wind = night.Web, 21, 35, 2
			case "move":
				fieldMove(t, n, 2, 21, 32, origin)
			case "mana":
				a.mp = 0
			}
			mp := a.mp
			a.castE = 0
			n.step()
			if a.casting || a.x != 20 || a.y != 32 || a.moveOrigin() != origin || a.mp != mp || a.castNext != 0 || a.barrier != 0 || s.mobs[0].HP != 10000 {
				t.Fatal("rejected step changed actor or victim")
			}
		})
	}
}

func TestWindStepBossWarning(t *testing.T) {
	n := windFixture(t)
	a, s := n.act, n.s
	a.level = 200
	for _, def := range atlas.Bosses {
		x, y := def.X-3, def.Y
		m := def.spawnWild()
		m.HP = m.Max / 2
		s.mobs = []night.MobActor{m}
		a.mapKey, a.zoneKey = parentOf(def.Zone), def.Zone
		a.x, a.y, a.barrier, a.castNext, a.busyUntil = x, y, 0, 0, 0
		n.writeSnapshot()
		a.hp, a.mp = a.maxHP, a.maxMP
		origin := a.moveOrigin()
		s.stepMobs()
		if s.mobs[0].Wind != 26 {
			t.Fatal(m.Name, "expected late-stage attack warning")
		}
		for s.mobs[0].Wind > 3 {
			s.stepMobs()
		}
		// Only slam extends to the four neighbouring cells. A meteor
		// continues to cover its central cell after the boss loses HP.
		if s.mobs[0].Slam() {
			sendWind(t, n, 4*(x-1)+2, 4*y+2, 0, origin)
			if a.casting || a.mp != a.maxMP || a.castNext != 0 {
				t.Fatal(m.Name, "accepted warning cell")
			}
		} else if !leapOpen(s.mobs, a.zoneKey, x-1, y) || leapOpen(s.mobs, a.zoneKey, x, y) {
			t.Fatal(m.Name, "meteor should reserve only its centre")
		}
		sendWind(t, n, 4*(x-1)+2, 4*(y+1)+2, 0, origin)
		if !a.casting || a.castE != 1 {
			t.Fatal(m.Name, "missing one-tick wind step")
		}
		s.stepMobs()
		a.castE = 0
		n.step()
		for s.mobs[0].Wind > 0 {
			s.stepMobs()
		}
		if a.x != x-1 || a.y != y+1 || a.hp != a.maxHP || a.barrier != a.maxHP/8 || s.mobs[0].HP != m.HP {
			t.Fatal(m.Name, "dodge failed or attacked the boss", a.x, a.y, a.hp, a.barrier)
		}
	}
}
