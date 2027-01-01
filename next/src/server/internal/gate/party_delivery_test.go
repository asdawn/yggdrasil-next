package gate

import (
	"bytes"
	"errors"
	"testing"

	"reliquia/server/internal/next/night"
	"reliquia/server/internal/wire"
)

// Keep the displaced socket in the server map with its old actor attached.
// Notifications must route to the directory's selected connection only.
func TestPartyRecipientSelection(t *testing.T) {
	s, db, players := mazeFixture(t)
	source, old := players[0], players[1]
	a, b := source.act, old.act
	b.hp = 200
	source.noteLocked()
	old.noteLocked()
	joinBossParty(t, s, a, b)
	pending := s.captureBlessing(&partyBlessing{source: a.cid, zone: a.zoneKey, x: a.x, y: a.y, heal: 10, shield: 5})
	seat, err := s.dir.Select(old.aid, b.cid, 0, true, 3)
	if err != nil || !seat.OK || seat.Replaced != old.conn {
		t.Fatal("takeover", seat, err)
	}
	clone := *b
	current := &nxConn{conn: 3, s: s, act: &clone, aid: old.aid, offered: old.offered, out: make(chan []byte, 500)}
	s.track(current)
	s.pushParty(a.cid)
	leapFrame(t, current, wire.MsgMember)
	if len(old.out) != 0 {
		t.Fatal("roster delivered to replaced socket")
	}
	before := clone.hp
	source.blessPeers(pending)
	if clone.hp <= before || clone.barrier == 0 || b.hp != before || b.barrier != 0 || len(old.out) != 0 {
		t.Fatal("wrong heal", clone.hp, b.hp)
	}
	money, rev, err := db.GrantCoin(b.cid, 91)
	if err != nil {
		t.Fatal(err)
	}
	s.refreshContributors(killSide{coins: []coinGrant{{cid: b.cid, coins: money, rev: rev}}})
	if clone.coins != money || b.coins != 0 || len(old.out) != 0 {
		t.Fatal("wrong wallet", clone.coins, b.coins)
	}
	batch := clone.batch
	money, rev, err = db.GrantCoin(b.cid, 17)
	if err != nil {
		t.Fatal(err)
	}
	s.refreshContributors(killSide{proofs: map[int64]int{b.cid: 16}, xp: xpShares{b.cid: 100}, coins: []coinGrant{{cid: b.cid, coins: money, rev: rev}}})
	if clone.batch != batch+1 || clone.coins != money || clone.walletRev != rev || clone.advances&16 == 0 || b.advances != 0 || len(old.out) != 0 {
		t.Fatal("proof and XP", batch, clone.batch, clone.advances, b.advances)
	}
	// A seat can disappear between lookup and delivery.
	s.untrack(current)
	s.refreshContributors(killSide{coins: []coinGrant{{cid: b.cid, coins: money + 1, rev: rev + 1}}})
	if clone.coins != money || b.coins != 0 {
		t.Fatal("missing connection fell back to stale socket")
	}
}

func TestPartyGrantOrder(t *testing.T) {
	var side killSide
	// A purchase may have lowered the balance at a newer revision.
	for _, g := range []coinGrant{{9, 180, 3}, {7, 100, 2}, {9, 110, 4}, {7, 80, 1}, {9, 130, 4}} {
		side.addCoin(g)
	}
	if len(side.coins) != 2 || side.coins[0] != (coinGrant{9, 110, 4}) || side.coins[1] != (coinGrant{7, 100, 2}) {
		t.Fatal("wrong wallet order", side.coins)
	}
}

func TestPartyAreaWalletProjection(t *testing.T) {
	t.Run("wallet", func(t *testing.T) { checkAreaWallet(t, false) })
	t.Run("shared XP", func(t *testing.T) { checkAreaWallet(t, true) })
}

func checkAreaWallet(t *testing.T, assist bool) {
	n, first, second := clericParty(t)
	s, a := n.s, n.act
	if _, code := s.parties.act(a.cid, a.name, 2, second.act.cid); code != 0 {
		t.Fatal(code)
	}
	if _, code := s.parties.act(second.act.cid, second.act.name, 3, 0); code != 0 {
		t.Fatal(code)
	}
	peers := []*nxConn{first, second}
	var before [2]coinGrant
	for i, p := range peers {
		b := p.act
		b.x = a.x + 7 // outside healing range, still eligible for a currency share
		p.noteLocked()
		p.loadPurse(b.cid)
		before[i] = coinGrant{cid: b.cid, coins: b.coins, rev: b.walletRev}
	}
	s.mobs = nil
	for i := 0; i < 6; i++ {
		m := leapMob(a.x+1+i/3, a.y+[]int{0, 1, -1}[i%3])
		m.Level, m.HP, m.Max = 145, 1, 1
		s.mobs = append(s.mobs, m)
	}
	if assist {
		for i := range s.mobs {
			m := &s.mobs[i]
			m.HP, m.Max = 2, 2
			if hit := s.resolveHit(first.act, m, i, 1); hit.dmg != 1 || hit.killed {
				t.Fatal("assist", hit)
			}
		}
	}
	clericCast(t, n, 405, 1)
	piles := 0
	for _, it := range s.ground {
		if it.Owner == a.cid && it.Coin > 0 {
			piles++
		}
	}
	if piles != 6 {
		t.Fatal("killer's piles", piles)
	}
	for i, p := range peers {
		b := p.act
		balance, rev, err := s.dir.Wallet(b.cid)
		if err != nil || balance <= before[i].coins || rev != before[i].rev+6 || b.coins != balance || b.walletRev != rev {
			t.Fatal("missing grant", i, balance, rev, err)
		}
		tr, err := s.dir.Training(b.cid)
		if err != nil || (tr.XP > 0) != assist || tr.Training != b.training {
			t.Fatal("team XP", tr, b.training, err)
		}
		var coins, version, xp int64
		count, ends := 0, 0
		for len(p.out) > 0 {
			f, _, err := wire.Decode(<-p.out)
			if err != nil {
				t.Fatal(err)
			}
			if f.ID == wire.MsgEnd {
				ends++
			}
			if f.ID == wire.MsgSelf {
				fields, err := wire.Parse(f.Body)
				if err != nil {
					t.Fatal(err)
				}
				m := wire.FieldMap(fields)
				xp, _ = qOf(m, 13)
				coins, _ = qOf(m, 21)
				version, _ = qOf(m, 23)
				count++
			}
		}
		if count != 1 || ends != 1 || coins != balance || version != rev || xp != int64(tr.XP) {
			t.Errorf("peer %d got %d SELF, %d END, %d/%d want %d/%d, XP %d want %d", i, count, ends, coins, version, balance, rev, xp, tr.XP)
		}
	}
}

func TestPartyCoinPerKill(t *testing.T) {
	s, db, players := mazePartyFixture(t, 5)
	n := players[0]
	for _, p := range players {
		p.noteLocked()
		p.loadPurse(p.act.cid)
	}
	// Join order differs from CID order.
	order := []int{3, 1, 4, 2}
	joinBossParty(t, s, n.act, players[order[0]].act)
	for _, i := range order[1:] {
		b := players[i].act
		if _, code := s.parties.act(n.act.cid, n.act.name, 2, b.cid); code != 0 {
			t.Fatal(code)
		}
		if _, code := s.parties.act(b.cid, b.name, 3, 0); code != 0 {
			t.Fatal(code)
		}
	}
	commits := 0
	db.Hook = func() error { commits++; return nil }
	hit := landHit{level: 2, eid: 1, mx: 24, my: 32, killed: true} // 140 AQUA
	for night.Basis(n.act.cid, hit.eid, int(s.cap.Tick()), "gear") < 2000 {
		hit.eid++
	}
	for k := 1; k <= 6; k++ {
		side := n.payKill(hit)
		if commits != k || len(side.coins) != 4 {
			t.Fatal(k, commits, side.coins)
		}
		for j, idx := range order {
			a := players[idx].act
			want := coinGrant{a.cid, a.coins + 28*int64(k), a.walletRev + int64(k)}
			if side.coins[j] != want {
				t.Fatal("incorrect grant", side.coins, want)
			}
		}
	}
	// A public player on another map and a private seat receive nothing.
	players[4].act.mapKey = "cave"
	players[4].noteLocked()
	players[2].act.mapKey = ""
	players[2].noteLocked()
	side := n.payKill(hit)
	if commits != 7 || len(side.coins) != 2 {
		t.Fatal(commits, side.coins)
	}
	for _, i := range order {
		a := players[i].act
		coins, rev, err := db.Wallet(a.cid)
		extra := int64(0)
		if i == 3 || i == 1 {
			extra = 1
		}
		if err != nil || coins != a.coins+6*28+46*extra || rev != a.walletRev+6+extra {
			t.Fatal(i, coins, rev, err)
		}
	}
	// The killer keeps both remainder coins in their last pile.
	piles, total := 0, int64(0)
	for _, it := range s.ground {
		if it.Owner == n.act.cid && it.Coin > 0 {
			piles++
			total += it.Coin
		}
	}
	if piles != 7 || total != 6*28+48 {
		t.Fatal("private piles", piles, total)
	}
	db.Hook = func() error { return errors.New("commit failed") }
	side = n.payKill(hit)
	db.Hook = nil
	if len(side.coins) != 0 {
		t.Fatal("published uncommitted wallets", side.coins)
	}
	f := spawnFrame(t, n, wire.MsgText)
	fields, err := wire.Parse(f.Body)
	if err != nil {
		t.Fatal(err)
	}
	if msg, _ := wire.Str(wire.FieldMap(fields)[6]); msg != "本次队友分币保存失败。" {
		t.Fatal(msg)
	}
}

func TestPartyCoinPerSegment(t *testing.T) {
	s, db, players := mazePartyFixture(t, 3)
	n, a := players[0], players[0].act
	joinBossParty(t, s, a, players[1].act)
	b := players[2].act
	if _, code := s.parties.act(a.cid, a.name, 2, b.cid); code != 0 {
		t.Fatal(code)
	}
	if _, code := s.parties.act(b.cid, b.name, 3, 0); code != 0 {
		t.Fatal(code)
	}
	for _, p := range players {
		p.noteLocked()
		p.loadPurse(p.act.cid)
	}
	// A later damage segment with no remaining XP or practice isolates
	// automatic credits from training. Each overlevel kill pays 65% of 140,
	// leaving 91 = 31 for the killer and 30 for each of two teammates.
	a.level, a.castTrained = 80, true
	var lands []landHit
	for i := 1; i <= 6; i++ {
		lands = append(lands, landHit{eid: uint32(i), mx: 24, my: 32, dmg: 1, level: 2, killed: true})
	}
	for _, fail := range []bool{true, false} {
		calls := 0
		db.Hook = func() error {
			calls++
			if fail {
				return errors.New("rollback")
			}
			return nil
		}
		var side killSide
		hits := n.settleCast(pendSeg{skill: 302}, lands, nil, &side)
		db.Hook = nil
		if calls != 1 || len(hits) != 6 {
			t.Fatal("segment", calls, len(hits))
		}
		paid := int64(6)
		if fail {
			paid = 0
			if len(side.coins) != 0 {
				t.Fatal("uncommitted projection", side.coins)
			}
			if len(n.out) != 1 {
				t.Fatal("expected one failure notice", len(n.out))
			}
			f, _, err := wire.Decode(<-n.out)
			if err != nil || f.ID != wire.MsgText || !bytes.Equal(f.Body, textBody(a.scene, 0, "猎场", "本次队友分币保存失败。")) {
				t.Fatal("unexpected coin failure notice", f.ID, err)
			}
		} else if len(side.coins) != 2 {
			t.Fatal("expected one wallet per teammate", side.coins)
		}
		for _, p := range players[1:] {
			peer := p.act
			bal, rev, err := db.Wallet(peer.cid)
			if err != nil || bal != peer.coins+30*paid || rev != peer.walletRev+paid {
				t.Fatal("wallet", peer.cid, bal, rev, err)
			}
			if !fail {
				got := side.coinFor(peer.cid)
				if got == nil || got.coins != bal || got.rev != rev {
					t.Fatal("missing wallet", got, bal, rev)
				}
			}
			if len(p.out) != 0 {
				t.Fatal("early projection")
			}
		}
	}
	piles := 0
	for _, it := range s.ground {
		if it.Coin > 0 {
			if it.Owner != a.cid || it.Coin != 31 {
				t.Fatal("wrong remainder", it)
			}
			piles++
		}
	}
	if piles != 12 {
		t.Fatal("killer's piles", piles)
	}
}

func TestPartyRosterLeaveNotice(t *testing.T) {
	s, _, p := mazeFixture(t)
	owner, guest := p[0], p[1]
	a, b := owner.act, guest.act
	joinBossParty(t, s, a, b)
	owner.noteLocked()
	guest.noteLocked()
	var req wire.Builder
	req.Q(3, b.cid)
	body, err := req.Bytes()
	if err != nil || !guest.leavePlayer(body) || guest.act != nil {
		t.Fatal("leave", err)
	}
	for _, n := range p {
		count := 0
		roster := false
		for len(n.out) > 0 {
			frame, _, err := wire.Decode(<-n.out)
			if err != nil {
				t.Fatal(err)
			}
			switch frame.ID {
			case wire.MsgPresence:
				roster = true
			case wire.MsgMember:
				fields, err := wire.Parse(frame.Body)
				if err != nil {
					t.Fatal(err)
				}
				row := wire.FieldMap(fields)
				if id, _ := qOf(row, 7); id == b.cid {
					if state, ok := u8(row[16]); !ok || state != 0 || roster {
						t.Fatal("departure order", state, roster)
					}
					count++
				}
				if hp, _ := wire.U32(row[18]); n == guest && hp != 0 {
					t.Fatal("party health after leaving", hp)
				}
			}
		}
		if count != 1 || roster != (n == guest) {
			t.Fatal("leave notification", n.conn, count, roster)
		}
	}
}
