package gate

import (
	"testing"

	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func TestMeteorKeepsCasterPower(t *testing.T) {
	n := leapFixture(t)
	s, a := n.s, n.act
	a.job = 2
	n.writeSnapshot()
	tpl := night.Gear(3, 31)
	equip := func(tpl, slot, plus int) int64 {
		t.Helper()
		if _, err := s.dir.GiveDrop(a.cid, tpl, 0, 1, plus); err != nil {
			t.Fatal(err)
		}
		items, err := s.dir.Holdings(a.cid)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range items {
			if h.Container == nxstore.BoxBag && h.Tpl == tpl && h.Plus == plus {
				n.onItem(itemMoveRequest(t, a, h, 2, nxstore.BoxEquip, slot))
				if got, ok := n.holding(h.IID); ok && got.Container == nxstore.BoxEquip && got.Slot == slot {
					return h.IID
				}
			}
		}
		t.Fatalf("could not equip %d +%d", tpl, plus)
		return 0
	}
	main, off := equip(tpl, 1, 0), equip(tpl+10000, 2, 0)
	a.hp, a.mp = a.maxHP, a.maxMP
	s.mobs = []night.MobActor{leapMob(26, 32)}
	before, _ := a.attack()
	sendFieldAction(t, n, 1, 203)
	leapFrame(t, n, wire.MsgCast)
	a.castE = 0
	n.step()
	if len(a.segs) != 1 || a.segs[0].at != 20 {
		t.Fatal("meteor did not commit")
	}
	// Change equipment through the normal item endpoint while the meteor
	// is still in flight. Only the next attack should use the new staff.
	newMain, newOff := equip(tpl, 1, 5), equip(tpl+10000, 2, 5)
	rev := a.bagRev
	checkWear := func(stage string, oldDur, newDur int, delta int64) {
		t.Helper()
		for id, want := range map[int64]int{main: oldDur, off: oldDur, newMain: newDur, newOff: newDur} {
			h, ok := n.holding(id)
			if !ok || h.Dur != want {
				t.Errorf("%s: %d +%d durability %d want %d", stage, h.Tpl, h.Plus, h.Dur, want)
			}
		}
		if a.bagRev != rev+delta {
			t.Errorf("%s: bag revision %d want %d", stage, a.bagRev, rev+delta)
		}
	}
	checkWear("in flight", 1000, 1000, 0)
	after, _ := a.attack()
	if a.mainTemplate != tpl || after <= before {
		t.Fatalf("could not equip staff %d, power %d -> %d", a.mainTemplate, before, after)
	}
	m := &s.mobs[0]
	m.Armor = 43 // target defence still checked on impact
	a.segs[0].at = 0
	n.step()
	checkWear("meteor", 999, 1000, 1)
	crit := night.Basis(a.cid, 1, 0, "crit") < 1000
	want := night.Strike(before, a.castCoeff, m.Armor, a.level, night.B, crit, false, false)
	if got := m.Max - m.HP; got != want {
		t.Fatalf("meteor changed after gear swap: attack %d -> %d, damage %d want %d", before, after, got, want)
	}
	hp := m.HP
	a.busyUntil = 0
	sendFieldAction(t, n, 1, 0)
	checkWear("basic", 999, 999, 2)
	ticks, _ := night.BasicProfile(tpl)
	want = night.BasicDamage(night.Strike(after, night.B, m.Armor, a.level, night.B, crit, false, false), ticks)
	if got := hp - m.HP; got != want {
		t.Fatalf("next basic strike ignored equipment %d want %d", got, want)
	}
}

func TestMeteorMainPractice(t *testing.T) {
	for _, tc := range []struct {
		name  string
		armed bool
		gear  int
	}{{"equip during flight", false, 0}, {"unequip during flight", true, 1}} {
		t.Run(tc.name, func(t *testing.T) {
			n := leapFixture(t)
			s, a := n.s, n.act
			a.job = 2
			n.writeSnapshot()
			tpl := night.Gear(3, 31)
			if _, err := s.dir.GiveDrop(a.cid, tpl, 0, 1, 0); err != nil {
				t.Fatal(err)
			}
			setMain := func(armed bool) {
				t.Helper()
				items, err := s.dir.Holdings(a.cid)
				if err != nil {
					t.Fatal(err)
				}
				for _, h := range items {
					if armed && h.Container == nxstore.BoxBag && h.Tpl == tpl {
						n.onItem(itemMoveRequest(t, a, h, 2, nxstore.BoxEquip, 1))
					} else if !armed && h.Container == nxstore.BoxEquip && h.Slot == 1 {
						n.onItem(itemMoveRequest(t, a, h, 3, nxstore.BoxBag, 0))
					}
				}
				if armed && a.mainTemplate != tpl || !armed && a.mainTemplate != 0 {
					t.Fatal("unexpected loadout", a.mainTemplate, armed)
				}
			}
			setMain(tc.armed)
			a.hp, a.mp = a.maxHP, a.maxMP
			s.mobs = []night.MobActor{leapMob(26, 32)}
			sendFieldAction(t, n, 1, 203)
			leapFrame(t, n, wire.MsgCast)
			a.castE = 0
			n.step()
			if len(a.segs) != 1 {
				t.Fatal("no pending meteor")
			}
			setMain(!tc.armed)
			a.segs[0].at = 0
			n.step()
			if a.training.Gear != tc.gear || a.training.Job != 1 || a.training.Skills[2] != 1 {
				t.Fatalf("meteor practice %v, expected gear %d", a.training, tc.gear)
			}
		})
	}
}

func TestVolleyKeepsLevelAcrossKill(t *testing.T) {
	n := leapFixture(t)
	a, s := n.act, n.s
	a.job, a.sex, a.hunt.Book2 = 3, 2, true
	t0, err := s.dir.TrainGroup(a.cid, progress.Reward{XP: progress.Total(41) - progress.Total(40) - 1}, nil, 0, nil)
	if err != nil || t0.Level != 40 {
		t.Fatal("level setup", err, t0.Level)
	}
	a.applyTraining(t0)
	n.writeSnapshot()
	a.hp, a.mp = a.maxHP, a.maxMP
	s.mobs = []night.MobActor{leapMob(25, 32), leapMob(26, 32)}
	s.mobs[0].HP, s.mobs[0].Level = 1, 40
	power, _ := a.attack()
	sendFieldAction(t, n, 1, 302)
	leapFrame(t, n, wire.MsgCast)
	a.castE = 0
	n.step()
	if len(a.segs) != 2 || a.level != 41 || s.mobs[0].HP != 0 {
		t.Fatal("first volley failed to level", a.level, len(a.segs), s.mobs[0].HP)
	}
	m := &s.mobs[1]
	m.Armor = 95
	prior := m.HP
	a.segs[0].at = 0
	n.step()
	crit := night.Basis(a.cid, 2, 0, "crit") < 1000
	want := night.Strike(power, a.castCoeff, m.Armor, 40, night.B, crit, false, false)
	if got := prior - m.HP; got != want {
		t.Errorf("first kill rewrote pending volley %d want %d", got, want)
	}
	// The third volley uses the same power but must still recheck position.
	m.X += 3
	prior = m.HP
	a.segs[0].at = 0
	n.step()
	if m.HP != prior {
		t.Fatal("volley followed an enemy outside its locked area")
	}
}

func TestTwinCutKeepsCriticalChance(t *testing.T) {
	n := leapFixture(t)
	a, s := n.act, n.s
	a.job, a.sex = 90, 2
	n.writeSnapshot()
	a.hp, a.mp = a.maxHP, a.maxMP
	s.mobs = nil
	var eid uint32
	for eid = 1; eid <= 20; eid++ {
		s.mobs = append(s.mobs, leapMob(25, 32))
		if night.Basis(a.cid, eid, 0, "crit") >= 1000 {
			break
		}
	}
	if eid > 20 {
		t.Fatal("need a noncritical template roll")
	}
	a.runes.hit = night.B // Force a critical roll before removing the bonus.
	sendFieldAction(t, n, eid, 9001)
	leapFrame(t, n, wire.MsgCast)
	a.castE = 0
	n.step()
	leapFrame(t, n, wire.MsgHit)
	if len(a.segs) != 1 {
		t.Fatal("no second strike")
	}
	a.runes.hit = 0
	a.segs[0].at = 0
	m := &s.mobs[eid-1]
	hp := m.HP
	power, _ := a.attack()
	n.step()
	hit := leapFrame(t, n, wire.MsgHit)
	crit, _ := u8(hit[12])
	want := night.Strike(power, a.castCoeff, m.Armor, a.level, night.B, true, false, false)
	if got := hp - m.HP; crit != 1 || got != want {
		t.Fatalf("second strike after rune change %d want %d crit flag %d", got, want, crit)
	}
}
