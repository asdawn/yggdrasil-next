package gate

import (
	"testing"

	"reliquia/server/internal/contract"
)

func TestPartyProtectedSlots(t *testing.T) {
	for _, test := range []string{"invite", "accept", "leadership", "all_away", "last_leaves"} {
		t.Run(test, func(t *testing.T) {
			c := newCityParties()
			act := func(cid int64, verb byte, peer int64, want int) {
				t.Helper()
				if _, got := c.act(cid, "member", verb, peer); got != want {
					t.Fatalf("member %d verb %d peer %d got %d want %d", cid, verb, peer, got, want)
				}
			}
			act(1, 1, 0, 0)
			pid := c.partyOf(1)
			for id := int64(2); id <= 5; id++ {
				if id == 5 && test == "accept" {
					act(1, 2, 6, 0)
				}
				act(1, 2, id, 0)
				act(id, 3, 0, 0)
			}
			if test == "accept" {
				c.disconnect(5)
				act(6, 3, 0, contract.CodeFull)
				c.rejoin(5, "fifth")
				if c.partyOf(5) != pid || len(c.mates(1)) != 5 {
					t.Fatal("reserved slot stolen")
				}
				return
			}
			c.disconnect(1)
			if c.partyOf(1) != 0 || len(c.mates(2)) != 4 {
				t.Fatal("held seat counted as an active member")
			}
			switch test {
			case "invite":
				act(2, 2, 6, contract.CodeFull)
			case "leadership":
				c.disconnect(2)
				c.rejoin(2, "second")
			case "all_away":
				for id := int64(2); id <= 5; id++ {
					c.disconnect(id)
				}
				c.rejoin(4, "fourth")
			case "last_leaves":
				for id := int64(2); id <= 5; id++ {
					act(id, 5, 0, 0)
				}
			}
			c.rejoin(1, "leader")
			if c.partyOf(1) != pid || c.parties[pid].p.Leader != "1" {
				t.Fatal("original leader lost the reserved seat or authority", c.notesFor(1))
			}
		})
	}
}

func TestPartySeatExpiryAtMillisecond(t *testing.T) {
	for _, test := range []string{"just_before", "at_expiry", "all_offline"} {
		t.Run(test, func(t *testing.T) {
			const start = int64(1800000000049)
			now := start
			c := newCityParties()
			c.nowMS = func() int64 { return now }
			act := func(id int64, verb byte, peer int64, want int) {
				t.Helper()
				if _, got := c.act(id, "member", verb, peer); got != want {
					t.Fatalf("cid=%d verb=%d peer=%d got %d want %d", id, verb, peer, got, want)
				}
			}
			act(1, 1, 0, 0)
			pid := c.partyOf(1)
			for i := int64(2); i <= 5; i++ {
				act(1, 2, i, 0)
				act(i, 3, 0, 0)
			}
			c.disconnect(1)
			if test == "all_offline" {
				for i := int64(2); i <= 5; i++ {
					c.disconnect(i)
				}
				now = start + 60000
				c.rejoin(1, "leader")
				if len(c.parties) != 0 || len(c.who) != 0 {
					t.Fatal("fully expired party retained")
				}
				return
			}
			now = start + 59999
			act(2, 2, 6, contract.CodeFull)
			if test == "just_before" {
				c.rejoin(1, "leader")
				if c.partyOf(1) != pid || c.parties[pid].p.Leader != "1" {
					t.Fatal("seat released too early")
				}
				return
			}
			now++
			act(2, 2, 6, 0)
			act(6, 3, 0, 0)
			c.rejoin(1, "leader")
			if c.partyOf(1) != 0 || c.partyOf(6) != pid || c.parties[pid].p.Leader != "2" {
				t.Fatal("expired seat reclaimed", c.notesFor(6))
			}
		})
	}
}
