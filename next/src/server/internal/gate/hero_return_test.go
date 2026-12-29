package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/wire"
)

func markedHero(t *testing.T) (*nxConn, *nxConn) {
	t.Helper()
	n, peer := heroFieldFixture(t)
	a := n.act
	tr, err := n.s.dir.Train(a.cid, progress.Reward{XP: (progress.Total(80) + 1) / 2})
	if err != nil || tr.Level != 80 {
		t.Fatal(tr, err)
	}
	a.setTraining(tr)
	a.x, a.y = 17, 32
	n.s.mobs = nil
	sendGroundStep(t, n, heroStepSkill, 58, 138, 0, a.moveOrigin())
	if !a.casting {
		t.Fatal("step")
	}
	a.castE = 0
	n.step()
	if a.pin != (starPin{x: 17, y: 32, origin: a.moveOrigin(), until: 100}) || a.x != 14 || a.y != 34 || a.castNext != 46 {
		t.Fatal("pin", a.pin, a.x, a.y, a.castNext)
	}
	for len(n.out) > 0 {
		<-n.out
	}
	return n, peer
}

func TestHeroReturnAreaChange(t *testing.T) {
	n, _ := markedHero(t)
	a := n.act
	pin := a.pin
	for _, tc := range []struct {
		x, y int
		zone string
	}{{13, 34, "grassland.farm"}, {192, 34, "grassland.ravine"}} {
		a.x, a.y, a.zoneKey, a.pin = tc.x+1, tc.y, "grassland.farm", pin
		if tc.x == 192 {
			a.x = 191
		}
		a.path = []moveStep{{x: tc.x, y: tc.y, cost: stepMilli}}
		n.step()
		if a.zoneKey != tc.zone || a.x != tc.x || a.pin != (starPin{}) {
			t.Fatal("pin crossed area", tc, a.x, a.zoneKey, a.pin)
		}
	}
}

func TestHeroReturnScene(t *testing.T) {
	n, _ := markedHero(t)
	a := n.act
	row := func(want bool) {
		t.Helper()
		f, err := wire.Parse(sceneBody(n, a, 0))
		if err != nil {
			t.Fatal(err)
		}
		fields := wire.FieldMap(f)
		for i, v := range []int{a.pin.x*4 + 2, a.pin.y*4 + 2, a.pin.until} {
			got, ok := wire.U16(fields[byte(47+i)])
			if ok != want || want && int(got) != v {
				t.Fatal(i, want, v, ok, got)
			}
		}
	}
	row(true)
	n.offered &^= contract.BitFieldUI
	row(false)
	n.offered = contract.SupportedCaps
	a.level = 79
	row(false)
	a.level = 80
	a.zoneKey = "grassland.quarry"
	row(false)
	a.x, a.y, a.pin.x = 407, 32, 404
	row(true)
	a.pin.until = 3
	if !a.activePin(2) || a.activePin(3) {
		t.Fatal("expiry")
	}
	a.resetLifeMotion()
	if a.pin != (starPin{}) {
		t.Fatal("recall kept pin")
	}
	row(false)
}

func TestHeroReturnGround(t *testing.T) {
	n, _ := markedHero(t)
	a := n.act
	before, mp, origin := a.training, a.mp, a.moveOrigin()
	send := func() { sendGroundStep(t, n, heroReturnSkill, 70, 130, 0, origin) }
	send()
	if a.casting || !a.activePin(0) {
		t.Fatal("shared cooldown")
	}
	a.castNext, a.busyUntil = 0, 0
	send()
	cast := leapFrame(t, n, wire.MsgCast)
	x, _ := wire.U16(cast[18])
	y, _ := wire.U16(cast[19])
	mode, _ := u8(cast[23])
	if !a.casting || a.castE != 2 || a.mp != mp || x != 70 || y != 130 || mode != 1 {
		t.Fatal("windup", a.castE, x, y, mode)
	}
	row, code := a.fieldSpell(heroReturnSkill, true)
	if code != 0 || row.Coeff != 0 || row.MP != 420 || row.CD != 55 || row.Rec != 4 || row.Reach != 8000 {
		t.Fatal(row, code)
	}
	a.castE = 0
	n.step()
	if a.x != 17 || a.y != 32 || a.moveOrigin() != origin+1 || a.pin != (starPin{}) || a.mp != mp-a.skillCost(row) || a.busyUntil != 4 || a.castNext != 55 || a.barrier != 0 || a.training != before {
		t.Fatal("landing", a.x, a.y, a.pin, a.mp, a.training)
	}
	scene := leapFrame(t, n, wire.MsgScene)
	if scene[47].Val != nil || scene[48].Val != nil || scene[49].Val != nil {
		t.Fatal("pin left on scene")
	}
	hit := leapFrame(t, n, wire.MsgHit)
	skill, _ := wire.U32(hit[5])
	target, _ := wire.U32(hit[4])
	flags, _ := wire.U16(hit[8])
	dmg, _ := wire.U32(hit[9])
	if skill != heroReturnSkill || target != a.eid || flags != 0 || dmg != 0 {
		t.Fatal("successful empty return", skill, target, flags, dmg)
	}
	a.castNext, a.busyUntil = 0, 0
	send()
	sendGroundStep(t, n, heroReturnSkill, 70, 130, 0, a.moveOrigin())
	if a.casting {
		t.Fatal("pin reused")
	}
}

func TestHeroReturnAttack(t *testing.T) {
	n, _ := markedHero(t)
	a := n.act
	a.castNext, a.busyUntil = 0, 0
	n.s.mobs = []night.MobActor{leapMob(15, 34)}
	pin, mp := a.pin, a.mp
	n.offered &^= contract.BitFieldUI
	sendFieldAction(t, n, 1, heroReturnSkill)
	cast := leapFrame(t, n, wire.MsgCast)
	if !a.casting || a.castE != 4 || cast[23].Val != nil {
		t.Fatal("enemy click became a return")
	}
	row, _ := night.SkillOf(heroReturnSkill)
	a.castE = 0
	n.step()
	if a.mp != mp-a.skillCost(row) || a.castNext != 70 || a.x != 14 || a.y != 34 || a.pin != pin || a.barrier == 0 || a.training.Skills[4] != 2 || n.s.mobs[0].HP == n.s.mobs[0].Max {
		t.Fatal("old attack", a.mp, a.castNext, a.x, a.y, a.pin, a.training)
	}
}

func TestHeroReturnFallback(t *testing.T) {
	n, peer := markedHero(t)
	a, s := n.act, n.s
	aim := func(x, y int, ok bool) {
		t.Helper()
		dest, found := s.planHeroReturn(a, actionPoint{origin: a.moveOrigin(), xq: 70, yq: 130}, 2)
		if found != ok || found && (dest.x != x || dest.y != y) {
			t.Fatal("destination", dest, found, x, y, ok)
		}
	}
	aim(17, 32, true)
	// Use an unoccupied cell before a party member. Never choose a stranger.
	p := peer.act
	p.mapKey, p.zoneKey, p.x, p.y = "grassland", "grassland.farm", 17, 32
	peer.noteLocked()
	aim(17, 31, true)
	for _, d := range returnOffsets[1:] {
		s.mobs = append(s.mobs, leapMob(17+d.x, 32+d.y))
	}
	aim(0, 0, false)
	joinBossParty(t, s, p, a)
	aim(17, 32, true)
	s.mobs = nil
	aim(17, 31, true)
	p.x = 25
	peer.noteLocked()
	m := leapMob(20, 32)
	m.Tactic, m.Wind, m.AimX, m.AimY = night.Web, 3, 17, 32
	s.mobs = []night.MobActor{m}
	aim(17, 30, true)
	a.x, a.y = 17, 32
	aim(0, 0, false)
	a.x = 28
	aim(0, 0, false)
}

func TestHeroReturnDenied(t *testing.T) {
	n, _ := markedHero(t)
	a, s := n.act, n.s
	pin, mp, tr := a.pin, a.mp, a.training
	a.castNext, a.busyUntil = 0, 0
	for _, mode := range []string{"wrong pin", "stale", "legacy", "too late", "mob", "warning", "portal", "interrupted", "mana"} {
		t.Run(mode, func(t *testing.T) {
			a.pin, a.mp, a.path = pin, mp, nil
			s.mobs = nil
			n.offered = contract.SupportedCaps
			x, origin := 70, pin.origin
			switch mode {
			case "wrong pin":
				x += 4
			case "stale":
				origin--
			case "legacy":
				n.offered &^= contract.BitFieldUI
			case "too late":
				a.pin.until = 2
			}
			sendGroundStep(t, n, heroReturnSkill, x, 130, 0, origin)
			if a.casting != (mode == "mob" || mode == "warning" || mode == "portal" || mode == "interrupted" || mode == "mana") {
				t.Fatal("start", mode, a.casting)
			}
			switch mode {
			case "mob":
				s.mobs = []night.MobActor{leapMob(17, 32)}
			case "warning":
				m := leapMob(19, 32)
				m.Tactic, m.Wind, m.AimX, m.AimY = night.Web, 3, 17, 32
				s.mobs = []night.MobActor{m}
			case "portal":
				e := &mazeEvent{}
				e.Plan, e.Site.Map, e.Site.X, e.Site.Y = "1", a.mapKey, 17, 32
				s.mazes[12] = e
				defer delete(s.mazes, 12)
			case "interrupted":
				fieldMove(t, n, 2, 15, 34, pin.origin)
			case "mana":
				a.mp = 0
			}
			mark, mana := a.pin, a.mp
			a.castE = 0
			n.step()
			if a.x != 14 || a.y != 34 || a.moveOrigin() != pin.origin || a.pin != mark || a.mp != mana || a.casting || a.castNext != 0 || a.training != tr {
				t.Fatal("denial", a.x, a.y, a.pin, a.mp, a.castNext, a.training)
			}
		})
	}
}
