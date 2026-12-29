package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func archerFixture(t *testing.T) *nxConn {
	t.Helper()
	s, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	tr, err := db.Train(a.cid, progress.Reward{XP: progress.Total(80)})
	if err != nil {
		t.Fatal(err)
	}
	a.setTraining(tr)
	a.job, a.sex, a.advances, a.x, a.y = 3, 2, 16, 20, 32
	a.hunt.Book4 = true
	updateLimits(a)
	a.hp, a.mp = a.maxHP, a.maxMP
	s.mobs = []night.MobActor{leapMob(23, 32), leapMob(24, 32), leapMob(23, 33)}
	if !a.knows(night.PiercingShot) || !a.knows(windSkill) {
		t.Fatal("fixture missing abilities")
	}
	return n
}

func TestArcherFocusCapability(t *testing.T) {
	n := archerFixture(t)
	a := n.act
	a.pots.HPUntil, a.pots.MPUntil, a.lockerTotal = 12, 32, 1
	a.hunt.Book4 = false // support for 304 point targeting is independent
	for _, tc := range []struct {
		level, advances int
		ui              bool
		want            byte
	}{{79, 16, true, 2}, {80, 0, true, 2}, {80, 16, true, 6}, {80, 48, true, 6}, {80, 16, false, 0}} {
		a.level, a.advances = tc.level, tc.advances
		n.offered = contract.SupportedCaps
		if !tc.ui {
			n.offered &^= contract.BitFieldUI
		}
		fields, err := wire.Parse(selfBody(n, a, 0))
		if err != nil || len(fields) > 64 {
			t.Fatal("SELF exceeds field budget", len(fields), err)
		}
		m := wire.FieldMap(fields)
		caps, ok := u8(m[63])
		v, resource := u8(m[57])
		if caps&^gearMasteryAvailable != tc.want || ok != tc.ui || resource != tc.ui || v != 0 {
			t.Fatal("capability must distinguish empty and unavailable", tc, caps, v)
		}
	}
}

func TestArcherFocusSnapshot(t *testing.T) {
	n := archerFixture(t)
	a := n.act
	a.focus.Still = 19
	before := a.batch
	n.step()
	v, ok := u8(leapFrame(t, n, wire.MsgSelf)[57])
	if !ok || v != 1 || a.focus.F != 1 || a.batch != before+1 {
		t.Fatal("stationary HUD did not refresh", a.focus, v)
	}
	n.step()
	if a.focus.Still != 0 || a.batch != before+1 {
		t.Fatal("duplicate tick or stale update", a.focus)
	}
	a.stepFocus(900, false)
	if a.focus.Still != 1 {
		t.Fatal("catch-up after stalled clock", a.focus)
	}
	a.x = 8
	a.stepFocus(901, false)
	if a.fieldCharge() != 0 || a.focus.Still != 0 {
		t.Fatal("safe camp retained stacks", a.focus)
	}
	a.x = 20
	a.advances = 0
	for i := 902; i <= 962; i++ {
		a.stepFocus(i, false)
	}
	if a.focus.F != 0 {
		t.Fatal("unlearned skill", a.focus)
	}
	a.job, a.charge = 4, 4
	if a.fieldCharge() != 4 {
		t.Fatal("overrode cleric counter")
	}
}

func TestArcherFocusCommitsOnce(t *testing.T) {
	row, _ := night.SkillOf(night.PiercingShot)
	for f, coeff := range []int{18800, 20000, 21200, 22400} {
		n := archerFixture(t)
		s, a := n.s, n.act
		a.focus.F, a.focus.Still = f, 0
		if f > 0 {
			a.focus.F, a.focus.Still = f-1, 19 // last frame gained in windup
		}
		mp, cost := a.mp, a.skillCost(row)
		sendFieldAction(t, n, 1, night.PiercingShot)
		if !a.casting || a.mp != mp || a.castCoeff != row.Coeff {
			t.Fatal("charged before release", a.focus, a.castCoeff)
		}
		a.castE = 0
		power := a.strikePower()
		n.step()
		if a.focus.F != 0 || a.focus.Still != 0 || a.mp != mp-cost || a.castNext != row.CD || a.busyUntil != row.Rec {
			t.Fatal("unexpected spend", a.focus, a.mp, a.castNext, a.busyUntil)
		}
		for i := range s.mobs {
			m := &s.mobs[i]
			want, _ := power.damage(a, m, uint32(i+1), coeff)
			if i == 2 {
				want = 0
			}
			if got := m.Max - m.HP; got != want || i < 2 && got <= 0 {
				t.Fatalf("focus %d mob %d damage %d want %d", f, i, got, want)
			}
		}
		v, ok := u8(leapFrame(t, n, wire.MsgSelf)[57])
		if !ok || v != 0 {
			t.Fatal("stale stacks", v)
		}
	}
}

func TestArcherFocusInterrupted(t *testing.T) {
	for _, how := range []string{"walk", "lost", "mana"} {
		n := archerFixture(t)
		s, a := n.s, n.act
		a.focus.F = 2
		sendFieldAction(t, n, 1, night.PiercingShot)
		if !a.casting {
			t.Fatal("cast not started")
		}
		switch how {
		case "walk":
			a.path = []moveStep{{x: 20, y: 33, cost: stepMilli}}
		case "lost":
			s.mobs[0].HP = 0
		case "mana":
			a.mp = 0
		}
		mp := a.mp
		a.castE = 0
		n.step()
		if a.focus.F != 2 || a.castNext != 0 || a.mp != mp || len(a.segs) != 0 || a.casting || s.mobs[1].HP != s.mobs[1].Max {
			t.Fatal(how, a.focus, a.castNext, a.mp, a.casting)
		}
	}
}

func TestArcherWindAndBoot(t *testing.T) {
	n := archerFixture(t)
	s, a := n.s, n.act
	a.focus.F, a.focus.Still = 1, 19
	sendWind(t, n, 82, 142, 0, a.moveOrigin())
	if !a.casting {
		t.Fatal("wind did not start")
	}
	a.castE = 0
	n.step()
	if a.x != 20 || a.y != 35 || a.focus.F != 1 || a.focus.Still != 0 || a.focus.Walk != 1 || a.barrier != a.maxHP/8 {
		t.Fatal("ground step counted as standing or lost barrier", a.focus, a.x, a.y, a.barrier)
	}
	boot := nxstore.Holding{IID: 8, Tpl: 1073022, Slot: 7, Container: nxstore.BoxEquip, MaxDur: 100, Dur: 1}
	a.loadEquipment([]nxstore.Holding{boot}, s.pack.Runes)
	for i := 1; i <= 40; i++ {
		a.stepFocus(i, false)
	}
	a.stepFocus(41, true)
	if !a.focus.Boot || a.focus.GuardUntil != 61 || a.focus.F != 3 {
		t.Fatal("boot failed to protect", a.focus)
	}
	boot.Dur = 0
	a.loadEquipment([]nxstore.Holding{boot}, s.pack.Runes)
	if a.focus.Boot || a.focus.GuardUntil != 0 {
		t.Fatal("broken boot", a.focus)
	}
	a.resetFieldMotion()
	if a.focus.F != 0 || a.fieldCharge() != 0 {
		t.Fatal("old field stacks", a.focus)
	}
}

func TestArcherFocusBetweenPacks(t *testing.T) {
	e := expeditionLab{a: actor{job: 3, level: 80}}
	e.focusUntil(60, false)
	e.focusUntil(69, true)
	if e.a.focus.F != 3 || e.a.focus.Walk != 9 {
		t.Fatal("short reposition", e.a.focus)
	}
	e.focusUntil(70, true)
	if e.a.focus.F != 2 {
		t.Fatal("movement", e.a.focus)
	}
	e.focusUntil(90, false)
	if e.a.focus.F != 3 {
		t.Fatal("wait for respawn", e.a.focus)
	}
	e.focusUntil(170, true)
	if e.a.focus.F != 0 || e.a.focus.Walk != 0 {
		t.Fatal("carry after moving between groups", e.a.focus)
	}
}
