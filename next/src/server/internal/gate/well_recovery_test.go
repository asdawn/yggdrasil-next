package gate

import (
	"testing"
	"testing/synctest"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/sim"
	"reliquia/server/internal/wire"
)

func TestWellRetainsFieldRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, db, players := mazeFixture(t)
		n := players[0]
		a := n.act
		tr, err := db.Train(a.cid, progress.Reward{XP: progress.Total(180)})
		if err != nil {
			t.Fatal(err)
		}
		a.setTraining(tr)
		a.job, a.sex, a.x, a.y = 3, 2, 14, 32
		a.hunt.Book2, a.hunt.Book3, a.hunt.Book4 = true, true, true
		a.advances = 48
		n.writeSnapshot()
		a.hp, a.mp = a.maxHP, a.maxMP
		a.pots = night.Pots{HPUntil: 100, MPUntil: 80}
		s.mobs = []night.MobActor{leapMob(15, 32)}
		s.mobs[0].HP, s.mobs[0].Max = 1e7, 1e7
		s.cap = sim.Start()
		defer s.cap.Stop()
		synctest.Wait()
		walk := func(count int) {
			t.Helper()
			for range count {
				time.Sleep(time.Second / contract.TickHz)
				synctest.Wait()
				n.step()
			}
		}
		// The first arrow lands on tick 7, just before the slow step into camp.
		// A quick withdrawal and a five-tick run put us back in range on tick 13.
		fieldMoveAtPace(t, n, 2, 13, 32, a.moveOrigin(), 1)
		walk(2)
		sendFieldAction(t, n, 1, 306)
		leapFrame(t, n, wire.MsgCast)
		walk(6)
		if a.x != 13 || len(a.segs) != 2 || s.mobs[0].HP == s.mobs[0].Max {
			t.Fatalf("missing committed channel x=%d pending=%v hp=%d cast=%d", a.x, a.segs, s.mobs[0].HP, a.castE)
		}
		until, cd, hp, mp := a.segs[1].at, a.castNext, s.mobs[0].HP, a.mp
		n.enterRoad(false, true, false)
		if n.roadID == 0 {
			t.Fatal("well entry")
		}
		var b wire.Builder
		b.U32(1, a.scene)
		b.U32(2, n.roadID)
		b.U32(3, 1)
		b.U32(4, 0)
		b.U8(5, 128)
		body, _ := b.Bytes()
		n.handleRoadInput(body)
		if n.roadID != 0 {
			t.Fatal("well exit")
		}
		fieldMove(t, n, 2, 14, 32, a.moveOrigin())
		walk(5)
		now := int(s.cap.Tick())
		if now != 13 || a.x != 14 || until != 17 || a.casting || len(a.segs) != 0 || a.castNext != cd || a.mp != mp || a.pots.HPUntil != 100 || a.pots.MPUntil != 80 || s.mobs[0].HP != hp {
			t.Fatalf("withdrawal changed resources or replayed pending hits tick=%d x=%d until=%d cd=%d mp=%d/%d", now, a.x, until, a.castNext, a.mp, mp)
		}
		if a.busyUntil != until {
			t.Fatalf("recovery ends at %d instead of %d, tick %d", a.busyUntil, until, now)
		}
		expectCombatWait(t, n, 0, 1, contract.CodeBusy, uint16(until-now), uint16(cd-now))
		walk(until - now)
		sendFieldAction(t, n, 1, 0)
		if s.mobs[0].HP >= hp || !a.swing.Ready {
			t.Fatal("missing basic on release")
		}
	})
}

func TestWellRejectKeepsSegments(t *testing.T) {
	_, _, players := mazeFixture(t)
	n := players[0]
	a := n.act
	for _, id := range []int{203, 302, 205, 306, 605} {
		row, _ := night.SkillOf(id)
		last := row.Segs[len(row.Segs)-1]
		a.job, a.x, a.busyUntil, a.castNext = row.Job, 24, row.Rec, row.CD
		a.segs = []pendSeg{{at: last, skill: id}}
		until, _ := a.committedRecovery()
		n.enterRoad(false, true, false)
		if n.roadID != 0 || a.busyUntil != row.Rec || len(a.segs) != 1 {
			t.Fatal("failed join changed a pending strike", id)
		}
		a.x = 8
		n.enterRoad(false, true, false)
		if n.roadID == 0 || a.busyUntil != until || len(a.segs) != 0 || a.castNext != row.CD {
			t.Fatal("well changed recovery", id, a.busyUntil, until)
		}
		n.leaveRoadLocked(false)
	}
}
