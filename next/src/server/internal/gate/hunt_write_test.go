package gate

import (
	"database/sql"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/wire"
)

func delayHuntWrites(t *testing.T, raw *sql.DB) func() {
	t.Helper()
	if _, err := raw.Exec("CREATE TRIGGER delay_hunt BEFORE UPDATE OF beasts ON roster BEGIN SELECT RAISE(ABORT,'hunt offline'); END"); err != nil {
		t.Fatal(err)
	}
	return func() {
		if _, err := raw.Exec("DROP TRIGGER delay_hunt"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHuntProgressReconnect(t *testing.T) {
	for _, tc := range []string{"reconnect", "second failure", "newer", "expired"} {
		t.Run(tc, func(t *testing.T) {
			s, db, raw, out := entryWorld(t)
			cid := out.Person.CID
			if err := db.SaveTrail(cid, 9, 4, pendingLessons); err != nil {
				t.Fatal(err)
			}
			n := entryActor(t, s, out)
			restore := delayHuntWrites(t, raw)
			a := n.act
			n.settleHuntKill(landHit{level: 1, eid: 1, killed: true, mx: a.x, my: a.y})
			if !a.trailDirty || a.hunt.Beasts != 10 || a.advances != lessonSecondRune || a.mp != a.maxMP {
				t.Fatal("fixture", a.hunt, a.advances)
			}
			n.endPlay(true)
			if _, k, f, kit, err := db.Trail(cid); err != nil || k != 9 || f != 4 || kit != pendingLessons {
				t.Fatal(k, f, kit, err)
			}
			if tc == "second failure" {
				again := entryActor(t, s, out)
				if again.act != nil || len(again.out) != 0 {
					t.Fatal("entered on stale count")
				}
				again.endPlay(true)
			}
			if err := db.AddBossProof(cid, 16); err != nil {
				t.Fatal(err)
			}
			restore()
			wantK, wantF, wantKit := 10, 5, 16|lessonSecondRune
			switch tc {
			case "newer":
				wantK, wantKit = 11, 16|2|4
				if err := db.SaveTrail(cid, wantK, 5, wantKit); err != nil {
					t.Fatal(err)
				}
			case "expired":
				if expired, ok := s.fieldHolds.byCID[cid]; ok {
					expired.expires = 0
					s.fieldHolds.byCID[cid] = expired
				}
				wantK, wantF, wantKit = 9, 4, 16|pendingLessons
			}
			for range 2 {
				next := entryActor(t, s, out)
				b := next.act
				if b == nil || b.trailDirty || b.hunt.Beasts != wantK || b.hunt.Fangs != wantF || b.advances != wantKit&^15 || b.hunt.Book3 != (wantKit&4 != 0) {
					t.Fatal("wrong resumed progress", tc)
				}
				if _, k, f, kit, err := db.Trail(cid); err != nil || k != wantK || f != wantF || kit != wantKit {
					t.Fatal(k, f, kit, err)
				}
				next.endPlay(true)
			}
		})
	}
}

func TestHuntProgressRetry(t *testing.T) {
	for _, when := range []string{"farm", "town", "claim", "disconnect", "takeover", "kill", "area"} {
		t.Run(when, func(t *testing.T) {
			s, db, raw, out := entryWorld(t)
			p := out.Person
			a := &actor{cid: p.CID, scene: out.Scene, job: 1, sex: 1, level: 10, x: 48, y: 48, mapKey: "grassland", zoneKey: "grassland.farm", hp: 200, maxHP: 200}
			n := &nxConn{s: s, act: a, aid: p.AID, conn: 1, offered: contract.SupportedCaps, out: make(chan []byte, 256)}
			s.conns = map[uint64]*nxConn{1: n}
			a.hunt.Beasts, a.hunt.Fangs = 9, 4
			n.saveTrail()
			check := func(k, f, kit int) {
				t.Helper()
				_, kills, fangs, got, err := db.Trail(p.CID)
				if err != nil || kills != k || fangs != f || got != kit {
					t.Fatal(kills, fangs, got, err)
				}
			}
			check(9, 4, 0)
			restore := delayHuntWrites(t, raw)
			reject := func(want uint16) {
				t.Helper()
				if got, _ := wire.U16(leapFrame(t, n, wire.MsgReject)[3]); got != want {
					t.Fatal("reason", got, want)
				}
			}
			if when == "farm" {
				gather := func() {
					var b wire.Builder
					b.U32(1, a.scene)
					b.U32(2, a.seq+1)
					b.U32(3, 0)
					b.U8(4, 1)
					body, err := b.Bytes()
					if err != nil {
						t.Fatal(err)
					}
					n.onInteract(body)
				}
				gather()
				if a.hunt.Fangs != 4 {
					t.Fatal("phantom fang", a.hunt.Fangs)
				}
				reject(contract.CodeBusy)
				restore()
				gather()
				check(9, 5, 0)
				return
			}
			hit := landHit{level: 10, eid: 1, dmg: 1, killed: true, mx: a.x, my: a.y}
			if when == "area" {
				a.castTrained = true
				n.settleCast(pendSeg{skill: 103}, []landHit{hit, hit}, nil, &killSide{})
			} else {
				n.settleHuntKill(hit)
			}
			if !a.hunt.Ready() {
				t.Fatal("lost kill")
			}
			check(9, 4, 0)
			if msg, _ := wire.Str(leapFrame(t, n, wire.MsgText)[6]); msg != "猎证暂未保存。下次击杀、回城或领书时重试。" {
				t.Fatal(msg)
			}
			checkPrivateHint(t, n, 0, "猎证", "")
			back := gateLink{"royalia", 48, 52}
			next := &nxConn{s: s, aid: n.aid, conn: 2, offered: n.offered}
			switch when {
			case "claim":
				n.travel(back)
				checkPrivateHint(t, n, 0, "猎证", "")
				offerBook(t, n, 2)
				reject(contract.CodeBusy)
			case "takeover":
				if got, _, err := next.claimPlayer(a.cid, 0, true); err != nil || got.Code != contract.CodeBusy || n.act != a {
					t.Fatal("handover lost unsaved hunt", got, err)
				}
			}
			restore()
			switch when {
			case "town", "area":
				n.travel(back)
				checkPrivateHint(t, n, 1, "猎证", "委托看板")
			case "claim":
				offerBook(t, n, 2)
				check(10, 5, 1)
				offerBook(t, n, 2)
				reject(contract.CodeClaimed)
				return
			case "disconnect":
				n.endPlay(true)
			case "takeover":
				if got, _, err := next.claimPlayer(a.cid, 0, true); err != nil || !got.OK {
					t.Fatal(got, err)
				}
			case "kill":
				n.settleHuntKill(hit)
			}
			want := 10
			if when == "kill" || when == "area" {
				want = 11
			}
			check(want, 5, 0)
			if a.trailDirty {
				t.Fatal("stale retry flag")
			}
		})
	}
}
