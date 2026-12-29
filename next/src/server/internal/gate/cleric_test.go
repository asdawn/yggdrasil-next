package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func clericParty(t *testing.T) (*nxConn, *nxConn, *nxConn) {
	t.Helper()
	s, db, peers := mazeFixture(t)
	acc, err := db.Register("healer", nxstore.HashPass("test"))
	if err != nil {
		t.Fatal(err)
	}
	op := make([]byte, 16)
	op[0] = 13
	person, err := db.CreatePerson(acc.AID, op, op, nxstore.Person{Name: "healer", Track: contract.TrackNormal, Look: 4, Sex: 2, Job: 4, Level: 1, MapKey: "grassland"}, 1004001, 1)
	if err != nil {
		t.Fatal(err)
	}
	cid := person.CID
	if _, err = db.Train(cid, progress.Reward{XP: progress.Total(160)}); err != nil {
		t.Fatal(err)
	}
	if err = db.SaveTrail(cid, 10, 5, 61); err != nil {
		t.Fatal(err)
	}
	if err = db.SavePlace(cid, "grassland", 24, 32, 0, 0); err != nil {
		t.Fatal(err)
	}
	out, err := s.dir.Select(acc.AID, cid, 0, false, 3)
	if err != nil || !out.OK {
		t.Fatal("select", out, err)
	}
	n := &nxConn{s: s, aid: acc.AID, conn: 3, offered: contract.SupportedCaps, out: make(chan []byte, 2000)}
	s.conns[3] = n
	n.beginPlay(out)
	n.mu.Lock()
	n.stopTickLocked()
	n.mu.Unlock()
	a := n.act
	if a.job != 4 || learnedMask(a) != 63 || a.x != 24 || a.y != 32 {
		t.Fatal("bad cleric", a.x, a.y, a.level, learnedMask(a))
	}
	for _, c := range peers {
		b := c.act
		tr, err := db.Train(b.cid, progress.Reward{XP: progress.Total(120)})
		if err != nil {
			t.Fatal(err)
		}
		b.setTraining(tr)
		b.x, b.y = 30, 32
		b.hp = b.maxHP / 2
		c.noteLocked()
		c.writeSnapshot()
	}
	join := func(who *actor, verb byte, id int64) {
		if _, code := s.parties.act(who.cid, who.name, verb, id); code != 0 {
			t.Fatal("join", code)
		}
	}
	join(a, 1, 0)
	join(a, 2, peers[0].act.cid)
	join(peers[0].act, 3, 0)
	s.mobs = []night.MobActor{leapMob(25, 32), leapMob(25, 33)}
	for i := range s.mobs {
		s.mobs[i].HP, s.mobs[i].Max = 1000000, 1000000
	}
	return n, peers[0], peers[1]
}

func clericCast(t *testing.T, n *nxConn, id int, target uint32) {
	t.Helper()
	for _, conn := range n.s.conns {
		for len(conn.out) > 0 {
			<-conn.out
		}
	}
	a := n.act
	a.castNext, a.busyUntil = 0, 0
	sendFieldAction(t, n, target, uint32(id))
	if !a.casting || a.castSkill != id {
		t.Fatal("windup", id)
	}
	a.castE = 0
	n.step()
}

func lastClericSelf(t *testing.T, n *nxConn) map[byte]wire.Field {
	t.Helper()
	var self map[byte]wire.Field
	for len(n.out) > 0 {
		f, _, err := wire.Decode(<-n.out)
		if err != nil {
			t.Fatal(err)
		}
		if f.ID == wire.MsgSelf {
			fs, err := wire.Parse(f.Body)
			if err != nil {
				t.Fatal(err)
			}
			self = wire.FieldMap(fs)
		}
	}
	return self
}

func expectClericSelf(t *testing.T, n *nxConn, expected bool) {
	t.Helper()
	f := lastClericSelf(t, n)
	if !expected {
		if f != nil {
			t.Fatal("unexpected support update", n.act.cid)
		}
		return
	}
	a := n.act
	points, has := u8(f[57])
	shield, ok := wire.U32(f[58])
	hp, _ := wire.U32(f[17])
	bits, _ := u8(f[63])
	if f == nil || !has || !ok || int(points) != a.charge || int(shield) != a.barrier || int(hp) != a.hp || (bits&32 != 0) != (a.job == 4) {
		t.Fatal("missing or stale self", a.cid, bits, points, a.charge, shield, a.barrier, hp, a.hp)
	}
}

func TestClericSixSkills(t *testing.T) {
	n, peer, bystander := clericParty(t)
	a, b, c := n.act, peer.act, bystander.act
	// Expected percentages use the receiver's own maximum health. No
	// player can be counted twice, even with multiple targets or pulses.
	for _, tc := range []struct{ id, points, selfHP, selfShield, peerHP, peerShield int }{
		{401, 4, 2, 0, 0, 0}, {402, 4, 2, 10, 2, 5}, {403, 4, 2, 0, 2, 0},
		{404, 4, 2, 10, 0, 10}, {405, 4, 6, 0, 6, 0}, {406, 0, 8, 0, 8, 5},
	} {
		a.hp, a.mp, a.barrier, a.charge = a.maxHP/2, a.maxMP, 0, 3
		b.hp, b.barrier = b.maxHP/2, 0
		hp, bhp, chp, practice := a.hp, b.hp, c.hp, a.training.Skills[tc.id-401]
		row, _ := night.SkillOf(tc.id)
		wantMP := a.maxMP - a.skillCost(row)
		if tc.id == 403 {
			wantMP += a.maxMP / 30
		}
		clericCast(t, n, tc.id, 1)
		if a.charge != tc.points || a.hp != hp+a.maxHP*tc.selfHP/100 || a.barrier != a.maxHP*tc.selfShield/100 || a.mp != wantMP {
			t.Errorf("caster %d: energy %d hp %d shield %d mana %d", tc.id, a.charge, a.hp-hp, a.barrier, a.mp)
		}
		if b.hp != bhp+b.maxHP*tc.peerHP/100 || b.barrier != b.maxHP*tc.peerShield/100 || c.hp != chp || c.barrier != 0 {
			t.Errorf("party %d: hp %d shield %d bystander %d", tc.id, b.hp-bhp, b.barrier, c.hp-chp)
		}
		expectClericSelf(t, n, true)
		expectClericSelf(t, peer, tc.peerHP > 0 || tc.peerShield > 0)
		expectClericSelf(t, bystander, false)
		if tc.id == 403 {
			if len(a.segs) != 1 || a.segs[0].at != 6 {
				t.Fatal("missing second pulse")
			}
			a.segs[0].at = 0
			n.step()
			if a.charge != 4 || a.mp != wantMP || a.hp != hp+a.maxHP*2/100 || b.hp != bhp+b.maxHP*2/100 {
				t.Fatal("water counted twice")
			}
			expectClericSelf(t, peer, false)
		}
		if a.training.Skills[tc.id-401] != practice+1 {
			t.Fatal("wrong practice", tc.id)
		}
	}
}

func TestClericPartyAssist(t *testing.T) {
	n, first, second := clericParty(t)
	a, b, c := n.act, first.act, second.act
	if _, code := n.s.parties.act(a.cid, a.name, 2, c.cid); code != 0 {
		t.Fatal("invite", code)
	}
	if _, code := n.s.parties.act(c.cid, c.name, 3, 0); code != 0 {
		t.Fatal("accept", code)
	}
	for _, id := range []int{403, 405} {
		for _, points := range []int{0, 4, 5} {
			a.hp, a.mp, a.charge = a.maxHP, a.maxMP, points
			b.hp, c.hp = b.maxHP/2, c.maxHP/2
			b.x, b.y = a.x+6, a.y+6
			c.x, c.y = a.x-3, a.y
			clericCast(t, n, id, 1)
			if a.charge != min(5, points+1) || b.hp <= b.maxHP/2 || c.hp <= c.maxHP/2 {
				t.Fatal("multiple peers", id, points, a.charge, b.hp, c.hp)
			}
			expectClericSelf(t, n, true)
			expectClericSelf(t, first, true)
			expectClericSelf(t, second, true)
			if id == 403 {
				a.segs[0].at = 0
				n.step()
				if a.charge != min(5, points+1) {
					t.Fatal("second pulse paid again")
				}
			}
		}
	}
	a.charge = 2
	b.hp, c.hp = b.maxHP, c.maxHP
	clericCast(t, n, 405, 1)
	if a.charge != 2 {
		t.Fatal("overhealing grants energy")
	}
	expectClericSelf(t, first, false)
	expectClericSelf(t, second, false)
	b.hp = b.maxHP / 2
	b.x = a.x + 7
	for _, mode := range []string{"outside", "zone", "tower", "dead", "road"} {
		x, zone, hp := b.x, b.zoneKey, b.hp
		if mode != "outside" {
			b.x = a.x + 1
		}
		switch mode {
		case "zone":
			b.zoneKey = "grassland.quarry"
		case "tower":
			b.climb = &towerRun{number: 1}
		case "dead":
			b.hp = 0
		case "road":
			first.roadID = 1
		}
		before := b.hp
		clericCast(t, n, 405, 1)
		if a.charge != 2 || b.hp != before {
			t.Error("ineligible", mode, a.charge, b.hp, before)
		}
		expectClericSelf(t, first, false)
		b.x, b.zoneKey, b.hp, b.climb = x, zone, hp, nil
		first.roadID = 0
	}
}

func TestClericCommitAndMiss(t *testing.T) {
	n, peer, _ := clericParty(t)
	a, b := n.act, peer.act
	a.charge = 3
	hp, bhp, mp := a.hp, b.hp, a.mp
	sendFieldAction(t, n, 1, 406)
	if !a.casting || a.charge != 3 || a.castE != 6 || a.mp != mp {
		t.Fatal("windup charged energy early")
	}
	n.s.mobs = nil
	a.castE = 0
	n.step()
	if a.charge != 3 || a.mp != mp || a.castNext != 0 {
		t.Fatal("cancelled blessing spent resources")
	}
	// Legacy untargeted cast commits, then has no enemy in the area.
	clericCast(t, n, 406, 0)
	if a.charge != 0 || a.castNext != 92 || a.mp >= mp || a.hp != hp || b.hp != bhp || b.barrier != 0 {
		t.Fatal("miss did not consume exactly once", a.charge, a.castNext, a.mp, a.hp, b.hp)
	}
	expectClericSelf(t, n, true)
	expectClericSelf(t, peer, false)
	n.s.mobs = []night.MobActor{leapMob(25, 32)}
	a.hp, a.charge = a.maxHP/2, 1
	hp = a.hp
	a.castNext, a.busyUntil = 0, 0
	sendFieldAction(t, n, 1, 406)
	a.charge = 5 // test the release boundary independently of windup
	a.castE = 0
	n.step()
	if a.charge != 0 || a.hp != hp+a.maxHP*12/100 || b.hp != bhp+b.maxHP*12/100 {
		t.Fatal("wrong commitment energy", a.charge, a.hp-hp, b.hp-bhp)
	}
	b.barrier = b.maxHP / 3
	clericCast(t, n, 406, 1)
	if b.barrier != b.maxHP/3 || a.charge != 0 {
		t.Fatal("zero-point cast replaced stronger protection")
	}
}

func TestClericLatePulseAndLegacy(t *testing.T) {
	n, peer, _ := clericParty(t)
	a, b := n.act, peer.act
	a.hp, a.charge = a.maxHP, 2
	before := b.hp
	n.s.mobs = nil
	clericCast(t, n, 403, 0)
	if len(a.segs) != 1 || a.charge != 2 || b.hp != before || a.training.Skills[2] != 0 {
		t.Fatal("empty first pulse paid")
	}
	n.s.mobs = []night.MobActor{leapMob(25, 32)}
	a.segs[0].at = 0
	n.step()
	if a.charge != 3 || b.hp != before+b.maxHP*2/100 || a.training.Skills[2] != 1 {
		t.Fatal("second pulse did not pay", a.charge, b.hp, a.training)
	}
	expectClericSelf(t, n, true)
	expectClericSelf(t, peer, true)
	n.offered &^= contract.BitFieldUI
	peer.offered &^= contract.BitFieldUI
	before = b.hp
	clericCast(t, n, 405, 1)
	if a.charge != 4 || b.hp != before+b.maxHP*6/100 {
		t.Fatal("legacy party missed healing")
	}
	for _, c := range []*nxConn{n, peer} {
		fields := lastClericSelf(t, c)
		if fields == nil || fields[57].Val != nil || fields[58].Val != nil || fields[63].Val != nil {
			t.Fatal("field extensions without negotiated UI")
		}
	}
}

func TestClericMembershipAtImpact(t *testing.T) {
	n, peer, _ := clericParty(t)
	a, b := n.act, peer.act
	a.hp, a.charge = a.maxHP, 2
	clericCast(t, n, 405, 1)
	expectClericSelf(t, n, true)
	// The test clock is stopped. Request the next party update window.
	a.partyNext = 0
	n.syncPartyVitals()
	found := false
	for len(n.out) > 0 {
		msg := leapFrame(t, n, wire.MsgMember)
		if cid, _ := qOf(msg, 7); cid == b.cid {
			hp, _ := wire.U32(msg[18])
			if int(hp) != b.hp {
				t.Fatal("party bars differ", hp, b.hp)
			}
			found = true
		}
	}
	if !found {
		t.Fatal("healed peer absent from next party update")
	}
	a.castNext, a.busyUntil = 0, 0
	sendFieldAction(t, n, 1, 403)
	if !a.casting {
		t.Fatal("missing cast")
	}
	if _, code := n.s.parties.act(b.cid, b.name, 5, 0); code != 0 {
		t.Fatal("leave", code)
	}
	before := b.hp
	a.castE = 0
	n.step()
	if b.hp != before || a.charge != 3 {
		t.Fatal("former member received support", a.charge, b.hp, before)
	}
}

// Split the tick at the same unlock as nxConn.step. A packet fanout
// or a busy teammate can delay delivery after the successful hit.
func TestClericImpactEligibility(t *testing.T) {
	for _, condition := range []string{"present", "join during windup", "join after hit", "walk in", "change map", "return from road", "walk out", "leave party", "reform party"} {
		t.Run(condition, func(t *testing.T) {
			n, peer, other := clericParty(t)
			a := n.act
			a.hp, a.charge = a.maxHP, 2
			if condition == "join during windup" || condition == "join after hit" {
				peer.act.hp = peer.act.maxHP
				peer = other
			}
			b := peer.act
			team := func(who *actor, verb byte, target int64) {
				t.Helper()
				if _, code := n.s.parties.act(who.cid, who.name, verb, target); code != 0 {
					t.Fatal(verb, code)
				}
			}
			join := func() { team(a, 2, b.cid); team(b, 3, 0) }
			switch condition {
			case "walk in":
				b.x = a.x + 7
			case "change map":
				b.mapKey, b.zoneKey = "cave", "cave.well"
			case "return from road":
				peer.roadID = 2
			}
			peer.noteLocked()
			before, mp := b.hp, a.mp
			sendFieldAction(t, n, 1, 405)
			if !a.casting {
				t.Fatal("windup")
			}
			if condition == "join during windup" {
				join()
			}
			n.mu.Lock()
			a.castE = 0
			_, side := n.stepCastLocked(0)
			n.mu.Unlock()
			if a.mp >= mp || a.training.Skills[4] != 1 || a.charge != 2 || b.hp != before {
				t.Fatal("wrong commitment", a.mp, mp, a.charge, b.hp, before)
			}
			switch condition {
			case "join after hit":
				join()
			case "walk in":
				b.x = a.x + 6
			case "walk out":
				b.x = a.x + 7
			case "change map":
				b.mapKey, b.zoneKey = a.mapKey, a.zoneKey
			case "return from road":
				peer.roadID = 0
			case "leave party":
				team(b, 5, 0)
			case "reform party":
				team(b, 5, 0)
				team(a, 5, 0)
				joinBossParty(t, n.s, a, b)
			}
			peer.noteLocked()
			n.blessPeers(side.blessing)
			want, charge := before, 2
			if condition == "present" || condition == "join during windup" {
				want += b.maxHP * 6 / 100
				charge++
			}
			if b.hp != want || a.charge != charge {
				t.Fatalf("hp %d→%d want %d, charge %d want %d", before, b.hp, want, a.charge, charge)
			}
		})
	}
}

func TestClericSupportAtFirstHit(t *testing.T) {
	n, peer, _ := clericParty(t)
	a, b := n.act, peer.act
	a.hp, a.charge = a.maxHP-1, 2
	before := b.hp
	clericCast(t, n, 405, 1)
	if a.hp != a.maxHP || a.charge != 3 || b.hp <= before {
		t.Fatal("self and party healing must grant only one point", a.hp, a.charge, b.hp)
	}
	// A late arrival cannot receive the shield either.
	a.castNext, a.busyUntil = 0, 0
	b.x = a.x + 7
	peer.noteLocked()
	sendFieldAction(t, n, 1, 402)
	if !a.casting {
		t.Fatal("missing shield cast")
	}
	n.mu.Lock()
	a.castE = 0
	_, side := n.stepCastLocked(0)
	n.mu.Unlock()
	before = b.hp
	b.x = a.x + 6
	peer.noteLocked()
	n.blessPeers(side.blessing)
	if a.barrier == 0 || a.charge != 4 || b.hp != before || b.barrier != 0 {
		t.Fatal("late shield", a.charge, a.barrier, b.hp, b.barrier)
	}
}

func TestClericAssistTakeover(t *testing.T) {
	n, peer, _ := clericParty(t)
	a := n.act
	a.charge, a.hp = 2, a.maxHP
	clericCast(t, n, 402, 1)
	if a.charge != 3 || a.barrier == 0 || peer.act.barrier == 0 {
		t.Fatal("expected active shields")
	}
	pending := a.blessingFor(405, strikePower{})
	next := &nxConn{s: n.s, aid: n.aid, conn: 4, offered: n.offered, out: make(chan []byte, 2000)}
	n.s.track(next)
	var req wire.Builder
	req.Q(2, 0)
	req.Q(4, a.cid)
	req.U8(6, 1)
	body, err := req.Bytes()
	if err != nil || !next.selectPlayer(body) {
		t.Fatal("takeover failed", err)
	}
	next.mu.Lock()
	next.stopTickLocked()
	next.mu.Unlock()
	n.creditAssist(pending)
	next.creditAssist(pending)
	if n.act != nil || next.act == nil || next.act.charge != 0 || next.act.barrier != 0 || next.act.mp != a.mp {
		t.Fatal("takeover leaked energy, shield or replenished mana")
	}
	expectClericSelf(t, next, true)
}
