package gate

import (
	"errors"
	"testing"

	"reliquia/server/internal/directory"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/wire"
)

func TestBossProofParticipants(t *testing.T) {
	s, _, players := mazeFixture(t)
	a, b := players[0].act, players[1].act
	a.mapKey, a.zoneKey = "elfwood", "elfwood.post"
	// Include enough expired or missing seats to force the large roster path.
	hits := attackers{a.cid: {}, b.cid: {}}
	for i := int64(1); i < 20; i++ {
		hits[b.cid+i] = contribution{}
	}
	check := func(want bool) {
		t.Helper()
		got := s.proofHelpers(a, hits)
		if want && (len(got) != 1 || got[0] != b.cid) || !want && len(got) > 0 {
			t.Fatal("proof candidate", got, b.cid, want)
		}
	}
	for _, tc := range []struct {
		key   string
		x, hp int
		ok    bool
	}{
		{"elfwood", 72, 20, true},
		{"elfwood", 72, 0, false},
		{"elfwood", 8, 20, false},   // camp
		{"elfwood", 240, 20, false}, // same map, another zone
		{"cave", 72, 20, false},
		{"", 72, 20, false},
		{"elfwood", 72, 20, true},
	} {
		s.dir.Note(b.cid, tc.x, 32, tc.hp, 50, b.name, tc.key, 0, 0, 0, directory.Outfit{})
		check(tc.ok)
	}
	delete(hits, b.cid)
	check(false)
	hits = attackers{a.cid: {}, b.cid: {}}
	check(true)
	s.dir.DropConn(players[1].conn)
	check(false)
}

func TestBossProofDeliveryOnlyAfterCommit(t *testing.T) {
	s, db, players := mazeFixture(t)
	killer, helper := players[0], players[1]
	a, b := killer.act, helper.act
	for _, n := range players {
		p := n.act
		p.mapKey, p.zoneKey, p.x, p.y = "sands", "sands.temple", 648, 32
		n.noteLocked()
	}
	ledger := attackers{a.cid: {}, b.cid: {}}
	var side killSide
	db.Hook = func() error { return errors.New("proof write interrupted") }
	killer.awardBossProof(&side, ledger, 16)
	db.Hook = nil
	s.refreshContributors(side)
	if len(side.proofs) != 0 || a.advances != 0 || b.advances != 0 || len(helper.out) != 0 {
		t.Fatal("uncommitted proof published", side.proofs, a.advances, b.advances)
	}
	if len(killer.out) != 1 {
		t.Fatal("missing proof error")
	}
	frame, _, err := wire.Decode(<-killer.out)
	if err != nil || frame.ID != wire.MsgText {
		t.Fatal("missing proof warning", err)
	}
	if err := s.dir.AddBossProof(killer.aid, a.cid, helper.conn, 16, b.cid); err == nil {
		t.Fatal("stale finisher awarded helper")
	}
	for _, p := range []*actor{a, b} {
		if _, _, _, kit, err := db.Trail(p.cid); err != nil || kit != 0 {
			t.Fatal("unexpected proof", kit, err)
		}
	}
	killer.awardBossProof(&side, ledger, 16)
	if a.advances != 16 || side.proofs[b.cid] != 16 || b.advances != 0 {
		t.Fatal("not committed", a.advances, b.advances, side.proofs)
	}
	helper.roadID = 1
	s.refreshContributors(side)
	if b.advances != 16 || len(helper.out) != 0 {
		t.Fatal("private room delivery", b.advances, len(helper.out))
	}
}

func TestBossAssistBeforeNotification(t *testing.T) {
	for _, tc := range []struct {
		zone, name   string
		before, mask int
	}{
		{"elfwood.post", "破门兽", 32, 16},
		{"sands.temple", "深海守卫", 16, 32 | 4<<honoursShift},
	} {
		t.Run(tc.zone, func(t *testing.T) {
			s, db, players := mazeFixture(t)
			killer, helper := players[0], players[1]
			a, b := killer.act, helper.act
			var eid uint32
			for i, m := range s.mobs {
				if m.Zone == tc.zone && m.Name == tc.name && m.Elite {
					eid = uint32(i + 1)
					break
				}
			}
			if eid == 0 {
				t.Fatal("missing objective", tc.name)
			}
			m := &s.mobs[eid-1]
			for _, n := range players {
				p := n.act
				tr, err := db.Train(p.cid, progress.Reward{XP: progress.Total(140)})
				if err != nil {
					t.Fatal(err)
				}
				p.setTraining(tr)
				p.mapKey, p.zoneKey, p.x, p.y = parentOf(m.Zone), m.Zone, m.X, m.Y
				n.noteLocked()
			}
			b.hunt.Beasts, b.hunt.Fangs, b.hunt.Book2, b.hunt.Choice = 37, 5, true, "move"
			b.advances = tc.before | 256
			helper.saveTrail()
			m.HP = 100000
			attackBoss(t, helper, eid, 0)
			if m.HP >= 100000 || m.HP <= 0 {
				t.Fatal("helper failed to hit")
			}
			m.HP = 1
			a.critTick = int(s.cap.Tick())
			hit := s.strikeOne(a, 10000, 0, true, eid)
			if !hit.killed {
				t.Fatal("finisher failed", hit)
			}
			side := killer.settleHuntKill(hit)
			if side.proofs[b.cid] != tc.mask {
				t.Fatal("not credited", side.proofs)
			}
			// The helper can finish another hunt, then disconnect after the
			// confirmed kill but before its notification reaches this socket.
			b.recordBeast()
			helper.saveTrail()
			helper.disconnected()
			s.refreshContributors(side)
			next := &nxConn{s: s, aid: helper.aid, conn: 3, offered: helper.offered, out: make(chan []byte, 256)}
			s.track(next)
			var req wire.Builder
			req.Q(2, 0)
			req.Q(4, b.cid)
			req.U8(6, 1)
			body, err := req.Bytes()
			if err != nil || !next.selectPlayer(body) {
				t.Fatal("reconnect", err)
			}
			next.mu.Lock()
			defer next.mu.Unlock()
			next.stopTickLocked()
			fresh := next.act
			want := tc.before | tc.mask | 256
			if fresh == nil {
				t.Fatal("missing actor")
			}
			t.Logf("earned %d, expected %d, restored %d", tc.mask, want, fresh.advances)
			if fresh.advances != want || !fresh.knows(105) || !fresh.knows(106) || fresh.hunt.Beasts != 38 || fresh.hunt.Fangs != 5 || !fresh.hunt.Book2 || fresh.hunt.Choice != "move" || fresh.checkpoint() != 10 {
				t.Fatal("lost promotion or hunt progress", fresh.advances, fresh.hunt)
			}
		})
	}
}
