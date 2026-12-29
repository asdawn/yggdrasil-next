package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/wire"
)

func TestPendingPartyInvite(t *testing.T) {
	for _, scenario := range []string{"replace", "timeout", "just_before", "captain_offline", "captain_returns", "captain_quits", "receiver_offline", "receiver_starts_party", "decline_after_join"} {
		t.Run(scenario, func(t *testing.T) {
			now := int64(1800000000049)
			c := newCityParties()
			c.nowMS = func() int64 { return now }
			act := func(id int64, verb byte, peer int64, want int) {
				t.Helper()
				if _, code := c.act(id, "member", verb, peer); code != want {
					t.Fatalf("cid=%d verb=%d peer=%d got %d want %d", id, verb, peer, code, want)
				}
			}
			act(1, 1, 0, 0)
			act(1, 2, 2, 0)
			act(2, 3, 0, 0)
			if scenario == "captain_returns" {
				c.disconnect(1)
				act(2, 2, 3, 0)
			} else {
				act(1, 2, 3, 0)
			}
			switch scenario {
			case "replace":
				act(4, 1, 0, 0)
				act(4, 2, 3, contract.CodeBusy)
				act(3, 3, 0, 0)
				if c.partyOf(3) != c.partyOf(1) {
					t.Fatal("pending invitation overwritten")
				}
				return
			case "timeout":
				now += 30000
			case "just_before":
				now += 29999
				act(3, 3, 0, 0)
				return
			case "captain_offline":
				c.disconnect(1)
				c.rejoin(1, "captain")
			case "captain_returns":
				c.rejoin(1, "captain")
			case "captain_quits":
				act(1, 5, 0, 0)
			case "receiver_offline":
				c.disconnect(3)
				c.rejoin(3, "invitee")
			case "receiver_starts_party":
				act(3, 1, 0, 0)
				act(3, 5, 0, 0)
			case "decline_after_join":
				act(3, 3, 0, 0)
				act(3, 4, 0, contract.CodeClaimed)
				return
			}
			act(3, 3, 0, contract.CodeUnmet)
		})
	}
}

func TestPartyInviteIdentity(t *testing.T) {
	now := int64(1800000000049)
	c := newCityParties()
	c.nowMS = func() int64 { return now }
	act := func(id int64, verb byte, peer, party, rev int64, want int) []memberNote {
		t.Helper()
		out, code := c.actRequest(id, "member", verb, peer, party, rev)
		if code != want {
			t.Fatalf("cid=%d verb=%d peer=%d got %d want %d", id, verb, peer, code, want)
		}
		return out
	}
	act(1, 1, 0, 0, 0, 0)
	old := act(1, 2, 2, 0, 0, 0)[1]
	now += 30000
	live := act(1, 2, 2, 0, 0, 0)[1]
	if old.Rev >= live.Rev {
		t.Fatal("reused expired request")
	}
	for _, verb := range []byte{3, 4} {
		act(2, verb, 0, old.Party, old.Rev, contract.CodeRevision)
		act(2, verb, 0, live.Party, 0, contract.CodeRevision)
		act(2, verb, 0, 0, live.Rev, contract.CodeRevision)
	}
	// Normal roster changes do not replace the invitation terms.
	act(1, 2, 3, 0, 0, 0)
	act(3, 3, 0, 0, 0, 0)
	act(2, 3, 0, live.Party, live.Rev, 0)
	if len(c.mates(1)) != 3 {
		t.Fatal("admission lost on roster change")
	}
}

func TestPartyDeclineSilence(t *testing.T) {
	now := int64(1800000000049)
	c := newCityParties()
	c.nowMS = func() int64 { return now }
	act := func(id int64, verb byte, peer int64, want int) {
		t.Helper()
		_, code := c.act(id, "member", verb, peer)
		if code != want {
			t.Fatalf("cid=%d verb=%d peer=%d got %d want %d", id, verb, peer, code, want)
		}
	}
	act(1, 1, 0, 0)
	act(1, 2, 2, 0)
	act(2, 4, 0, 0)
	act(1, 2, 2, contract.CodeBusy)
	if c.inviteBackoff(1, 2) != 1200 {
		t.Fatal("missing decline delay")
	}
	act(1, 2, 3, 0)
	act(4, 1, 0, 0)
	act(4, 2, 2, 0)
	act(2, 4, 0, 0)
	act(1, 5, 0, 0)
	act(1, 1, 0, 0)
	now += 59999
	act(1, 2, 2, contract.CodeBusy)
	if c.inviteBackoff(1, 2) != 1 {
		t.Fatal("delay not rounded up")
	}
	now++
	act(1, 2, 2, 0)
	if c.inviteBackoff(1, 2) != 0 {
		t.Fatal("expiry not released")
	}
}

func TestPartyInvitePrivateCancellation(t *testing.T) {
	s, _, players := mazeFixture(t)
	a, b := players[0], players[1]
	const leader = int64(900123)
	act := func(id int64, verb byte, peer int64) {
		t.Helper()
		if _, code := s.parties.act(id, "member", verb, peer); code != 0 {
			t.Fatal(id, verb, peer, code)
		}
	}
	act(leader, 1, 0)
	act(leader, 2, a.act.cid)
	act(a.act.cid, 3, 0)
	act(leader, 2, b.act.cid)
	act(leader, 2, 900124)
	s.pushNotes(s.parties.disconnect(leader))
	if len(a.out) != 2 || len(b.out) != 1 {
		t.Fatal("leaked cancellation details", len(a.out), len(b.out))
	}
	frame, _, err := wire.Decode(<-b.out)
	if err != nil || frame.ID != wire.MsgMember {
		t.Fatal(frame.ID, err)
	}
	fs, err := wire.Parse(frame.Body)
	if err != nil {
		t.Fatal(err)
	}
	row := wire.FieldMap(fs)
	cid, _ := qOf(row, 7)
	pid, _ := qOf(row, 9)
	state, ok := u8(row[16])
	if !ok || state != 0 || cid != b.act.cid || pid != s.parties.partyOf(a.act.cid) {
		t.Fatal("wrong recipient", cid, pid, state)
	}
}
