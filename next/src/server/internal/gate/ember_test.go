package gate

import (
	"strconv"
	"testing"

	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/wire"
)

func fireWorld(t *testing.T) *nxConn {
	t.Helper()
	n := leapFixture(t)
	a := n.act
	a.job = 2
	n.writeSnapshot()
	a.hp, a.mp = a.maxHP, a.maxMP
	n.s.mobs = []night.MobActor{leapMob(25, 32), leapMob(23, 32)}
	for i := range n.s.mobs {
		n.s.mobs[i].Level = a.level
	}
	return n
}

func castFire(t *testing.T, n *nxConn) uint32 {
	t.Helper()
	a := n.act
	sendFieldAction(t, n, 1, 201)
	leapFrame(t, n, wire.MsgCast)
	seq := a.seq
	a.castE = 0
	n.step()
	hit := leapFrame(t, n, wire.MsgHit)
	if hit[13].Val != nil {
		t.Fatal("direct damage marked as lingering")
	}
	return seq
}

func TestFireballEmbers(t *testing.T) {
	n := fireWorld(t)
	a, s := n.act, n.s
	mp := a.mp
	power := a.strikePower()
	seq := castFire(t, n)
	if len(a.embers) != 2 || a.embers[0].at != 20 || a.embers[1].at != 40 || a.busyUntil != 5 || a.castNext != 20 || len(a.segs) != 0 {
		t.Fatal("expected two independent one-second pulses", a.embers)
	}
	prior := a.training
	mp -= a.castCost
	a.busyUntil, a.castNext = 0, 0 // clock stopped, recover as if at tick 20
	sendFieldAction(t, n, 2, 203)
	leapFrame(t, n, wire.MsgCast)
	nextSeq := a.castSeq
	if nextSeq == seq || a.castTrained {
		t.Fatal("second cast did not start independently")
	}
	// Only the old attack power is frozen. Relocation and a gear swap must
	// not transfer the effect, reset its clock or add a second critical roll.
	a.weaponBonus += 1000
	a.runes.hit = 10000
	s.mobs[0].X = 33
	for _, at := range []int{20, 40} {
		var side killSide
		m := &s.mobs[0]
		m.Armor += 50
		hp := m.HP
		if len(n.stepEmbersLocked(at-1, nil, &side)) != 0 || m.HP != hp {
			t.Fatal("early burn")
		}
		hits := n.stepEmbersLocked(at, nil, &side)
		if len(hits) != 1 || hits[0].id != wire.MsgHit || len(n.stepEmbersLocked(at, nil, &side)) > 0 {
			t.Fatal("expected one hit per due tick")
		}
		fs, err := wire.Parse(hits[0].body)
		if err != nil {
			t.Fatal(err)
		}
		hit := wire.FieldMap(fs)
		dmg := night.Strike(power.attack, 1800, m.Armor, power.level, night.B, false, false, false)
		for key, want := range map[byte]uint32{2: seq, 4: 1, 5: 201, 6: uint32(at), 9: uint32(dmg)} {
			if got, ok := wire.U32(hit[key]); !ok || got != want {
				t.Fatalf("tag %d got %d want %d", key, got, want)
			}
		}
		if marker, ok := u8(hit[13]); !ok || marker != 1 || hit[12].Val != nil || m.HP != hp-dmg || s.mobs[1].HP != s.mobs[1].Max {
			t.Fatal("duplicate, missing or critical burn")
		}
		if a.training != prior || a.mp != mp || a.castTrained || !a.casting || a.castSeq != nextSeq {
			t.Fatal("pulse consumed mana, trained or replaced a new cast")
		}
	}
	if len(a.embers) != 0 {
		t.Fatal("retained finished effects")
	}
}

func TestFireballKillOnce(t *testing.T) {
	for _, death := range []int{0, 1, 2} {
		t.Run(strconv.Itoa(death), func(t *testing.T) {
			n := fireWorld(t)
			a, s := n.act, n.s
			before, beasts, wallet := a.training, a.hunt.Beasts, a.coins
			if death == 0 {
				s.mobs[0].HP = 1
			}
			seq := castFire(t, n)
			if death == 0 && len(a.embers) > 0 {
				t.Fatal("direct kill ignited dead target")
			}
			for i := 1; i <= death; i++ {
				if i == death {
					s.mobs[0].HP = 1
				}
				a.embers[0].at = 0
				n.step()
				hit := leapFrame(t, n, wire.MsgHit)
				if got, _ := wire.U32(hit[2]); got != seq || hit[13].Val == nil {
					t.Fatal("wrong burn receipt")
				}
			}
			// Settle late work again. Both a direct and a delayed kill must pay once.
			for i := range a.embers {
				a.embers[i].at = 0
			}
			n.step()
			expected := before.Earn(progress.Reward{Practice: true, SkillNo: 1, XP: progress.FieldXP(a.level, a.level, false)}, false)
			if a.training != expected || a.hunt.Beasts != beasts+1 || s.mobs[0].HP != 0 || len(a.embers) != 0 {
				t.Fatal("wrong training or kills", a.training, expected, a.hunt.Beasts)
			}
			// This fixture rolls a single potion for both direct and delayed kills.
			if len(s.ground) != 1 || s.ground[0].Owner != a.cid || s.ground[0].Tpl != 2100002 || s.ground[0].Coin != 0 {
				t.Fatal("missing or duplicate potion", s.ground)
			}
			request := pickRequest(t, a, s.ground[0])
			old := a.bagRev
			n.onPick(request)
			n.onPick(request)
			balance, _, err := s.dir.Wallet(a.cid)
			if err != nil || balance != wallet || a.bagRev != old+1 {
				t.Fatal("pickup", old, a.bagRev, balance, err)
			}
		})
	}
}

func TestFireballDoesNotLeak(t *testing.T) {
	for _, mode := range []string{"respawn", "reuse", "camp", "travel", "death", "disengage"} {
		t.Run(mode, func(t *testing.T) {
			n := fireWorld(t)
			a, s := n.act, n.s
			castFire(t, n)
			m := &s.mobs[0]
			switch mode {
			case "respawn":
				m.Hurt(2, m.HP)
				m.HP = m.Max
			case "reuse":
				*m = leapMob(m.X, m.Y)
			case "camp":
				a.x = 8
			case "travel":
				n.relocate(gateLink{"royalia", 48, 28})
				n.relocate(gateLink{"grassland", 24, 32})
			case "death":
				a.hp = 0
			case "disengage":
				m.Chasing = true
				m.Disengage(nil)
				m.Returning = false
			}
			hp := m.HP
			n.stepEmbersLocked(10, nil, &killSide{})
			a.hp, a.x = a.maxHP, 24
			if len(n.stepEmbersLocked(60, nil, &killSide{})) != 0 || m.HP != hp || len(a.embers) > 0 {
				t.Fatal("late damage leaked to an invalid target")
			}
		})
	}
}

func TestSecondFireballKeepsBothTargets(t *testing.T) {
	n := fireWorld(t)
	a, s := n.act, n.s
	first := castFire(t, n)
	// Let the first pulse land, then start a second fireball against a
	// different enemy after the shared cooldown. Clock stays at zero.
	n.stepEmbersLocked(20, nil, &killSide{})
	a.busyUntil, a.castNext = 0, 0
	sendFieldAction(t, n, 2, 201)
	second := a.seq
	leapFrame(t, n, wire.MsgCast)
	a.castE = 25
	lands, ok := s.commitCast(a)
	if !ok || len(lands) != 0 || len(a.segs) != 1 {
		t.Fatal("second fireball not committed")
	}
	a.casting = false
	hit := s.strikePoint(a, a.segs[0], false)
	a.segs = nil
	if hit.dmg <= 0 || len(a.embers) != 3 {
		t.Fatal("old pulses were replaced")
	}
	for _, want := range []struct {
		at          int
		seq, target uint32
	}{{40, first, 1}, {45, second, 2}, {65, second, 2}} {
		hits := n.stepEmbersLocked(want.at, nil, &killSide{})
		if len(hits) != 1 {
			t.Fatalf("tick %d got %d hits", want.at, len(hits))
		}
		fields, err := wire.Parse(hits[0].body)
		if err != nil {
			t.Fatal(err)
		}
		f := wire.FieldMap(fields)
		seq, _ := wire.U32(f[2])
		target, _ := wire.U32(f[4])
		if seq != want.seq || target != want.target {
			t.Fatal("burn followed later click", seq, target)
		}
	}
}
