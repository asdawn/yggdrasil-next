package gate

import (
	"testing"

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
	source.blessPeers(&partyBlessing{source: a.cid, zone: a.zoneKey, x: a.x, y: a.y, heal: 10, shield: 5})
	if clone.hp <= before || clone.barrier == 0 || b.hp != before || b.barrier != 0 || len(old.out) != 0 {
		t.Fatal("wrong heal", clone.hp, b.hp)
	}
	money, rev, err := db.GrantCoin(b.cid, 91)
	if err != nil {
		t.Fatal(err)
	}
	s.grantPeers([]coinGrant{{cid: b.cid, coins: money, rev: rev}})
	if clone.coins != money || b.coins != 0 || len(old.out) != 0 {
		t.Fatal("wrong wallet", clone.coins, b.coins)
	}
	batch := clone.batch
	s.refreshContributors(killSide{proofs: map[int64]int{b.cid: 16}, xp: xpShares{b.cid: 100}})
	if clone.batch != batch+1 || clone.advances&16 == 0 || b.advances != 0 || len(old.out) != 0 {
		t.Fatal("proof and XP", batch, clone.batch, clone.advances, b.advances)
	}
	// A seat can disappear between lookup and delivery.
	s.untrack(current)
	s.grantPeers([]coinGrant{{cid: b.cid, coins: money + 1, rev: rev + 1}})
	if clone.coins != money || b.coins != 0 {
		t.Fatal("missing connection fell back to stale socket")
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
