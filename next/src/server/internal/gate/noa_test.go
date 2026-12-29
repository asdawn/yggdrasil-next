package gate

import (
	"errors"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/directory"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func templeEntry(t *testing.T, n *nxConn) {
	t.Helper()
	s, a := n.s, n.act
	n.relocate(gateLink{"sands", noaX, noaY + 1})
	if _, ok := route(s.terrain("sands"), 584, 32, noaX, noaY, "sands"); !ok || s.walkable("sands", noaX, noaY-1) {
		t.Fatal("not a reachable edge")
	}
	fs, _ := wire.Parse(sceneBody(n, a, 0))
	if f := wire.FieldMap(fs); f[33].Val != nil || f[41].Val != nil || n.mazeAction(13) == 0 {
		t.Fatal("visible or usable by proximity")
	}
	before := n.offered
	n.offered &^= contract.BitMaze
	if n.enterTemple(moveStep{x: noaX, y: noaY}) {
		t.Fatal("unsupported client trapped")
	}
	n.offered = before
	a.path = []moveStep{{x: noaX, y: noaY, cost: stepMilli}}
	n.step()
	if a.mapKey != noaMap || a.zoneKey != noaZone || a.x != mazeStartX || a.y != mazeStartY || a.wireMap() != "maze" {
		t.Fatal("hidden seam", a.mapKey, a.x, a.y)
	}
	for _, p := range [][2]int{{hydraX, hydraY}, {mazeGoalX, mazeGoalY}} {
		if _, ok := route(s.terrain(noaMap), a.x, a.y, p[0], p[1], noaMap); !ok {
			t.Fatal("unreachable", p)
		}
	}
	fs, _ = wire.Parse(sceneBody(n, a, 0))
	f := wire.FieldMap(fs)
	mask, _ := wire.Str(f[38])
	if v, _ := u8(f[41]); v != 1 || mask != s.pack.Temple.Mask || f[33].Val != nil {
		t.Fatal("wrong hall")
	}
}

func TestTempleReturnWithExistingBlessing(t *testing.T) {
	_, db, players := mazeFixture(t)
	n := players[0]
	if err := db.BlessNoa([]int64{n.act.cid}); err != nil {
		t.Fatal(err)
	}
	templeEntry(t, n)
	checkPrivateHint(t, n, 1, "Noa Titan", "你已有祝福")
	n.s.mazeRev.Add(1)
	n.syncMaze()
	checkPrivateHint(t, n, 0, "Noa Titan", "")
}

func TestTempleGuidance(t *testing.T) {
	hero, ordinary := heroFieldFixture(t)
	s := hero.s
	for _, n := range []*nxConn{ordinary, hero} {
		templeEntry(t, n)
		checkPrivateHint(t, n, 1, "Noa Titan", "九格毒潮")
		n.writeSnapshot()
		checkPrivateHint(t, n, 0, "Noa Titan", "")
		n.act.x, n.act.y = hydraX, hydraY-1
	}
	attack := func(n *nxConn) landHit { return s.strikeOne(n.act, night.B, 0, false, s.hydraEID) }
	if attack(ordinary).dmg <= 0 {
		t.Fatal("helper")
	}
	s.mobs[s.hydraEID-1].HP = 1
	if !attack(hero).killed {
		t.Fatal("guardian survived")
	}

	for _, n := range []*nxConn{ordinary, hero} {
		n.syncMaze()
		want := "可转为无职"
		if n == hero {
			want = "英灵保留自身的职业"
		}
		checkPrivateHint(t, n, 1, "Noa Titan", want)
		if n.mazeAction(14) != 0 {
			t.Fatal("return")
		}
		templeEntry(t, n)
		want = "你已有祝福"
		if n == hero {
			want = "英灵已获祝福"
		}
		checkPrivateHint(t, n, 1, "Noa Titan", want)
		n.act.x, n.act.y = mazeGoalX, mazeGoalY
	}
	if hero.mazeAction(15) != contract.CodeUnmet || ordinary.mazeAction(15) != 0 {
		t.Fatal("job gating")
	}
	checkPrivateHint(t, hero, 0, "Noa Titan", "")
	checkPrivateHint(t, ordinary, 1, "Noa Titan", "经验和熟练度按一成获得")
	if ordinary.mazeAction(14) != 0 {
		t.Fatal("leave")
	}
	templeEntry(t, ordinary)
	checkPrivateHint(t, ordinary, 1, "Noa Titan", "副手仍限原职业")
	ordinary.writeSnapshot()
	checkPrivateHint(t, ordinary, 0, "Noa Titan", "")
}

func TestNoaTemple(t *testing.T) {
	s, db, players := mazeFixture(t)
	n, other := players[0], players[1]
	a := n.act
	before := len(s.mobs)
	templeEntry(t, n)
	templeEntry(t, other)
	if len(s.mobs) != before+1 || len(s.mazes) != 0 {
		t.Fatal("duplicate guardian or public portal")
	}
	boss := &s.mobs[s.hydraEID-1]
	if !boss.Elite || boss.Name != "九头蛇" || boss.Tactic != night.Hydra || boss.Max <= atlas.Bosses[4].spawn().Max {
		t.Fatal(boss)
	}
	a.x, a.y = mazeGoalX, mazeGoalY
	if n.mazeAction(15) != contract.CodeUnmet || n.mazeAction(13) == 0 {
		t.Fatal("bypassed blessing")
	}
	a.x, a.y = hydraX, hydraY-1
	other.act.x, other.act.y = hydraX+1, hydraY
	attack := func(p *nxConn) landHit { return s.strikeOne(p.act, night.B, 0, false, s.hydraEID) }
	if attack(other).dmg <= 0 {
		t.Fatal("helper")
	}
	boss.HP = 1
	db.Hook = func() error { return errors.New("rollback") }
	if attack(n).killed || boss.HP != 1 {
		t.Fatal("kill survived rollback")
	}
	db.Hook = nil
	if !attack(n).killed || attack(n).killed {
		t.Fatal("expected one kill")
	}
	for _, c := range players {
		c.syncMaze()
		p, err := db.Person(c.act.cid)
		if err != nil || p.Noa != progress.NoaBlessed || c.act.training.Noa != p.Noa || p.MapKey != "sands" || p.X != noaX || p.Y != noaY {
			t.Fatal("blessing/return address", p, err)
		}
	}
	if n.mazeAction(15) != contract.CodeRange || n.mazeAction(14) != 0 || a.mapKey != "sands" || a.x != noaX || a.y != noaY {
		t.Fatal("return")
	}
	n.step()
	if a.mapKey != "sands" {
		t.Fatal("re-entry loop")
	}
	templeEntry(t, n)
	a.x, a.y = mazeGoalX, mazeGoalY
	db.Hook = func() error { return errors.New("rollback") }
	if n.mazeAction(15) == 0 || a.jobless() {
		t.Fatal("uncommitted job change")
	}
	db.Hook = nil
	var choice wire.Builder
	choice.U32(1, a.scene)
	choice.U32(2, a.seq+1)
	choice.U32(3, 0)
	choice.U8(4, 15)
	body, _ := choice.Bytes()
	n.onInteract(body)
	if !a.jobless() || n.mazeAction(15) != contract.CodeClaimed {
		t.Fatal("conversion")
	}
	if p, err := db.Person(a.cid); err != nil || p.Noa != progress.Jobless || p.Job != 1 {
		t.Fatal(p, err)
	}
	if a.equipJob(1003001) != 2 || other.act.equipJob(1003001) != 1 || a.equipJob(1090001) != 1 {
		t.Fatal("weapon restrictions")
	}
	if axes, _ := a.naked(12); axes != (progress.Axes{21, 21, 21, 21}) {
		t.Fatal(axes)
	}
	if !a.knows(101) || a.knows(106) {
		t.Fatal("skill gates")
	}
	if t2, err := db.Training(other.act.cid); err != nil || t2.Noa != progress.NoaBlessed {
		t.Fatal("changed another character")
	}
}

func TestJoblessWeaponReach(t *testing.T) {
	s, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	if err := db.BlessNoa([]int64{a.cid}); err != nil {
		t.Fatal(err)
	}
	if err := db.ChooseJobless(a.cid); err != nil {
		t.Fatal(err)
	}
	tr, err := db.Train(a.cid, progress.Reward{XP: 10 * progress.Total(10)})
	if err != nil {
		t.Fatal(err)
	}
	a.setTraining(tr)
	a.x, a.y = 24, 32
	if !a.jobless() || a.job != 1 || a.level != 10 {
		t.Fatal("converted warrior", a.job, a.training)
	}
	for _, tc := range []struct{ tpl, reach int }{{1002010, 6}, {1003010, 5}, {1001010, 1}} {
		if _, err := db.GiveDrop(a.cid, tc.tpl, 0, 1, 0); err != nil {
			t.Fatal(err)
		}
		n.loadPurse(a.cid)
		items, err := db.Holdings(a.cid)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range items {
			if h.Container == nxstore.BoxBag && h.Tpl == tc.tpl {
				n.onItem(itemMoveRequest(t, a, h, 2, nxstore.BoxEquip, 1))
				break
			}
		}
		if a.mainTemplate != tc.tpl {
			t.Fatalf("requested %d got %d", tc.tpl, a.mainTemplate)
		}
		s.mobs = []night.MobActor{leapMob(a.x+tc.reach+1, a.y)}
		a.swing = night.Swing{}
		if _, ok := s.aim(a, 1, 0); ok || s.strikeOne(a, night.B, 0, true, 1).dmg != 0 || a.swing.Ready {
			t.Fatalf("template %d fired outside reach", tc.tpl)
		}
		s.mobs[0].X--
		if _, ok := s.aim(a, 1, 0); !ok {
			t.Fatalf("template %d cannot aim at %d", tc.tpl, tc.reach)
		}
		if h := s.strikeOne(a, night.B, 0, true, 1); h.dmg <= 0 || h.eid != 1 || a.swing.Interval != 20 {
			t.Fatalf("template %d hit %+v swing %+v", tc.tpl, h, a.swing)
		}
		s.mobs[0] = leapMob(a.x+3, a.y)
		if !s.canHit(a, &s.mobs[0], 3000) || s.canHit(a, &s.mobs[0], 2000) {
			t.Fatalf("template %d affected skill reach", tc.tpl)
		}
	}
}

func TestNoaRoster(t *testing.T) {
	n := &nxConn{offered: contract.SupportedCaps, out: make(chan []byte, 1)}
	for _, state := range []byte{0, progress.NoaBlessed, progress.Jobless} {
		n.sendPerson(0, directory.Outcome{People: []nxstore.Person{{CID: 1, Job: 3, Noa: state}}})
		frame, _, err := wire.Decode(<-n.out)
		if err != nil {
			t.Fatal(err)
		}
		fields, err := wire.Parse(frame.Body)
		f := wire.FieldMap(fields)
		if err != nil || len(fields) != len(f) {
			t.Fatal("invalid or overlapping roster fields", err)
		}
		if v, _ := u8(f[23]); v != state {
			t.Fatal(v, state)
		}
		if job, _ := wire.U32(f[14]); job != 3 {
			t.Fatal("appearance and school changed")
		}
	}
}

func TestHydraVenom(t *testing.T) {
	s, _, players := mazeFixture(t)
	templeEntry(t, players[0])
	templeEntry(t, players[1])
	m := &s.mobs[s.hydraEID-1]
	for _, n := range players {
		n.act.x, n.act.y = hydraX, hydraY+1
		n.act.hp, n.act.maxHP = 10000, 10000
	}
	s.stepMobs()
	if m.Wind != 32 {
		t.Fatal("no warning", m.Wind)
	}
	players[0].act.x += 2
	players[1].act.x++
	for m.Wind > 0 {
		s.stepMobs()
	}
	if players[0].act.hp != 10000 || players[1].act.hp >= 10000 {
		t.Fatal("locked area")
	}
	hp := players[1].act.hp
	m.Next, m.HP = 0, m.Max/2
	s.stepMobs()
	if m.Wind != 22 || players[1].act.hp != hp {
		t.Fatal("second phase", m.Wind)
	}
}

func TestTempleNoCreditForBystander(t *testing.T) {
	s, db, players := mazeFixture(t)
	for _, n := range players {
		templeEntry(t, n)
	}
	n := players[0]
	a := n.act
	training, err := db.Train(a.cid, progress.Reward{XP: progress.Total(hydraLevel)})
	if err != nil {
		t.Fatal(err)
	}
	a.setTraining(training)
	a.x, a.y = hydraX, hydraY-1
	m := &s.mobs[s.hydraEID-1]
	// Exercise the full basic-attack, wear, XP, loot and snapshot path.
	// The fixture has a stopped clock, so age each previous swing by one second.
	for m.HP > 0 {
		var action wire.Builder
		action.U32(1, a.scene)
		action.U32(2, a.seq+1)
		action.U32(3, 0)
		action.U8(4, 1)
		action.U8(5, 1)
		action.U8(6, 0)
		action.U32(7, 0)
		action.U8(8, 0)
		action.U32(9, s.hydraEID)
		action.U16(10, 0)
		action.U16(11, 0)
		body, _ := action.Bytes()
		before := m.HP
		a.swing.Began -= contract.TickHz
		n.onAction(body)
		if m.HP >= before {
			t.Fatal("attack failed", before)
		}
		for len(n.out) > 0 {
			<-n.out
		}
	}
	if a.training.Noa != progress.NoaBlessed || a.training.XP != progress.FieldXP(hydraLevel, hydraLevel, true) || a.advances != 0 {
		t.Fatal("unexpected settlement", a.training, a.advances)
	}
	if v, _ := db.Training(players[1].act.cid); v.Noa != 0 {
		t.Fatal("bystander")
	}
	m.DeadAt = -1000
	for _, c := range players {
		c.mazeAction(14)
	}
	s.stepMobs()
	if m.HP != m.Max {
		t.Fatal("guardian failed to return")
	}
}
