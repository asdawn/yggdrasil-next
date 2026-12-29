package gate

import (
	"testing"

	"reliquia/server/internal/sim/road"
	"reliquia/server/internal/wire"
)

func waterworksParty(t testing.TB) (road.State, []road.Event) {
	t.Helper()
	var room road.Session
	room.EnterVault(1)
	var events []road.Event
	for i := 1; i <= 3; i++ {
		c := road.Chapter{Socket: byte(i), Forged: 7, Tempered: 7}
		if !room.JoinLoadout(1000000000+i, i, false, road.Progress{Chapter: c}) {
			t.Fatal("join")
		}
		for range 4 {
			events = append(events, road.Event{Kind: "protect", ID: 1000000000 + i, Value: 1000000003})
		}
	}
	v := room.Snapshot()
	v.Tick = 999999
	v.Vault.Elapsed = v.Tick
	v.Phase = "crush"
	v.Left = 24
	return v, events
}

func TestWaterworksFrameBudget(t *testing.T) {
	v, events := waterworksParty(t)
	if _, err := encodeBattle(1, 1, v, events, true, false); err == nil {
		t.Fatal("sent guardian to legacy client")
	}
	body, err := encodeBattle(1, 1, v, events, true, true)
	if err != nil || len(body) > wire.MaxBody {
		t.Fatal(len(body), err)
	}
	t.Logf("3 players and 12 events, %d of %d bytes", len(body), wire.MaxBody)
	fields, err := wire.Parse(body)
	if err != nil {
		t.Fatal(err)
	}
	tags := map[byte]bool{}
	for _, f := range fields {
		tags[f.Tag] = true
	}
	for i := byte(15); i <= 19; i++ {
		if !tags[i] {
			t.Fatal("missing tag", i)
		}
	}
}

func BenchmarkWaterworksFrame(b *testing.B) {
	v, events := waterworksParty(b)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := encodeBattle(1, 1, v, events, true, true); err != nil {
			b.Fatal(err)
		}
	}
}
