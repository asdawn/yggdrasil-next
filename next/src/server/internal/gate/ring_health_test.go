package gate

import (
	"testing"
	"time"

	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

// Keep stationary characters in place during the handover. Normal movement,
// rescue or a clean disconnect would save HP and could hide a stale trail.
func TestRingHealthTakeover(t *testing.T) {
	for _, tc := range []string{"first wear", "remove and rewear", "break on return", "still injured", "maze", "tower"} {
		t.Run(tc, func(t *testing.T) {
			s, db, players := mazeFixture(t)
			old := players[0]
			a := old.act
			tr, err := db.Train(a.cid, progress.Reward{XP: progress.Total(80)})
			if err != nil {
				t.Fatal(err)
			}
			a.setTraining(tr)
			if err := db.SavePlace(a.cid, a.mapKey, a.x, a.y, a.board, 0); err != nil {
				t.Fatal(err)
			}
			const tpl = 1061080
			if _, err = db.GiveDrop(a.cid, tpl, 0, 2, 0); err != nil {
				t.Fatal(err)
			}
			old.loadPurse(a.cid)
			old.writeSnapshot()
			base := a.maxHP
			find := func() nxstore.Holding {
				t.Helper()
				holds, err := db.Holdings(a.cid)
				if err != nil {
					t.Fatal(err)
				}
				for _, h := range holds {
					if h.Tpl == tpl {
						return h
					}
				}
				t.Fatal("ring missing")
				return nxstore.Holding{}
			}
			wantHP, wantMax := base, base+85
			a.hp, a.mp = base, a.maxMP
			wantMap, wantX, wantY := a.mapKey, a.x, a.y
			switch tc {
			case "still injured":
				a.hp = base / 2
				wantHP = a.hp
				old.savePlace()
			case "maze":
				p := nxstore.DigSite{Map: a.mapKey, X: a.x, Y: a.y}
				s.installEvent(nxstore.MazeEvent{ID: 1, Site: p, Plan: "0", Expires: deadline(time.Now(), true)})
				if old.mazeAction(13) != 0 || a.maze.ID != 1 {
					t.Fatal("maze entry")
				}
			case "tower":
				a.mapKey = "tower"
				a.changeFloor(3)
				wantMap, wantX, wantY = "tower", 48, 32
				old.savePlace()
			}
			wear := func() { old.onItem(itemMoveRequest(t, a, find(), 2, nxstore.BoxEquip, 8)) }
			wear()
			if a.hp != wantHP || a.maxHP != wantMax {
				t.Fatal("initial wear", base, a.hp, a.maxHP)
			}
			switch tc {
			case "remove and rewear":
				a.hp = a.maxHP
				old.savePlace()
				old.onItem(itemMoveRequest(t, a, find(), 3, nxstore.BoxBag, 0))
				if a.hp != base || a.maxHP != base {
					t.Fatal("removal", base, a.hp, a.maxHP)
				}
				wear()
			case "break on return":
				if err := db.SetDur(find().IID, 13); err != nil {
					t.Fatal(err)
				}
				old.hurt(10 * a.maxHP)
				wantMax = base
				wantX, wantY = 8, 32
				if h := find(); h.Dur != 0 || a.x != 8 || a.y != 32 || a.accessories.luck != 0 {
					t.Fatal("break", h, a.x, a.y, a.accessories)
				}
			}
			if a.hp != wantHP || a.maxHP != wantMax {
				t.Fatal("live state", wantHP, wantMax, a.hp, a.maxHP)
			}
			saved, _, _, _, err := db.Trail(a.cid)
			if err != nil {
				t.Fatal(err)
			}
			next := &nxConn{s: s, aid: old.aid, conn: 3, offered: old.offered, out: make(chan []byte, 256)}
			s.track(next)
			var req wire.Builder
			req.Q(2, 0)
			req.Q(4, a.cid)
			req.U8(6, 1)
			body, err := req.Bytes()
			if err != nil || !next.selectPlayer(body) {
				t.Fatal("takeover", err)
			}
			next.mu.Lock()
			defer next.mu.Unlock()
			next.stopTickLocked()
			if next.act == nil || old.act != nil {
				t.Fatal("wrong connection")
			}
			fresh := next.act
			t.Logf("live %d/%d, saved %d, takeover %d/%d", a.hp, a.maxHP, saved, fresh.hp, fresh.maxHP)
			if saved != wantHP || fresh.hp != wantHP || fresh.maxHP != wantMax || fresh.mp != a.mp || fresh.mapKey != wantMap || fresh.x != wantX || fresh.y != wantY {
				t.Fatal("stale HP or position", saved, fresh.hp, fresh.maxHP, fresh.mp, fresh.mapKey, fresh.x, fresh.y)
			}
		})
	}
}
