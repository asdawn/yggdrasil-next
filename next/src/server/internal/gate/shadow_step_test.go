package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/wire"
)

func TestShadowStepFarm(t *testing.T) {
	n := assassinAtFarm(t)
	a, s := n.act, n.s
	a.x, a.y = 26, 36
	m := &s.mobs[2]
	if m.X != 28 || m.Y != 36 || m.Level != 1 || m.HP <= 0 {
		t.Fatal("expected a living wolf at (28,36)")
	}
	before := a.training
	sendGroundStep(t, n, 503, 122, 146, 0, a.moveOrigin())
	if !a.casting || a.castE != 3 {
		t.Fatal("failed to wind up")
	}
	for tick := 0; tick < 3; tick++ {
		s.stepMobs()
	}
	a.castE = 0
	n.step()
	if a.x != 30 || a.y != 36 || m.HP > 0 || a.charge != 1 || a.training.Skills[2] != before.Skills[2]+1 {
		t.Fatal("failed to cross and kill the wolf", a.x, a.y, m.X, m.Y, m.HP, a.charge, a.training)
	}
	after := a.training
	n.step()
	if a.training != after || a.charge != 1 {
		t.Fatal("duplicate settlement")
	}
}

func TestShadowStepOblique(t *testing.T) {
	n := assassinFixture(t)
	a, s := n.act, n.s
	// Direction (3,1) puts the first four candidates within a 0.65-cell
	// half-width. The last two are outside, unlike an eight-way sweep.
	s.mobs = []night.MobActor{
		leapMob(25, 32), leapMob(25, 33), leapMob(26, 32), leapMob(26, 33),
		leapMob(27, 32), leapMob(26, 34),
	}
	sendGroundStep(t, n, 503, 110, 134, 0, a.moveOrigin())
	if !a.casting {
		t.Fatal("diagonal rejected")
	}
	a.castE = 0
	n.step()
	if a.x != 27 || a.y != 33 || a.charge != 1 || a.training.Skills[2] != 1 {
		t.Fatal("wrong diagonal placement or multi-hit award", a.x, a.y, a.charge, a.training)
	}
	for i, m := range s.mobs {
		if (m.HP < m.Max) != (i < 4) {
			t.Error("bad oblique hit", i, m.HP)
		}
	}
}

// Exercise the PC action with the game clock stopped, advancing each
// windup explicitly. Start at (24,32), with two monsters in the lane.
func TestShadowStepSegment(t *testing.T) {
	n := assassinFixture(t)
	s, a := n.s, n.act
	s.mobs = []night.MobActor{leapMob(26, 32), leapMob(25, 32), leapMob(28, 32), leapMob(25, 33), leapMob(23, 32)}
	for i := range s.mobs {
		s.mobs[i].HP, s.mobs[i].Max = 100000, 100000
	}
	origin, mp, training := sceneOrigin(t, n), a.mp, a.training
	a.charge, a.lastSkill = 1, 501
	row, _ := night.SkillOf(503)
	cost := a.skillCost(row)
	if !a.leapRoute(s, 27, 32) {
		t.Fatal("fixture blocked")
	}
	fieldMove(t, n, 2, 24, 34, origin)
	if len(a.path) == 0 {
		t.Fatal("expected active walk")
	}
	a.stepTicks, a.stepOffset = 12, 125
	sendGroundStep(t, n, 503, 110, 130, 0, origin)
	cast := leapFrame(t, n, wire.MsgCast)
	x, _ := wire.U16(cast[18])
	y, _ := wire.U16(cast[19])
	step, _ := u8(cast[23])
	target, ok := wire.U32(cast[4])
	if !ok || target != 0 {
		t.Fatal("step carries a target", target)
	}
	if x != 110 || y != 130 || step != 1 || a.castE != row.Wind || len(a.path) > 0 || a.mp != mp || a.charge != 1 {
		t.Errorf("wrong start (%d,%d) step=%d walk=%d", x, y, step, len(a.path))
	}
	a.castE = 0
	n.step()
	if a.x != 27 || a.y != 32 || a.moveOrigin() == origin || a.charge != 3 || a.lastSkill != 503 || a.mp != mp-cost || a.busyUntil != row.Rec || a.castNext != row.CD || a.training.Skills[2] == training.Skills[2] {
		t.Fatalf("bad landing or reward: (%d,%d) move=%d points=%d mana=%d cd=%d", a.x, a.y, a.moveOrigin(), a.charge, a.mp, a.castNext)
	}
	scene := leapFrame(t, n, wire.MsgScene)
	next, _ := wire.U32(scene[43])
	if scene[23].Val != nil || scene[24].Val != nil {
		t.Error("landing inherited walking duration or offset", a.stepTicks, a.stepOffset)
	}
	seen := false
	for _, peer := range s.dir.Seen(0) {
		if peer.CID == a.cid {
			seen = true
			if peer.X != 27 || peer.Y != 32 || peer.StepTicks != 0 || peer.StepOffset != 0 {
				t.Error("peer inherited walking duration or offset", peer.X, peer.Y, peer.StepTicks, peer.StepOffset)
			}
		}
	}
	if !seen {
		t.Fatal("peer disappeared")
	}
	self := leapFrame(t, n, wire.MsgSelf)
	caps, _ := u8(self[63])
	points, _ := u8(self[57])
	if next != a.moveOrigin() || caps != 24|gearMasteryAvailable || points != 3 {
		t.Fatal("missing authoritative movement or combo", next, caps, points)
	}
	for _, eid := range []uint32{2, 1} {
		hit := leapFrame(t, n, wire.MsgHit)
		id, _ := wire.U32(hit[4])
		flags, _ := wire.U16(hit[8])
		if id != eid || flags != 0 {
			t.Fatal("wrong ordering", id, flags)
		}
	}
	for i, m := range s.mobs {
		if (m.HP < m.Max) != (i < 2) {
			t.Error("damage outside selected segment", i, m.HP)
		}
	}
	if a.casting || len(a.segs) != 0 {
		t.Fatal("attack left behind")
	}
	sendGroundStep(t, n, 503, 110, 134, 0, next)
	if a.casting {
		t.Fatal("step bypassed recovery")
	}
	a.castNext, a.busyUntil = 0, 0
	sendGroundStep(t, n, 503, 110, 134, 0, origin)
	if a.casting {
		t.Fatal("step reused stale origin")
	}
	sendFieldAction(t, n, 1, 503)
	cast = leapFrame(t, n, wire.MsgCast)
	if !a.casting || cast[23].Val != nil {
		t.Fatal("enemy click became step")
	}
	hp := s.mobs[0].HP
	a.castE = 0
	n.step()
	if a.x != 27 || a.y != 32 || a.moveOrigin() != next || s.mobs[0].HP >= hp || a.charge != 4 {
		t.Fatal("legacy strike changed")
	}
}

func TestShadowStepEmptyAndInterrupted(t *testing.T) {
	n := assassinFixture(t)
	s, a := n.s, n.act
	origin, mp, training := a.moveOrigin(), a.mp, a.training
	s.mobs = nil
	a.charge, a.lastSkill = 2, 504
	sendGroundStep(t, n, 503, 114, 130, 0, origin)
	if !a.casting {
		t.Fatal("empty lane disabled")
	}
	a.castE = 0
	n.step()
	if a.x != 28 || a.y != 32 || a.moveOrigin() == origin || a.charge != 2 || a.lastSkill != 504 || a.mp >= mp || a.castNext == 0 || a.training != training {
		t.Fatal("empty step", a.x, a.y, a.charge, a.mp, a.training)
	}
	hit := leapFrame(t, n, wire.MsgHit)
	dmg, _ := wire.U32(hit[9])
	flags, _ := wire.U16(hit[8])
	eid, _ := wire.U32(hit[4])
	if dmg != 0 || flags != 0 || eid != a.eid {
		t.Fatal("phantom hit")
	}
	origin = a.moveOrigin()
	a.castNext, a.busyUntil = 0, 0
	for _, mode := range []string{"missingOrigin", "tooFar", "self", "target", "book", "legacy", "occupied", "warning", "interrupted", "mana"} {
		t.Run(mode, func(t *testing.T) {
			s.mobs = []night.MobActor{leapMob(26, 32)}
			n.offered = contract.SupportedCaps
			a.mp, a.path, a.hunt.Book3 = mp, nil, true
			x, y, target, from := 98, 130, uint32(0), origin
			switch mode {
			case "missingOrigin":
				from = 0
			case "tooFar":
				x = 94
			case "self":
				x = 114
			case "target":
				target = 1
			case "book":
				a.hunt.Book3 = false
				if a.fieldSkillCaps() != 8 {
					t.Fatal("unlearned step advertised")
				}
			case "legacy":
				n.offered &^= contract.BitFieldUI
			}
			sendGroundStep(t, n, 503, x, y, target, from)
			begin := mode == "occupied" || mode == "warning" || mode == "interrupted" || mode == "mana"
			if a.casting != begin {
				t.Fatal("invalid preflight", a.casting)
			}
			switch mode {
			case "occupied":
				s.mobs[0].X = 24
			case "warning":
				m := &s.mobs[0]
				m.Tactic, m.AimX, m.AimY, m.Wind = night.Web, 24, 33, 2
			case "interrupted":
				fieldMove(t, n, 2, 28, 33, origin)
			case "mana":
				a.mp = 0
			}
			mana := a.mp
			a.castE = 0
			n.step()
			if a.casting || a.x != 28 || a.y != 32 || a.moveOrigin() != origin || a.mp != mana || a.charge != 2 || a.lastSkill != 504 || a.training != training || a.castNext != 0 || a.busyUntil != 0 || s.mobs[0].HP != 10000 {
				t.Fatal("cancelled step committed", a.x, a.y, a.charge, a.mp, a.busyUntil)
			}
		})
	}
}
