package gate

import (
	"strconv"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/wire"
)

// A ground lock must precede any immediate hit in the same frame batch.
func groundCast(t *testing.T, n *nxConn, want bool) map[byte]wire.Field {
	t.Helper()
	for len(n.out) > 0 {
		f, _, err := wire.Decode(<-n.out)
		if err != nil {
			t.Fatal(err)
		}
		if f.ID == wire.MsgHit && want {
			t.Fatal("hit arrived before ground lock")
		}
		if f.ID != wire.MsgCast {
			continue
		}
		if !want {
			t.Fatal("unexpected ground lock")
		}
		fs, err := wire.Parse(f.Body)
		if err != nil {
			t.Fatal(err)
		}
		return wire.FieldMap(fs)
	}
	if want {
		t.Fatal("missing cast frame")
	}
	return nil
}

func TestGroundCastAtCommit(t *testing.T) {
	s, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	tr, err := db.Train(a.cid, progress.Reward{XP: progress.Total(180)})
	if err != nil {
		t.Fatal(err)
	}
	a.setTraining(tr)
	a.x, a.y, a.advances = 24, 32, 48
	a.hunt.Book2, a.hunt.Book3, a.hunt.Book4 = true, true, true
	for _, id := range []int{203, 205, 302, 306, 403, 504, 605} {
		t.Run(strconv.Itoa(id), func(t *testing.T) {
			row, _ := night.SkillOf(id)
			a.job, a.sex = row.Job, 1
			if a.job == 3 || a.job == 4 {
				a.sex = 2
			}
			updateLimits(a)
			a.mp, a.hp, a.castNext, a.busyUntil = a.maxMP, a.maxHP, 0, 0
			s.mobs = []night.MobActor{
				{Zone: a.zoneKey, X: 25, Y: 32, HP: 100000, Max: 100000},
				{Zone: a.zoneKey, X: 30, Y: 32, HP: 100000, Max: 100000},
			}
			sendFieldAction(t, n, 1, uint32(id))
			seq := a.seq
			start := groundCast(t, n, true)
			phase, _ := u8(start[6])
			follows, _ := u8(start[21])
			if phase != 1 || follows != 1 || start[18].Val != nil || start[19].Val != nil || start[20].Val != nil || start[22].Val != nil {
				t.Fatal("start must wait for actual centre")
			}
			// An intervening sequenced request must not change the cast ID.
			fieldMove(t, n, 4, 0, 0, a.moveOrigin())
			s.mobs[0].X, s.mobs[0].Y = 26, 33
			a.castE = 0 // stopped fixture clock
			n.step()
			lock := groundCast(t, n, true)
			phase, _ = u8(lock[6])
			gotSeq, _ := wire.U32(lock[2])
			target, _ := wire.U32(lock[4])
			skill, _ := wire.U32(lock[5])
			x, _ := wire.U16(lock[18])
			y, _ := wire.U16(lock[19])
			end, _ := wire.U16(lock[20])
			if id == 203 || id == 302 {
				if rec, ok := wire.U16(lock[22]); !ok || rec != 6 || rec >= end {
					t.Fatal("separate recovery deadline missing", rec, end)
				}
			} else if lock[22].Val != nil {
				t.Fatal("unexpected early recovery", id)
			}
			first, _ := wire.U32(lock[9])
			if phase != 3 || gotSeq != seq || a.seq == seq || target != 1 || skill != uint32(id) || lock[21].Val != nil ||
				x != 26*4+2 || y != 33*4+2 || int(end) != row.Segs[len(row.Segs)-1] || int(first) != row.Segs[0] {
				t.Fatal("wrong committed projection", gotSeq, seq, phase, target, skill, x, y, end, first)
			}
			if (s.mobs[0].HP < 100000) != (row.Segs[0] == 0) {
				t.Fatal("wrong initial impact timing")
			}
			hp := s.mobs[0].HP
			s.mobs[0].X, s.mobs[0].Y = 31, 38
			s.mobs[1].X, s.mobs[1].Y = 26, 33
			if len(a.segs) == 0 {
				t.Fatal("missing later hits")
			}
			for len(a.segs) != 0 {
				a.segs[0].at = 0
				n.step()
				groundCast(t, n, false)
			}
			if s.mobs[0].HP != hp || s.mobs[1].HP == 100000 {
				t.Fatal("delayed hit missed locked centre or followed fleeing target")
			}
		})
	}
}

func TestGroundCastCancellationAndLegacy(t *testing.T) {
	s, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	tr, err := db.Train(a.cid, progress.Reward{XP: progress.Total(40)})
	if err != nil {
		t.Fatal(err)
	}
	a.setTraining(tr)
	a.job, a.x, a.y = 2, 24, 32
	a.hunt.Book2, a.hunt.Book3 = true, true
	updateLimits(a)
	for _, mode := range []string{"dead", "move", "insufficient", "immediate", "legacy"} {
		a.mp, a.hp, a.castNext, a.busyUntil = a.maxMP, a.maxHP, 0, 0
		s.mobs = []night.MobActor{{Zone: a.zoneKey, X: 25, Y: 32, HP: 100000, Max: 100000}}
		n.offered = contract.SupportedCaps
		skill := uint32(203)
		if mode == "legacy" {
			n.offered &^= contract.BitFieldUI
		} else if mode == "immediate" {
			skill = 202
		}
		sendFieldAction(t, n, 1, skill)
		start := groundCast(t, n, true)
		_, announced := u8(start[21])
		if announced != (mode != "legacy" && mode != "immediate") {
			t.Fatal("unexpected announcement", mode)
		}
		switch mode {
		case "dead":
			s.mobs[0].HP = 0
		case "move":
			fieldMove(t, n, 2, 24, 32, a.moveOrigin())
		case "insufficient":
			a.mp = 0
		}
		a.castE = 0
		n.step()
		groundCast(t, n, false)
		if (a.castNext > 0) != (mode == "legacy" || mode == "immediate") {
			t.Fatal("wrong commit after cancelled or legacy cast", mode, a.castNext)
		}
	}
}
