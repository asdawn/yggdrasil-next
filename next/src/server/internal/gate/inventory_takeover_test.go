package gate

import (
	"errors"
	"slices"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func TestGroundCoinTakeover(t *testing.T) {
	s, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	n.loadPurse(a.cid)
	old, version, bag := a.coins, a.walletRev, a.bagRev
	pile := s.spawnGround(groundItem{MapKey: a.mapKey, X: a.x, Y: a.y, Owner: a.cid, Coin: 147}, int64(s.cap.Tick()))
	taken, err := s.dir.Select(n.aid, a.cid, 0, true, 3)
	if err != nil || !taken.OK || taken.Replaced != n.conn {
		t.Fatal("takeover", taken, err)
	}
	assertRejected := func(want uint16) {
		t.Helper()
		n.onPick(pickRequest(t, a, pile))
		coin, rev, err := db.Wallet(a.cid)
		if err != nil || coin != old || rev != version || a.coins != old || a.walletRev != version || len(s.ground) != 1 || s.ground[0] != pile {
			t.Fatal("failed pickup changed coin or pile", coin, rev, s.ground, err)
		}
		if code, _ := wire.U16(leapFrame(t, n, wire.MsgReject)[3]); code != want {
			t.Fatal("pickup rejection", code, want)
		}
	}
	assertRejected(contract.CodeOwner)
	delete(s.conns, n.conn)
	n.conn, a.scene = 3, taken.Scene
	s.conns[n.conn] = n
	db.Hook = func() error { return errors.New("interrupt coin pickup") }
	assertRejected(contract.CodeClosed)
	db.Hook = nil
	body := pickRequest(t, a, pile)
	n.onPick(body)
	got := leapFrame(t, n, wire.MsgPicked)
	if id, _ := qOf(got, 2); id != pile.ID {
		t.Fatal("wrong receipt id", id)
	}
	if value, _ := wire.U32(got[5]); int64(value) != pile.Coin {
		t.Fatal("wrong pickup value", value)
	}
	n.onPick(body)
	if code, _ := wire.U16(leapFrame(t, n, wire.MsgReject)[3]); code != contract.CodeMissing {
		t.Fatal("replay", code)
	}
	coin, rev, err := db.Wallet(a.cid)
	if err != nil || coin != old+pile.Coin || rev != version+1 || a.coins != coin || a.walletRev != rev || a.bagRev != bag || len(s.ground) != 0 {
		t.Fatal("current owner pickup", coin, rev, s.ground, err)
	}
}

// A queued command can still name the right scene, revision and item while
// its connection no longer owns the character. Check the actual handlers.
func TestInventoryTakeover(t *testing.T) {
	for _, action := range []string{"salvage", "engrave", "clear", "gem", "elven", "drink", "mend"} {
		t.Run(action, func(t *testing.T) {
			s, db, players := mazeFixture(t)
			n := players[0]
			a := n.act
			a.mapKey, a.zoneKey, a.x, a.y, a.hp = "royalia", "royalia.city", 27, 35, 10
			if _, _, err := db.GrantCoin(a.cid, 100000); err != nil {
				t.Fatal(err)
			}
			rows := func() []nxstore.Holding {
				t.Helper()
				holds, err := db.Holdings(a.cid)
				if err != nil {
					t.Fatal(err)
				}
				return holds
			}
			get := func(tpl int) nxstore.Holding {
				t.Helper()
				for _, h := range rows() {
					if h.Tpl == tpl {
						return h
					}
				}
				t.Fatal("missing", tpl)
				return nxstore.Holding{}
			}
			give := func(tpl, grade int) nxstore.Holding {
				t.Helper()
				if _, err := db.GiveDrop(a.cid, tpl, 0, grade, 0); err != nil {
					t.Fatal(err)
				}
				return get(tpl)
			}
			var issue func()
			switch action {
			case "salvage":
				h := give(1061001, 2)
				issue = func() { n.onItem(itemMoveRequest(t, a, h, 13, 0, 2)) }
			case "engrave", "clear":
				w := get(1001001)
				src := give(2000033, 0)
				give(nxstore.RunePowder, 0)
				verb := byte(11)
				if action == "clear" {
					_, err := db.Engrave(a.cid, nxstore.Etch{Source: src.IID, SourceRev: src.Rev, Slot: src.Slot, Weapon: w.IID, WeaponRev: w.Rev}, s.pack.Runes)
					if err != nil {
						t.Fatal(err)
					}
					src = give(nxstore.RunePowder, 0)
					w = get(1001001)
					verb = 12
				}
				issue = func() { n.onItem(itemTargetRequest(t, a, src, verb, nxstore.BoxEquip, 1, w)) }
			case "gem":
				h := give(1001003, 1)
				gem := give(nxstore.GemLife, 0)
				issue = func() { n.onItem(itemTargetRequest(t, a, gem, 14, nxstore.BoxBag, h.Slot, h)) }
			case "elven":
				a.mapKey = "sylvan"
				for range 3 {
					give(2000031, 0)
				}
				src := get(2000031)
				pattern := nxstore.Holding{IID: 1<<12 | 1<<6 | 1, Rev: 250}
				issue = func() { n.onItem(itemTargetRequest(t, a, src, 15, nxstore.BoxBag, 2100101, pattern)) }
			case "drink":
				h := give(2100001, 0)
				issue = func() { drinkHeld(t, n, h, 1, h.Rev) }
			case "mend":
				h := give(1001003, 1)
				if err := db.SetDur(h.IID, 600); err != nil {
					t.Fatal(err)
				}
				h = get(h.Tpl)
				issue = func() {
					n.onPrice(mendPeerRequest(a, h))
					leapFrame(t, n, wire.MsgQuote)
					if a.quoteTotal <= 0 {
						t.Fatal("expected a paid repair")
					}
					n.onConfirm(forgeAccept(a))
				}
			}
			n.loadPurse(a.cid)
			state := func() [3]int64 {
				t.Helper()
				bag, err := db.BagRev(a.cid)
				if err != nil {
					t.Fatal(err)
				}
				coin, rev, err := db.Wallet(a.cid)
				if err != nil {
					t.Fatal(err)
				}
				return [3]int64{bag, coin, rev}
			}
			before, holds, hp, pots := state(), rows(), a.hp, a.pots
			out, err := s.dir.Select(n.aid, a.cid, 0, true, 3)
			if err != nil || !out.OK || out.Replaced != n.conn {
				t.Fatal(out, err)
			}
			issue()
			if got := state(); got != before || !slices.Equal(holds, rows()) || hp != a.hp || pots != a.pots {
				t.Fatal("old connection changed bag, coin or health", before, got, hp, a.hp)
			}
			code, _ := wire.U16(leapFrame(t, n, wire.MsgReject)[3])
			if code != contract.CodeOwner {
				t.Fatal("expected ownership rejection", code)
			}
			delete(s.conns, n.conn)
			n.conn, a.scene = 3, out.Scene
			s.conns[n.conn] = n
			issue()
			if got := state(); got[0] != before[0]+1 || slices.Equal(holds, rows()) {
				t.Fatal("current owner failed", before, got)
			}
		})
	}
}
