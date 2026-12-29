package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/wire"
)

// The standalone endurance replay owns only a local pack. Keep its
// exhaustive test as a reference for the indexed live-world lookup.
func leapOpen(mobs []night.MobActor, zone string, x, y int) bool {
	for i := range mobs {
		m := &mobs[i]
		if m.HP <= 0 || m.Zone != zone {
			continue
		}
		if m.X == x && m.Y == y {
			return false
		}
		if mark, ok := areaMarker(m); ok && mark.covers(x, y) {
			return false
		}
	}
	return true
}

func TestLandingOpenZones(t *testing.T) {
	s := &NxServer{pack: atlasPack(t)}
	s.primeMobs()
	checked := 0
	for i := range s.mobs {
		m := &s.mobs[i]
		a := &actor{zoneKey: m.Zone}
		for y := m.Y - 4; y <= m.Y+4; y++ {
			for x := m.X - 4; x <= m.X+4; x++ {
				if s.landingOpen(a, x, y) != leapOpen(s.mobs, a.zoneKey, x, y) {
					t.Fatal("landing", m.Zone, m.Name, x, y)
				}
				checked++
			}
		}
	}
	t.Log("zones", len(s.zoneMobs), "mobs", len(s.mobs), "cells", checked)
	a := &actor{zoneKey: "grassland.farm"}
	m := leapMob(90, 32)
	m.Tactic, m.Wind, m.AimX, m.AimY = night.Web, 3, 94, 32
	s.mobs = append(s.mobs, m)
	if s.landingOpen(a, 90, 32) || s.landingOpen(a, 95, 32) || !s.landingOpen(a, 96, 32) {
		t.Fatal("event body or warning")
	}
	// A private wave must not observe either the permanent pack or a
	// warning from a public event, even at the same coordinates.
	a.climb = &towerRun{mobs: []night.MobActor{leapMob(96, 32)}}
	if !s.landingOpen(a, 90, 32) || !s.landingOpen(a, 95, 32) || s.landingOpen(a, 96, 32) {
		t.Fatal("private wave")
	}
	a.climb = nil
	event := &s.mobs[s.eventStart]
	event.Zone = "cave.well"
	if !s.landingOpen(a, 90, 32) || !s.landingOpen(a, 95, 32) {
		t.Fatal("reused event blocked old zone")
	}
	a.zoneKey = event.Zone
	if s.landingOpen(a, 90, 32) || s.landingOpen(a, 95, 32) {
		t.Fatal("reused event lost its warning")
	}
	event.HP = 0
	if !s.landingOpen(a, 90, 32) || !s.landingOpen(a, 95, 32) {
		t.Fatal("dead event blocked landing")
	}
}

func leapFixture(t *testing.T) *nxConn {
	t.Helper()
	s, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	tr, err := db.Train(a.cid, progress.Reward{XP: progress.Total(40)})
	if err != nil {
		t.Fatal(err)
	}
	a.setTraining(tr)
	if err = s.dir.SaveTrail(a.cid, 10, 5, 5); err != nil {
		t.Fatal(err)
	}
	n.loadTrail()
	updateLimits(a)
	a.x, a.y, a.hp, a.mp = 24, 32, a.maxHP, a.maxMP
	if a.level != 40 || !a.knows(103) {
		t.Fatal("Lv40 kit=5 should know leap", a.level)
	}
	return n
}

func leapMob(x, y int) night.MobActor {
	return night.MobActor{Kind: 'M', Zone: "grassland.farm", HP: 10000, Max: 10000, X: x, Y: y, HomeX: x, HomeY: y}
}

func TestLeapFarmApproach(t *testing.T) {
	n := leapFixture(t)
	a, s := n.act, n.s
	row, _ := night.SkillOf(leapSkill)
	for i := range s.mobs {
		m := &s.mobs[i]
		if m.Zone != a.zoneKey || m.Level != 1 {
			continue
		}
		a.x, a.y = m.X-4, m.Y
		dest, eid, ok := s.planLeap(a, uint32(i+1), row)
		if !ok {
			continue
		}
		t.Logf("Lv40 warrior from (%d,%d) to %s #%d (%d,%d), landing (%d,%d)", a.x, a.y, m.Name, eid, m.X, m.Y, dest.x, dest.y)
		sendFieldAction(t, n, eid, leapSkill)
		if !a.casting {
			t.Fatal("farm approach did not start")
		}
		for tick := 1; tick <= row.Wind; tick++ {
			for j := range s.mobs {
				other := &s.mobs[j]
				if other.Zone == a.zoneKey {
					other.Tick(tick, a.x, a.y, a.arm, false, func(x, y int) bool { return !a.canStand(s, x, y) })
				}
			}
		}
		a.castE = 0
		n.step()
		if a.x != dest.x || a.y != dest.y || m.HP >= m.Max || a.castNext != row.CD {
			t.Fatal("failed to hit a farm target after windup", m.X, m.Y, m.HP, a.x, a.y)
		}
		return
	}
	t.Fatal("no starter farm target")
}

func leapFrame(t *testing.T, n *nxConn, id uint16) map[byte]wire.Field {
	t.Helper()
	for len(n.out) != 0 {
		f, _, err := wire.Decode(<-n.out)
		if err != nil {
			t.Fatal(err)
		}
		if f.ID != id {
			continue
		}
		fields, err := wire.Parse(f.Body)
		if err != nil {
			t.Fatal(err)
		}
		return wire.FieldMap(fields)
	}
	t.Fatalf("missing frame %x", id)
	return nil
}

func TestLeapFromMovingRoute(t *testing.T) {
	n := leapFixture(t)
	s, a := n.s, n.act
	s.mobs = []night.MobActor{leapMob(28, 32), leapMob(24, 33)}
	row, _ := night.SkillOf(leapSkill)
	mp, cost, old := a.mp, a.skillCost(row), sceneOrigin(t, n)
	fieldMove(t, n, 2, 28, 32, old)
	if len(a.path) == 0 {
		t.Fatal("setup has no active path")
	}
	a.acc, a.stepOffset = 880, 16
	sendFieldAction(t, n, 1, leapSkill)
	if !a.casting || a.castE != 6 || a.mp != mp || a.castNext != 0 || len(a.path) != 0 || a.acc != 0 || a.moveOrigin() != old {
		t.Fatal("start did not stop the old route", a.casting, a.castE, a.mp, a.moveOrigin())
	}
	msg := leapFrame(t, n, wire.MsgCast)
	eid, _ := wire.U32(msg[4])
	x, _ := wire.U16(msg[18])
	y, _ := wire.U16(msg[19])
	if eid != 1 || x != 27*4+2 || y != 31*4+2 || a.castAim.x != 27 || a.castAim.y != 31 {
		t.Fatal("locked landing does not match CAST", eid, x, y, a.castAim)
	}
	// A pursuing monster advances during windup. The flank remains clear.
	s.mobs[0].X--
	n.step()
	if a.x != 24 || a.y != 32 || a.mp != mp || s.mobs[0].HP != 10000 {
		t.Fatal("early movement, charge or damage")
	}
	a.castE = 0
	n.step()
	if a.x != 27 || a.y != 31 || a.stepOffset != 0 || a.moveOrigin() == old || a.mp != mp-cost || a.castNext != row.CD || a.busyUntil != row.Rec {
		t.Fatal("bad landing", a.x, a.y, a.stepOffset, a.moveOrigin(), mp-a.mp, cost, a.castNext, a.busyUntil)
	}
	if s.mobs[0].HP == 10000 || s.mobs[1].HP != 10000 {
		t.Fatal("hit must originate at landing", s.mobs[0].HP, s.mobs[1].HP)
	}
	scene := leapFrame(t, n, wire.MsgScene)
	ox, _ := wire.U16(scene[13])
	oy, _ := wire.U16(scene[14])
	origin, _ := wire.U32(scene[43])
	if x != ox || y != oy || origin != a.moveOrigin() {
		t.Fatal("missing landing acknowledgement", ox, oy, origin)
	}
	fieldMove(t, n, 2, 24, 32, old)
	if len(a.path) != 0 {
		t.Fatal("old path replayed after landing")
	}
	fieldMove(t, n, 2, 24, 32, origin)
	if len(a.path) == 0 {
		t.Fatal("new click blocked after landing")
	}
}

func TestLeapWindupInterruptions(t *testing.T) {
	n := leapFixture(t)
	s, a := n.s, n.act
	for _, mode := range []string{"dead", "removed", "away", "occupied", "warning", "move", "mana"} {
		t.Run(mode, func(t *testing.T) {
			s.mobs = []night.MobActor{leapMob(28, 32)}
			a.mp, a.path = a.maxMP, nil
			origin := a.moveOrigin()
			sendFieldAction(t, n, 1, leapSkill)
			if !a.casting {
				t.Fatal("leap did not start")
			}
			switch mode {
			case "dead":
				s.mobs[0].HP = 0
			case "removed":
				s.mobs = nil
			case "away":
				s.mobs[0].Zone = "other"
			case "occupied":
				s.mobs = append(s.mobs, leapMob(a.castAim.x, a.castAim.y))
			case "warning":
				s.mobs[0].Tactic, s.mobs[0].Wind = night.Web, 3
				s.mobs[0].AimX, s.mobs[0].AimY = a.castAim.x, a.castAim.y
			case "move":
				fieldMove(t, n, 2, 25, 32, origin)
				if a.casting || len(a.path) == 0 {
					t.Fatal("new movement did not take over")
				}
			case "mana":
				a.mp = 0
			}
			mp := a.mp
			a.castE = 0
			n.step()
			if a.casting || a.mp != mp || a.castNext != 0 || a.busyUntil != 0 || a.moveOrigin() != origin || a.x != 24 || a.y != 32 {
				t.Fatal("cancelled leap moved or spent resources", a.x, a.y, a.mp, a.castNext)
			}
		})
	}
}

func TestLeapMissAndLegacyTarget(t *testing.T) {
	n := leapFixture(t)
	s, a := n.s, n.act
	s.mobs = []night.MobActor{leapMob(28, 33)}
	origin := sceneOrigin(t, n)
	fieldMove(t, n, 2, 25, 32, origin)
	for _, eid := range []uint32{0, 1, 500} {
		sendFieldAction(t, n, eid, leapSkill)
		if a.casting || a.mp != a.maxMP || len(a.path) == 0 {
			t.Fatal("invalid leap interrupted a walk", eid)
		}
	}
	s.mobs[0].Y = 32
	sendFieldAction(t, n, 0, leapSkill)
	if !a.casting || a.castTarget != 1 {
		t.Fatal("keyboard did not lock a live enemy")
	}
	s.mobs[0].X = 32
	a.castE = 0
	n.step()
	if a.x != a.castAim.x || a.y != a.castAim.y || a.mp == a.maxMP || a.castNext == 0 || s.mobs[0].HP != 10000 || a.moveOrigin() == origin {
		t.Fatal("ground miss tracked the enemy or refunded the leap")
	}
	leapFrame(t, n, wire.MsgScene)
}

func TestLeapTerrainAndCapability(t *testing.T) {
	n := leapFixture(t)
	s, a := n.s, n.act
	a.pots.HPUntil, a.pots.MPUntil, a.lockerTotal = 42, 51, 1
	for _, tt := range []struct {
		job         int
		field, want bool
	}{{1, true, true}, {1, false, false}, {2, true, false}} {
		a.job = tt.job
		n.offered = contract.SupportedCaps
		if !tt.field {
			n.offered &^= contract.BitFieldUI
		}
		fields, err := wire.Parse(selfBody(n, a, 0))
		if err != nil {
			t.Fatal(err)
		}
		v, ok := u8(wire.FieldMap(fields)[63])
		if ok != tt.field || (v&1 != 0) != tt.want {
			t.Fatal("bad leap capability", tt, ok, v)
		}
	}
	a.job = 1
	grid := &dataspec.TerrainGrid{W: 96, H: 64, Blocked: make([]bool, 96*64)}
	s.pack = &dataspec.NextPack{Terrain: map[string]*dataspec.TerrainGrid{"grassland": grid}}
	if !a.leapRoute(s, 25, 33) || a.leapRoute(s, 24, 32) {
		t.Fatal("open route or stationary leap")
	}
	row, _ := night.SkillOf(leapSkill)
	count := 0
	for x := a.x - 5; x <= a.x+5; x++ {
		for y := a.y - 5; y <= a.y+5; y++ {
			if x == a.x && y == a.y {
				continue
			}
			s.mobs = []night.MobActor{leapMob(x, y)}
			aim, _, ok := s.planLeap(a, 1, row)
			if ok != (cellDistanceSquared(a.x, a.y, x, y) <= 16) {
				t.Fatal("wrong open-ground reach", x, y, ok)
			}
			if ok {
				count++
				if !a.leapRoute(s, aim.x, aim.y) || !leapOpen(s.mobs, a.zoneKey, aim.x, aim.y) || !night.InReach(aim.x-x, aim.y-y, row.R1) {
					t.Fatal("illegal landing", x, y, aim)
				}
			}
		}
	}
	if count != 48 {
		t.Fatal("incorrect number of reachable cells", count)
	}
	grid.Blocked[32*96+25] = true
	if a.leapRoute(s, 25, 33) || a.leapRoute(s, 26, 32) {
		t.Fatal("crossed wall or cut a corner")
	}
	a.x = 14
	if a.leapRoute(s, 13, 32) {
		t.Fatal("entered public camp")
	}
	a.x = 24
	a.layer = 1
	if a.leapRoute(s, 23, 32) {
		t.Fatal("crossed layer")
	}
}

func TestLeapTowerAndAdjacentTarget(t *testing.T) {
	n := leapFixture(t)
	a, s := n.act, n.s
	r := readyTowerClock(t, n, 1)
	a.x, a.y = 24, 10
	s.mobs = []night.MobActor{leapMob(24, 11)}
	private := leapMob(24, 11)
	private.Zone = a.zoneKey
	r.mobs = []night.MobActor{private}
	r.ready = false
	sendFieldAction(t, n, 1, leapSkill)
	if a.casting {
		t.Fatal("crossed unopened tower entrance")
	}
	r.ready = true
	old := a.moveOrigin()
	attackBoss(t, n, 1, leapSkill)
	if a.moveOrigin() == old || a.x == 24 && a.y == 10 || r.mobs[0].HP == private.HP || s.mobs[0].HP != private.HP {
		t.Fatal("an adjacent target must lead to a distinct legal landing and a private hit", a.x, a.y, r.mobs[0].HP, s.mobs[0].HP)
	}
}

func TestLeapNoFreeLanding(t *testing.T) {
	n := leapFixture(t)
	a, s := n.act, n.s
	s.mobs = []night.MobActor{leapMob(26, 32)}
	for y := 31; y <= 33; y++ {
		for x := 25; x <= 27; x++ {
			if x != 26 || y != 32 {
				s.mobs = append(s.mobs, leapMob(x, y))
			}
		}
	}
	sendFieldAction(t, n, 1, leapSkill)
	if a.casting || a.mp != a.maxMP || a.castNext != 0 {
		t.Fatal("leap into an occupied ring")
	}
	s.mobs[1].HP = 0
	attackBoss(t, n, 1, leapSkill)
	count := 0
	for _, m := range s.mobs {
		if m.HP > 0 && m.HP < m.Max {
			count++
		}
	}
	if a.x != 25 || a.y != 31 || count != 3 || s.mobs[0].HP == s.mobs[0].Max {
		t.Fatal("landing on the only free cell must hit nearby enemies", a.x, a.y, count)
	}
}
