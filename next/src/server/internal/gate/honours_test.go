package gate

import (
	"reliquia/server/internal/contract"
	"reliquia/server/internal/wire"
	"testing"
)

func TestHonoursPersistAndProject(t *testing.T) {
	_, _, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.advances = 32
	if a.honours() != 4 {
		t.Fatal("missing legacy guardian proof")
	}
	a.advances = 16 | 32 | 256
	seen := 0
	for _, boss := range atlas.Bosses {
		mark := bossSeal(boss.Zone)
		if mark == 0 || seen&mark != 0 {
			t.Fatal("unknown or duplicate boss seal", boss.Zone)
		}
		seen |= mark
		a.advances |= mark << honoursShift
	}
	if a.honours() != 31 || bossSeal("cave.well") != 0 {
		t.Fatal(a.honours())
	}
	a.advances |= towerCrown << honoursShift
	n.saveTrail()
	a.advances = 0
	n.loadTrail()
	if a.checkpoint() != 10 || bookMask(a)&48 != 48 || a.honours() != 63 {
		t.Fatal("overlapping progress", a.advances)
	}
	n.offered |= contract.BitFieldUI
	fields, err := wire.Parse(selfBody(n, a, 0))
	if err != nil {
		t.Fatal(err)
	}
	if mark, ok := u8(wire.FieldMap(fields)[59]); !ok || mark != 63 {
		t.Fatal(mark)
	}
}

func TestOnlyNamedWildBossAwardsSeal(t *testing.T) {
	s, _, players := mazeFixture(t)
	n := players[0]
	for i, m := range s.mobs {
		if !m.Elite || bossSeal(m.Zone) == 0 {
			continue
		}
		n.act.zoneKey = m.Zone
		n.act.mapKey = parentOf(m.Zone)
		n.act.advances = 0
		n.payKill(landHit{elite: true, level: m.Level, eid: uint32(i+1), mx: m.X, my: m.Y})
		want := 0
		for _, boss := range atlas.Bosses {
			if boss.Name == m.Name && boss.Zone == m.Zone {
				want = bossSeal(m.Zone)
			}
		}
		if int(n.act.honours()) != want {
			t.Errorf("%s: got %d want %d", m.Name, n.act.honours(), want)
		}
	}
}
