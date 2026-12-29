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
			sendFieldAction(t, n, 2, 0)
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
