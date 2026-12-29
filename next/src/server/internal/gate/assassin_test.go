package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func assassinAtFarm(t *testing.T) *nxConn {
	t.Helper()
	s, db, _ := mazeFixture(t)
	acc, err := db.Register("shadow", nxstore.HashPass("test"))
	if err != nil {
		t.Fatal(err)
	}
	op := make([]byte, 16)
	op[0] = 3
	person, err := db.CreatePerson(acc.AID, op, op, nxstore.Person{Name: "shadow", Track: contract.TrackNormal, Look: 1, Sex: 1, Job: 5, Level: 1, MapKey: "grassland"}, 1005001, 1)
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
		t.Fatal("select", err, out)
	}
	n := &nxConn{s: s, aid: acc.AID, conn: 3, offered: contract.SupportedCaps, out: make(chan []byte, 2000)}
	s.conns[3] = n
	n.beginPlay(out)
	n.mu.Lock()
	n.stopTickLocked()
	n.mu.Unlock()
	a := n.act
	if a.level != 160 || a.job != 5 || a.sex != 1 || learnedMask(a) != 63 || a.x != 24 || a.y != 32 {
		t.Fatal("template", a.level, a.job, a.sex, learnedMask(a), a.x, a.y)
	}
	a.hp = a.maxHP / 2
	return n
}

func assassinFixture(t *testing.T) *nxConn {
	t.Helper()
	n := assassinAtFarm(t)
	s := n.s
	s.mobs = []night.MobActor{leapMob(25, 32), leapMob(25, 33)}
	for i := range s.mobs {
		s.mobs[i].HP, s.mobs[i].Max = 1000000, 1000000
	}
	return n
}

// Test clock is stopped. Skip the shared cooldown between separate actions
// but resolve every committed segment through the server's own hit path.
func startComboAction(t *testing.T, n *nxConn, id int, target uint32) {
	t.Helper()
	a := n.act
	a.castNext, a.busyUntil = 0, 0
	sendFieldAction(t, n, target, uint32(id))
	if !a.casting || a.castSkill != id {
		t.Fatal("no windup", id)
	}
}

func TestAssassinMissAndLateHit(t *testing.T) {
	n := assassinFixture(t)
	a := n.act
	a.charge, a.lastSkill = 4, 501
	hp, mp := a.hp, a.mp
	startComboAction(t, n, 506, 1)
	n.s.mobs = nil
	n.stepCastLocked(a.castE)
	if a.charge != 4 || a.lastSkill != 501 || a.mp != mp || a.castNext != 0 || len(a.segs) != 0 {
		t.Fatal("invalidated target spent resources")
	}
	// A legacy auto-aim cast with no reachable foes can commit but misses.
	startComboAction(t, n, 502, 0)
	n.stepCastLocked(a.castE)
	if a.charge != 4 || a.lastSkill != 501 || a.mp >= mp || a.barrier != 0 {
		t.Fatal("empty smoke earned resources")
	}
	for _, id := range []int{505, 506} {
		a.charge, a.lastSkill = 4, 501
		startComboAction(t, n, id, 0)
		n.stepCastLocked(a.castE)
		if a.charge != 0 || a.lastSkill != 0 || a.hp != hp || a.shieldTotal(0) != 0 || a.castTrained {
			t.Fatal("missed finisher", id)
		}
		if id == 506 {
			if len(a.segs) != 1 {
				t.Fatal("second hit not queued")
			}
			seg := a.segs[0]
			if seg.power.spent != 4 || seg.coeff != 12200*124/100 {
				t.Fatal("commitment not saved", seg)
			}
			n.stepCastLocked(seg.at)
			if a.hp != hp || a.shieldTotal(seg.at) != 0 || a.castTrained {
				t.Fatal("second miss gave a reward")
			}
		}
	}
	// Late first hit: the power and points still belong to the original cast.
	a.charge, a.lastSkill = 2, 502
	startComboAction(t, n, 506, 0)
	n.stepCastLocked(a.castE)
	seg := a.segs[0]
	n.s.mobs = []night.MobActor{leapMob(a.x+1, a.y)}
	a.weaponBonus += 1500
	n.stepCastLocked(seg.at)
	if !a.castTrained || a.hp != hp+a.maxHP*2/100 || a.sheath.left != seg.power.attack*36/100 || a.sheath.until != seg.at+50 {
		t.Fatal("late hit", a.hp, a.sheath, seg.power)
	}
}

func TestAssassinTimedShield(t *testing.T) {
	n := assassinFixture(t)
	a := n.act
	a.charge, a.lastSkill, a.barrier = 5, 504, 30
	hp := a.hp
	attack, _ := a.attack()
	startComboAction(t, n, 506, 1)
	n.stepCastLocked(a.castE)
	want := attack * 90 / 100
	paid := a.maxHP * 5 / 100
	if a.charge != 0 || a.lastSkill != 0 || a.hp != hp+paid || a.sheath.left != want || a.barrier != 30 || a.sheath.until != a.castE+50 {
		t.Fatal("first hit", a.hp, a.sheath, a.barrier)
	}
	if a.shieldTotal(a.castE+49) != 30+want || a.shieldTotal(a.castE+50) != 30 {
		t.Fatal("shield window")
	}
	if dmg := a.runicHit(1, a.castE); dmg != 0 || a.barrier != 30 || a.sheath.left != want-1 {
		t.Fatal("shield priority")
	}
	n.stepCastLocked(a.castE + 5)
	if a.hp != hp+paid || a.sheath.left != want-1 || a.sheath.until != a.castE+50 {
		t.Fatal("second hit refreshed effect")
	}
	a.sheath.grant(a.castE+10, 1)
	if a.sheath.until != a.castE+50 {
		t.Fatal("weaker shield renewed stronger")
	}
	// The fixture clock is frozen. Advance the deadline to the current tick.
	for len(n.out) > 0 {
		<-n.out
	}
	a.sheath.until = 0
	before := a.batch
	n.step()
	if a.batch != before+1 || a.sheath.left != 0 {
		t.Fatal("idle expiry did not refresh")
	}
	fields := leapFrame(t, n, wire.MsgSelf)
	shield, _ := wire.U32(fields[58])
	if shield != 30 {
		t.Fatal("expiry removed smoke or priest shield", shield)
	}
	n.step()
	if a.batch != before+1 {
		t.Fatal("repeated expiry")
	}
	a.sheath.grant(100, 50)
	if got := a.runicHit(40, 150); got != 10 || a.barrier != 0 {
		t.Fatal("expired shield absorbed hit", got)
	}
	a.sheath.grant(151, 50)
	a.charge, a.lastSkill = 3, 502
	a.resetFieldMotion()
	if a.shieldTotal(151) != 0 || a.charge != 0 || a.lastSkill != 0 {
		t.Fatal("return kept attack resources")
	}
}

func TestAssassinFinishersAtLowCharge(t *testing.T) {
	n := assassinFixture(t)
	a := n.act
	for _, id := range []int{505, 506} {
		for _, k := range []int{0, 1, 2, 5} {
			a.sheath = sheathShield{}
			a.charge = k
			a.mp, a.hp = a.maxMP, a.maxHP/2
			old := a.hp
			expected := id == 506 && k >= 2
			startComboAction(t, n, id, 1)
			if a.charge != k {
				t.Fatal("spent in windup")
			}
			n.stepCastLocked(a.castE)
			for len(a.segs) > 0 {
				n.stepCastLocked(a.segs[0].at)
			}
			if a.charge != 0 || a.hp != old+a.maxHP*k/100 || !a.castTrained || (a.sheath.left > 0) != expected {
				t.Fatal(id, k, a.charge, a.hp, a.sheath)
			}
		}
	}
}

func TestAssassinComboChain(t *testing.T) {
	n := assassinFixture(t)
	a := n.act
	for _, step := range []struct{ id, points int }{{501, 1}, {504, 3}, {502, 5}, {506, 0}, {501, 1}, {501, 2}, {503, 4}, {505, 0}} {
		startComboAction(t, n, step.id, 1)
		n.stepCastLocked(a.castE)
		if a.charge != step.points {
			t.Errorf("first segment %d: got %d want %d", step.id, a.charge, step.points)
		}
		hp := a.hp
		for len(a.segs) > 0 {
			n.stepCastLocked(a.segs[0].at)
		}
		if a.charge != step.points || a.hp != hp {
			t.Errorf("repeated resource at %d: points %d hp %d then %d", step.id, a.charge, hp, a.hp)
		}
		fs, err := wire.Parse(selfBody(n, a, 0))
		if err != nil {
			t.Fatal(err)
		}
		fields := wire.FieldMap(fs)
		bits, _ := u8(fields[63])
		pts, _ := u8(fields[57])
		if bits&8 == 0 || int(pts) != step.points {
			t.Errorf("SELF %d: bits=%d points=%d", step.id, bits, pts)
		}
	}
}
