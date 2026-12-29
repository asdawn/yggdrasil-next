package gate

import (
	"testing"

	"reliquia/server/internal/wire"
)

// Drive the real per-connection projection with two live players and a held seat.
func TestPartyHoldProjection(t *testing.T) {
	s, _, players := mazeFixture(t)
	owner, other := players[0], players[1]
	a, b := owner.act.cid, other.act.cid
	const absent = 255
	const guest = int64(67890)
	const start = int64(1800000000049)
	now := start
	s.parties.nowMS = func() int64 { return now }
	act := func(cid int64, name string, verb byte, peer int64) []memberNote {
		t.Helper()
		notes, code := s.parties.act(cid, name, verb, peer)
		if code != 0 {
			t.Fatalf("cid=%d verb=%d code=%d", cid, verb, code)
		}
		return notes
	}
	check := func(n *nxConn, state byte, ms int) {
		t.Helper()
		count := 0
		for len(n.out) > 0 {
			f, _, err := wire.Decode(<-n.out)
			if err != nil || f.ID != wire.MsgMember {
				t.Fatal(f.ID, err)
			}
			fs, err := wire.Parse(f.Body)
			if err != nil {
				t.Fatal(err)
			}
			row := wire.FieldMap(fs)
			id, _ := qOf(row, 7)
			if id != guest {
				if _, ok := row[21]; ok {
					t.Fatal("hold timer on unrelated member")
				}
				continue
			}
			count++
			if len(row[16].Val) != 1 {
				t.Fatal("missing party state")
			}
			got := row[16].Val[0]
			timer, ok := wire.U16(row[21])
			if got != state || ok != (ms > 0) || int(timer) != ms {
				t.Fatalf("state=%d timer=%d want %d %d", got, timer, state, ms)
			}
			if got == 3 {
				hp, _ := wire.U32(row[18])
				job, _ := wire.U32(row[20])
				name, _ := wire.Str(row[13])
				if name != "guest" || hp != 0 || job != 0 {
					t.Fatal("inactive projection", name, hp, job)
				}
			}
		}
		if state == absent && count != 0 || state != absent && count != 1 {
			t.Fatalf("guest state %d got %d rows", state, count)
		}
	}
	act(a, "one", 1, 0)
	act(a, "one", 2, guest)
	act(guest, "guest", 3, 0)
	s.pushNotes(s.parties.disconnect(guest))
	check(owner, 3, 60000)
	now += 12345
	owner.syncPartyVitals()
	if len(owner.out) != 0 {
		t.Fatal("countdown alone repeated the roster")
	}
	s.pushNotes(act(a, "one", 2, b))
	check(owner, 3, 47655)
	check(other, absent, 0) // Invite only. No offline roster or health.
	s.pushNotes(act(b, "two", 3, 0))
	check(owner, 3, 47655)
	check(other, 3, 47655)
	now = start + 59999
	s.pushParty(b)
	check(other, 3, 1)
	check(owner, 3, 1)
	s.parties.rejoin(guest, "guest")
	s.pushParty(guest)
	check(other, 1, 0)
	check(owner, 1, 0)
	s.pushNotes(s.parties.leave(guest))
	check(other, 0, 0)
	check(owner, 0, 0)
	act(a, "one", 2, guest)
	act(guest, "guest", 3, 0)
	s.pushNotes(s.parties.disconnect(guest))
	check(other, 3, 60000)
	now += 60000
	other.act.partyNext = 0
	other.syncPartyVitals()
	if len(other.out) != 2 {
		t.Fatal("expired seat did not release", len(other.out))
	}
	check(other, absent, 0)
}
