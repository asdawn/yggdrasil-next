package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/wire"
)

func TestHeroStepReady(t *testing.T) {
	s := &NxServer{world: "next", rules: "beta"}
	for _, caps := range []uint32{contract.RequiredCaps, contract.RequiredCaps | contract.BitFieldUI, contract.SupportedCaps &^ contract.BitFieldUI, contract.SupportedCaps} {
		fields, err := wire.Parse(readyBody(s, caps))
		if err != nil {
			t.Fatal(err)
		}
		m := wire.FieldMap(fields)
		v, ok := u8(m[25])
		if caps&contract.BitFieldUI == 0 {
			if _, sent := m[25]; sent {
				t.Fatal("unnegotiated field capability", caps)
			}
		} else if !ok || v&7 != 7 {
			t.Fatal("hero step missing", caps, v)
		}
	}
}

func heroAtTwenty(t *testing.T, sized bool) *nxConn {
	t.Helper()
	n, _ := heroFieldBagFixture(t, sized)
	a := n.act
	if a.level != 1 || a.knows(heroStepSkill) {
		t.Fatal("hero starting skills", a.training)
	}
	tr, err := n.s.dir.Train(a.cid, progress.Reward{XP: (progress.Total(20) + 1) / 2})
	if err != nil {
		t.Fatal(err)
	}
	a.setTraining(tr)
	if a.level != 20 || learnedMask(a)&2 == 0 {
		t.Fatal("level 20 unlock", tr)
	}
	return n
}

func TestHeroStepSegment(t *testing.T) {
	for _, sized := range []bool{false, true} {
		n := heroAtTwenty(t, sized)
		s, a := n.s, n.act
		s.mobs = []night.MobActor{leapMob(25, 32), leapMob(26, 32), leapMob(28, 32), leapMob(25, 33), leapMob(23, 32)}
		for i := range s.mobs {
			s.mobs[i].Level = 20
		}
		mp, origin, rev := a.mp, a.moveOrigin(), a.bagRev
		sendGroundStep(t, n, heroStepSkill, 110, 130, 0, origin)
		cast := leapFrame(t, n, wire.MsgCast)
		step, _ := u8(cast[23])
		if step != 1 || !a.casting || a.castE != 4 || a.mp != mp || a.x != 24 {
			t.Fatal("windup", step, a.castE, a.x)
		}
		a.castE = 0
		n.step()
		row, _ := night.SkillOf(heroStepSkill)
		if a.x != 27 || a.y != 32 || a.moveOrigin() != origin+1 || a.mp != mp-a.skillCost(row) || a.castNext != 46 || a.busyUntil != 6 || a.bagRev != rev {
			t.Fatal("landing", a.x, a.y, a.moveOrigin(), a.mp, a.castNext, a.busyUntil, a.bagRev)
		}
		if a.training.Skills[1] != 2 || a.training.Job != 2 || a.training.Gear != 2 {
			t.Fatal("single hero practice", a.training)
		}
		for i := range s.mobs {
			if (s.mobs[i].HP < s.mobs[i].Max) != (i < 2) {
				t.Fatal("segment", i, s.mobs[i])
			}
		}
		for _, eid := range []uint32{1, 2} {
			hit := leapFrame(t, n, wire.MsgHit)
			if got, _ := wire.U32(hit[4]); got != eid {
				t.Fatal("hit order", got, eid)
			}
		}
		n.step()
		if a.training.Gear != 2 || a.moveOrigin() != origin+1 {
			t.Fatal("duplicate")
		}
		a.busyUntil, a.castNext = 0, 0
		sendGroundStep(t, n, heroStepSkill, 98, 130, 0, origin)
		if a.casting {
			t.Fatal("stale origin")
		}
		// Keep legacy enemy clicks stationary even on a new server.
		n.offered &^= contract.BitFieldUI
		sendFieldAction(t, n, 1, heroStepSkill)
		cast = leapFrame(t, n, wire.MsgCast)
		if !a.casting || cast[23].Val != nil {
			t.Fatal("enemy click became step")
		}
		hp := s.mobs[0].HP
		a.castE = 0
		n.step()
		if a.x != 27 || a.moveOrigin() != origin+1 || s.mobs[0].HP >= hp || a.training.Skills[1] != 4 {
			t.Fatal("stationary hit", a.x, a.moveOrigin(), a.training)
		}
	}
}

func TestHeroStepShortAndCampBoundary(t *testing.T) {
	n := heroAtTwenty(t, false)
	a, s := n.act, n.s
	s.mobs = nil
	a.x = 16
	origin := a.moveOrigin()
	sendGroundStep(t, n, heroStepSkill, 54, 138, 0, origin)
	if a.casting || a.x != 16 || a.moveOrigin() != origin {
		t.Fatal("landed in west camp")
	}
	a.x = 24
	s.mobs = []night.MobActor{leapMob(25, 32), leapMob(27, 32)}
	sendGroundStep(t, n, heroStepSkill, 106, 130, 0, origin)
	if !a.casting {
		t.Fatal("short step rejected")
	}
	a.castE = 0
	n.step()
	if a.x != 26 || s.mobs[0].HP == s.mobs[0].Max || s.mobs[1].HP != s.mobs[1].Max {
		t.Fatal("line extended beyond landing", a.x, s.mobs)
	}
}

func TestDelayedMoveAfterHeroLanding(t *testing.T) {
	n := heroAtTwenty(t, true)
	a := n.act
	n.s.mobs = nil
	old := a.moveOrigin()
	sendGroundStep(t, n, heroStepSkill, 110, 130, 0, old)
	a.castE = 0
	n.step()
	current := sceneOrigin(t, n)
	if a.x != 27 || current == old {
		t.Fatal("step did not land", a.x, current)
	}
	fieldMove(t, n, 2, 28, 32, current)
	fieldMove(t, n, 4, 24, 32, old)
	fieldMove(t, n, 2, 23, 32, old)
	if len(a.path) != 1 || a.path[0].x != 28 || a.seq != 4 {
		t.Fatal("stale packets replaced new route", a.path, a.seq)
	}
	a.castNext, a.busyUntil = 0, 0
	sendGroundStep(t, n, heroStepSkill, 98, 130, 0, current)
	fieldMove(t, n, 2, 23, 32, old)
	if !a.casting || len(a.path) != 0 || a.seq != 6 {
		t.Fatal("late packet interrupted the next step")
	}
	a.castE = 0
	n.step()
	if a.x != 24 || a.moveOrigin() != current+1 || a.training.Skills[1] != 0 {
		t.Fatal("wrong landing", a.x, a.moveOrigin(), a.training)
	}
}

func TestHeroStepDenied(t *testing.T) {
	n := heroAtTwenty(t, false)
	s, a := n.s, n.act
	mp, origin, training := a.mp, a.moveOrigin(), a.training
	for _, mode := range []string{"too far", "missing origin", "not learned", "wrong target", "legacy", "occupied", "warning", "interrupted", "mana"} {
		t.Run(mode, func(t *testing.T) {
			s.mobs = []night.MobActor{leapMob(25, 32)}
			n.offered = contract.SupportedCaps
			a.level, a.mp, a.path = 20, mp, nil
			from, x, target := origin, 110, uint32(0)
			switch mode {
			case "too far":
				x = 114
			case "missing origin":
				from = 0
			case "not learned":
				a.level = 19
			case "wrong target":
				target = 1
			case "legacy":
				n.offered &^= contract.BitFieldUI
			}
			sendGroundStep(t, n, heroStepSkill, x, 130, target, from)
			begin := mode == "occupied" || mode == "warning" || mode == "interrupted" || mode == "mana"
			if a.casting != begin {
				t.Fatal("preflight", a.casting)
			}
			switch mode {
			case "occupied":
				s.mobs[0].X = 27
			case "warning":
				m := &s.mobs[0]
				m.Tactic, m.AimX, m.AimY, m.Wind = night.Web, 27, 33, 2
			case "interrupted":
				fieldMove(t, n, 2, 24, 33, origin)
			case "mana":
				a.mp = 0
			}
			mana := a.mp
			a.castE = 0
			n.step()
			if a.casting || a.x != 24 || a.y != 32 || a.moveOrigin() != origin || a.mp != mana || a.training != training || a.castNext != 0 || a.busyUntil != 0 || s.mobs[0].HP != s.mobs[0].Max {
				t.Fatal("cancelled step committed", a.x, a.y, a.moveOrigin(), a.mp, a.training)
			}
		})
	}
}
