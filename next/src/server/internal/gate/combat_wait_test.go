package gate

import (
	"bytes"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/wire"
)

func expectCombatWait(t *testing.T, n *nxConn, skill, target uint32, code int, basic, spell uint16) {
	t.Helper()
	seq := n.act.seq + 1
	sendFieldAction(t, n, target, skill)
	fields := leapFrame(t, n, wire.MsgReject)
	for tag, expected := range map[byte]uint32{1: seq, 10: skill, 11: target, 12: n.act.scene} {
		if got, ok := wire.U32(fields[tag]); !ok || got != expected {
			t.Fatalf("tag %d got %d want %d", tag, got, expected)
		}
	}
	for tag, expected := range map[byte]uint16{3: uint16(code), 9: basic, 13: spell} {
		if got, ok := wire.U16(fields[tag]); !ok || got != expected {
			t.Fatalf("tag %d got %d want %d", tag, got, expected)
		}
	}
	retry, ok := u8(fields[4])
	if !ok || retry != 0 || fields[8].Val != nil || n.act.seq != seq {
		t.Fatal("combat rejection must consume one sequence and never resemble an invitation retry")
	}
	for _, tag := range []byte{14, 15} {
		if stamp, ok := wire.U32(fields[tag]); !ok || stamp != 0 {
			t.Fatal("stopped clock requires an explicit zero timestamp", tag)
		}
	}
}

func TestCombatWaitDoesNotQueue(t *testing.T) {
	n := leapFixture(t)
	s, a := n.s, n.act
	s.mobs = []night.MobActor{leapMob(25, 32), leapMob(24, 33)}
	mp := a.mp
	sendFieldAction(t, n, 1, 101)
	leapFrame(t, n, wire.MsgCast)
	seq := a.seq
	expectCombatWait(t, n, 0, 2, contract.CodeBusy, 9, 22)
	expectCombatWait(t, n, 103, 2, contract.CodeBusy, 9, 22)
	if !a.casting || a.castSeq != seq || a.castTarget != 1 || a.castSkill != 101 || a.mp != mp || a.swing.Ready {
		t.Fatal("rejected click replaced or charged the original cast")
	}
	a.castE = 0 // stopped fixture clock
	n.step()
	hit := leapFrame(t, n, wire.MsgHit)
	if got, _ := wire.U32(hit[2]); got != seq || s.mobs[0].HP == s.mobs[0].Max || a.mp != mp-a.castCost {
		t.Fatal("original strike missing or charged twice")
	}
	expectCombatWait(t, n, 0, 2, contract.CodeBusy, 5, 18)
	a.busyUntil = 1
	expectCombatWait(t, n, 0, 2, contract.CodeBusy, 1, 18)
	a.busyUntil = 0
	n.step()
	if a.casting || a.swing.Ready || s.mobs[1].HP != s.mobs[1].Max {
		t.Fatal("rejected click was queued")
	}
	expectCombatWait(t, n, 101, 2, contract.CodeClosed, 0, 18)
	sendFieldAction(t, n, 2, 0)
	if !a.swing.Ready || s.mobs[1].HP >= s.mobs[1].Max {
		t.Fatal("fresh basic click must work as soon as the lock expires")
	}
}

func TestCombatWaitSegmentsAndWeapon(t *testing.T) {
	n := leapFixture(t)
	a := n.act
	n.s.mobs = []night.MobActor{leapMob(25, 32)}
	a.job, a.sex, a.hunt.Book2 = 3, 2, true
	updateLimits(a)
	a.mp, a.hp = a.maxMP, a.maxHP
	sendFieldAction(t, n, 1, 302)
	leapFrame(t, n, wire.MsgCast)
	expectCombatWait(t, n, 0, 1, contract.CodeBusy, 12, 76)
	a.castE = 0
	n.step()
	if len(a.segs) != 2 {
		t.Fatal("missing remaining segments")
	}
	expectCombatWait(t, n, 0, 1, contract.CodeBusy, 6, 70)
	// The final segment is still pending on the current tick, ahead of step.
	a.busyUntil, a.segs[0].at, a.segs[1].at = 0, 0, 0
	expectCombatWait(t, n, 302, 1, contract.CodeClosed, 0, 70)
	n.step()
	a.swing.BeginWeapon(0, 24)
	expectCombatWait(t, n, 302, 1, contract.CodeClosed, 24, 70)
	a.castNext = 0
	sendFieldAction(t, n, 1, 301)
	if !a.casting {
		t.Fatal("prior weapon swing must not lock skills")
	}
	expectCombatWait(t, n, 0, 1, contract.CodeBusy, 24, uint16(a.castE+a.castCD))
}

func TestCombatWaitWeaponSwitchTarget(t *testing.T) {
	n := leapFixture(t)
	s, a := n.s, n.act
	s.mobs = []night.MobActor{leapMob(25, 32), leapMob(24, 33)}
	sendFieldAction(t, n, 1, 0)
	leapFrame(t, n, wire.MsgHit)
	if !a.swing.Ready || s.mobs[0].HP >= s.mobs[0].Max {
		t.Fatal("first basic did not start")
	}
	first, mp, tr, swing := s.mobs[0].HP, a.mp, a.training, a.swing
	expectCombatWait(t, n, 0, 2, contract.CodeBusy, uint16(swing.NextAt()), 0)
	expectCombatWait(t, n, 0, 0, contract.CodeBusy, uint16(swing.NextAt()), 0)
	if a.swing != swing {
		t.Fatal("early click restarted the interval")
	}
	// One tick left on the original interval, independent of the new weapon.
	a.swing.Began = 1 - swing.Interval
	a.mainTemplate = 1021001
	expectCombatWait(t, n, 0, 2, contract.CodeBusy, 1, 0)
	a.swing.Began--
	n.step()
	if s.mobs[0].HP != first || s.mobs[1].HP != s.mobs[1].Max || a.mp != mp || a.training != tr {
		t.Fatal("early clicks spent resources or queued a strike")
	}
	sendFieldAction(t, n, 2, 0)
	hit := leapFrame(t, n, wire.MsgHit)
	if target, _ := wire.U32(hit[4]); target != 2 || s.mobs[0].HP != first || s.mobs[1].HP >= s.mobs[1].Max {
		t.Fatal("new basic did not hit the selected target")
	}
	ticks, _ := night.BasicProfile(1021001)
	expectCombatWait(t, n, 0, 1, contract.CodeBusy, uint16(ticks), 0)
}

func TestCombatWaitWeaponLegacy(t *testing.T) {
	n := leapFixture(t)
	n.offered &^= contract.BitFieldUI
	n.s.mobs = []night.MobActor{leapMob(25, 32)}
	a := n.act
	a.swing.BeginWeapon(0, 20)
	sendFieldAction(t, n, 1, 0)
	if len(n.out) != 1 {
		t.Fatal("expected a single legacy reply", len(n.out))
	}
	f, _, err := wire.Decode(<-n.out)
	if err != nil || f.ID != wire.MsgHit || !bytes.Equal(f.Body, hitBody(a)) || n.s.mobs[0].HP != n.s.mobs[0].Max {
		t.Fatal("legacy empty hit changed", f.ID, err)
	}
}

func TestCombatWaitCompatibility(t *testing.T) {
	n := leapFixture(t)
	n.act.castNext = 999
	sendFieldAction(t, n, 1, 9999)
	fields := leapFrame(t, n, wire.MsgReject)
	if code, _ := wire.U16(fields[3]); code != contract.CodeClosed || fields[9].Val != nil || fields[14].Val != nil {
		t.Fatal("unknown skill is not an active cooldown")
	}
	n.offered &^= contract.BitFieldUI
	if !bytes.Equal(n.combatReject(1, 0, 1, contract.CodeBusy, 0), rejectBody(1, nil, contract.CodeBusy, 0, 0)) {
		t.Fatal("legacy rejection changed")
	}
	f, err := wire.Parse(rejectWithDelay(9, nil, contract.CodeBusy, 1, 0, 1200))
	if err != nil {
		t.Fatal(err)
	}
	fields = wire.FieldMap(f)
	delay, _ := wire.U16(fields[8])
	retry, _ := u8(fields[4])
	if retry != 1 || delay != 1200 || fields[9].Val != nil {
		t.Fatal("invitation delay must stay isolated")
	}
}

// An earlier reject and a later commit can arrive in the same display frame.
// The two timestamps must share a clock even across a low-word wrap.
func TestCombatWaitClockPair(t *testing.T) {
	n := leapFixture(t)
	a := n.act
	start := int64(1<<32) - 3
	if int64(int(start)) != start {
		start = 200
	}
	a.casting, a.castSkill, a.castE, a.castRec, a.castCD = true, 203, int(start)+8, 6, 90
	a.castSegs = []int{20}
	rows := func(body []byte) map[byte]wire.Field {
		t.Helper()
		fs, err := wire.Parse(body)
		if err != nil {
			t.Fatal(err)
		}
		return wire.FieldMap(fs)
	}
	stamp := func(m map[byte]wire.Field, tag byte) int64 {
		t.Helper()
		lo, lok := wire.U32(m[tag])
		hi, hok := wire.U32(m[tag+1])
		if !lok || !hok {
			t.Fatal("missing clock", tag)
		}
		return int64(hi)<<32 | int64(lo)
	}
	commit := rows(castPhase(a, 203, castCommitted, 1, start+8, start+28, spellAim{}))
	for _, armed := range []bool{false, true} {
		want := int64(6)
		if armed {
			a.swing.BeginWeapon(int(start)-4, 24)
			want = 12
		}
		refused := rows(n.combatReject(2, 0, 1, contract.CodeBusy, int(start)))
		delta := stamp(commit, 7) - stamp(refused, 14)
		basic, _ := wire.U16(refused[9])
		spell, _ := wire.U16(refused[13])
		if delta != 8 || int64(basic)-delta != want || int64(spell)-delta != 90 {
			t.Fatal("elapsed ticks dropped recovery or weapon wait", delta, basic, spell)
		}
	}
	a.casting = false
	a.castNext = int(start) + 98
	blocked := rows(n.combatReject(3, 203, 1, contract.CodeClosed, int(start)+8))
	if stamp(blocked, 14) != start+8 {
		t.Fatal("cooldown omitted high word")
	}
	if generic := rows(rejectWithDelay(1, nil, contract.CodeBusy, 1, 0, 100)); generic[14].Val != nil || generic[15].Val != nil {
		t.Fatal("party delay must not carry a combat clock")
	}
}
