package gate

import (
	"strconv"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/wire"
)

// C03 §1: a committed meteor or arrow shower remains in the world even
// after the caster has recovered. Its hits belong to the original click.
func TestGroundRecoveryBasic(t *testing.T) {
	for _, id := range []int{203, 302} {
		t.Run(strconv.Itoa(id), func(t *testing.T) {
			n := leapFixture(t)
			s, a := n.s, n.act
			row, _ := night.SkillOf(id)
			a.job, a.hunt.Book2 = row.Job, true
			if row.Job == 3 {
				a.sex = 2
			}
			n.writeSnapshot()
			a.hp, a.mp = a.maxHP, a.maxMP
			s.mobs = []night.MobActor{leapMob(26, 32), leapMob(23, 32)}
			mp, before := a.mp, a.training
			sendFieldAction(t, n, 1, uint32(id))
			leapFrame(t, n, wire.MsgCast)
			seq := a.seq
			expectCombatWait(t, n, 0, 2, contract.CodeBusy, uint16(row.Wind+row.Rec), uint16(row.Wind+row.CD))
			a.castE = 0 // fixture clock stopped at the commit tick
			n.step()
			groundCast(t, n, true)
			checkHit := func(skill, target, action uint32) {
				t.Helper()
				hit := leapFrame(t, n, wire.MsgHit)
				for key, want := range map[byte]uint32{2: action, 4: target, 5: skill} {
					if got, ok := wire.U32(hit[key]); !ok || got != want {
						t.Fatalf("hit tag %d got %d want %d", key, got, want)
					}
				}
			}
			if row.Segs[0] == 0 {
				checkHit(uint32(id), 1, seq)
			}
			if a.busyUntil != row.Rec || len(a.segs) == 0 || a.castNext != row.CD || a.mp != mp-a.castCost {
				t.Fatalf("unexpected commitment: recovery=%d segments=%d cd=%d mp=%d", a.busyUntil, len(a.segs), a.castNext, a.mp)
			}
			// Advance only the deadlines to the end of recovery. The
			// pending strikes and shared cooldown must remain intact.
			a.busyUntil = 1
			expectCombatWait(t, n, 0, 2, contract.CodeBusy, 1, uint16(row.CD))
			a.busyUntil = 0
			a.castNext -= row.Rec
			for i := range a.segs {
				a.segs[i].at -= row.Rec
			}
			left := len(a.segs)
			prior := s.mobs[0].HP
			sendFieldAction(t, n, 2, 0)
			if !a.swing.Ready || s.mobs[1].HP == s.mobs[1].Max {
				t.Fatalf("basic click at e+%d blocked until e+%d", row.Rec, row.Segs[len(row.Segs)-1])
			}
			checkHit(0, 2, a.seq)
			if s.mobs[0].HP != prior || len(a.segs) != left || a.castSeq != seq {
				t.Fatal("basic changed the committed area")
			}
			swing := a.swing
			health := s.mobs[1].HP
			expectCombatWait(t, n, 0, 2, contract.CodeBusy, uint16(swing.NextAt()), uint16(row.CD-row.Rec))
			if a.swing != swing || s.mobs[1].HP != health {
				t.Fatal("same-tick click bypassed weapon interval")
			}
			expectCombatWait(t, n, uint32(a.job*100+1), 2, contract.CodeClosed, uint16(swing.NextAt()), uint16(row.CD-row.Rec))
			for i := 0; i < left; i++ {
				a.segs[0].at = 0
				n.step()
				checkHit(uint32(id), 1, seq)
				if s.mobs[0].HP >= prior || s.mobs[1].HP != health {
					t.Fatal("delayed strike lost or changed victim")
				}
				prior = s.mobs[0].HP
			}
			n.step()
			if s.mobs[0].HP != prior || len(a.segs) != 0 || a.mp != mp-a.castCost || a.castNext != row.CD-row.Rec || !a.castTrained {
				t.Fatal("duplicate charge, impact or wrong cooldown")
			}
			before.Job += 2
			before.Gear += 2
			before.Skills[row.No-1]++
			if a.training != before {
				t.Fatal("expected one basic and one skill practice", a.training, before)
			}
		})
	}
}

// Place two synthetic enemies on either side of a real crossing. The
// original blast radius reaches both, but may never change hunting zone.
func TestGroundCastZoneBoundary(t *testing.T) {
	for _, id := range []int{203, 302} {
		t.Run(strconv.Itoa(id), func(t *testing.T) {
			n := leapFixture(t)
			a, s := n.act, n.s
			row, _ := night.SkillOf(id)
			a.x, a.job, a.hunt.Book2 = 190, row.Job, true
			if row.Job == 3 {
				a.sex = 2
			}
			n.writeSnapshot()
			a.hp, a.mp = a.maxHP, a.maxMP
			s.mobs = []night.MobActor{leapMob(191, 32), leapMob(193, 32)}
			s.mobs[1].Zone = "grassland.ravine"
			sendFieldAction(t, n, 1, uint32(id))
			seq := a.seq
			groundCast(t, n, true)
			a.castE = 0 // fixture clock stopped at commitment
			n.step()
			groundCast(t, n, true)
			if id == 302 {
				leapFrame(t, n, wire.MsgHit)
			}
			hp, mp, practice := s.mobs[0].HP, a.mp, a.training
			walk := func(x int) {
				t.Helper()
				fieldMove(t, n, 2, x, 32, a.moveOrigin())
				for range 2*cellMilli/stepMilli - 1 {
					n.step()
				}
				if len(a.segs) == 0 {
					t.Fatal("lost committed strike")
				}
				a.segs[0].at = 0
				n.step()
				if a.x != x || a.zoneKey != zoneAt(a.mapKey, x, 32) {
					t.Fatal("failed crossing", a.x, a.zoneKey)
				}
			}
			walk(192)
			hit := leapFrame(t, n, wire.MsgHit)
			gotSeq, _ := wire.U32(hit[2])
			miss, _ := wire.U16(hit[8])
			if gotSeq != seq || miss != 1 || s.mobs[0].HP != hp || s.mobs[1].HP != s.mobs[1].Max {
				t.Fatalf("strike crossed zones: seq %d, miss %d, HP %d/%d", gotSeq, miss, s.mobs[0].HP, s.mobs[1].HP)
			}
			if id == 302 {
				walk(190)
				if s.mobs[0].HP >= hp || s.mobs[1].HP != s.mobs[1].Max {
					t.Fatal("third volley did not return to the original area")
				}
			}
			if len(a.segs) != 0 || a.mp != mp || a.castNext != row.CD || a.training != practice {
				t.Fatal("wrong cooldown, duplicate charge or training")
			}
		})
	}
}

func TestTransferKeepsRecovery(t *testing.T) {
	for _, id := range []int{203, 205, 302, 306, 403, 504, 605} {
		row, _ := night.SkillOf(id)
		last := row.Segs[len(row.Segs)-1]
		a := actor{cid: 1, level: 180, mapKey: "tower", busyUntil: 20 + row.Rec, castNext: 20 + row.CD,
			segs: []pendSeg{{at: 20 + last, skill: id}}}
		until, _ := a.committedRecovery()
		a.changeFloor(1)
		if left, active := a.committedRecovery(); left != until || active || len(a.segs) != 0 || a.castNext != 20+row.CD {
			t.Errorf("skill %d across floor change: recovery %d want %d, pending %t, CD %d", id, left, until, active, a.castNext)
		}
	}
}

func TestChannelKeepsRecovery(t *testing.T) {
	for _, id := range []int{205, 306} {
		row, _ := night.SkillOf(id)
		last := row.Segs[len(row.Segs)-1]
		a := actor{cid: 1, level: 180, busyUntil: row.Rec, castNext: row.CD,
			segs: []pendSeg{{at: last, skill: id}}}
		if until, active := a.committedRecovery(); !active || until != last || last <= row.Rec {
			t.Fatal("channel ended before final strike", id, until)
		}
		var holds fieldHolds
		holds.store(&a, 0)
		fresh := actor{cid: 1, level: a.level}
		holds.restore(&fresh, uint64(row.Rec))
		if fresh.busyUntil != last || len(fresh.segs) != 0 || fresh.castNext != row.CD {
			t.Fatal("disconnect shortened the channel", id)
		}
	}
}
