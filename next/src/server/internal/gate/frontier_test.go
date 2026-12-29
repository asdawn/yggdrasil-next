package gate

import (
	"path/filepath"
	"testing"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/directory"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/repo"
	"reliquia/server/internal/wire"
)

func TestPublicWorldRoutes(t *testing.T) {
	pack, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	s := &NxServer{pack: pack}
	seen := map[string]bool{"royalia": true}
	for range pack.Atlas {
		for _, g := range crossings {
			if seen[g.from] {
				seen[g.dest.toMap] = true
			}
		}
	}
	for _, m := range pack.Atlas {
		x, y, k := placeOf(nxstore.Person{MapKey: m.Key})
		if !seen[k] || k != m.Key || !s.walkable(k, x, y) || !campAt(k, x, y) {
			t.Fatalf("unreachable / unsafe birth %s %d,%d", k, x, y)
		}
		for _, g := range crossings {
			if g.from != k {
				continue
			}
			if _, ok := route(pack.Terrain[k], x, y, g.x, g.y, k); !ok {
				t.Errorf("%s cannot reach %d,%d", k, g.x, g.y)
			}
			dest, ok := walkExit(k, g.x, g.y)
			if !ok || dest != g.dest || !s.walkable(dest.toMap, dest.toX, dest.toY) || !campAt(dest.toMap, dest.toX, dest.toY) {
				t.Errorf("bad crossing %+v", g)
			}
			back := false
			for _, r := range crossings {
				if r.from == dest.toMap && r.dest.toMap == k {
					back = true
				}
			}
			if !back {
				t.Errorf("no return from %+v", g)
			}
		}
	}
	for _, z := range pack.Zones {
		if z.Special || dataspec.Town(z.Parent) {
			continue
		}
		if zoneAt(z.Parent, z.Slot*dataspec.FieldWidth+8, 32) != z.Key || !night.OpenHunt(z.Key) {
			t.Error(z.Key)
		}
		if _, ok := route(pack.Terrain[z.Parent], 8, 32, z.Slot*dataspec.FieldWidth+dataspec.EastCamp, 32, z.Parent); !ok {
			t.Errorf("isolated camp %s", z.Key)
		}
	}
	s.primeMobs()
	for _, m := range s.mobs {
		k := parentOf(m.Zone)
		if !s.walkable(k, m.X, m.Y) || campAt(k, m.X, m.Y) {
			t.Errorf("blocked spawn %s %s %d,%d", m.Zone, m.Name, m.X, m.Y)
		}
		if m.HP <= 0 || m.Armor <= 0 || m.Atk <= 0 || progress.FieldXP(m.Level, m.Level, m.Elite) <= 0 {
			t.Error(m.Name)
		}
	}
	for k, v := range s.views {
		if _, err := v.nearby(8, 32).encode(1, k, true); err != nil {
			t.Error(k, err)
		}
	}
}

func TestFrontierEcology(t *testing.T) {
	for zone, names := range map[string][]string{
		"greenmarch.trail": {"哥布林", "大哥布林", "钩尾蝎", "强兽人", "魔像"},
		"shadowmoor.trail": {"蜘蛛", "狗头人", "骷髅怪", "半兽人", "亡灵巫师"},
	} {
		found := map[string]night.MobActor{}
		for _, m := range night.Populate() {
			if m.Zone == zone {
				found[m.Name] = m
			}
		}
		for _, name := range names {
			if _, ok := found[name]; !ok {
				t.Error("missing", name)
			}
		}
		if m, ok := found["强兽人"]; ok && m.Kind != 'R' {
			t.Fatal("orc should use bow")
		}
		w, ok := found["亡灵巫师"]
		if !ok {
			continue
		}
		for _, evade := range []bool{false, true} {
			m := w
			x, y := m.X-6, m.Y
			if m.Tick(0, x, y, 0, false, nil) != 0 || m.Wind != 34 || m.Tactic != night.Meteor {
				t.Fatal("meteor windup")
			}
			if evade {
				y++
			}
			damage := 0
			for i := 1; i <= 34; i++ {
				damage += m.Tick(i, x, y, 0, false, nil)
			}
			if (damage == 0) != evade {
				t.Errorf("meteor evade=%v damage=%d", evade, damage)
			}
		}
	}
}

func TestMovingPartyMemberIdentity(t *testing.T) {
	seat := directory.Seat{MapKey: "royalia", CID: 1<<48 | 7, StepTicks: 6, StepOffset: 121}
	raw := entityBody(&actor{}, 0, seat, true)
	fs, err := wire.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	parts := wire.FieldMap(fs)
	lo, _ := wire.U32(parts[16])
	hi, _ := wire.U32(parts[17])
	step := parts[19].Val
	offset, _ := wire.U16(parts[18])
	if int64(hi)<<32|int64(lo) != seat.CID || len(step) != 1 || step[0] != seat.StepTicks || offset != seat.StepOffset || len(parts) != len(fs) {
		t.Fatalf("movement overwrote the invite ID: %v", fs)
	}
}

func TestCriticalHitReceipt(t *testing.T) {
	a := &actor{cid: 81, hp: 30, job: 1, sex: 1, level: 40}
	power := a.strikePower()
	m := leapMob(1, 1)
	seen := map[bool]bool{}
	for i := 1; i <= 160; i++ {
		a.critTick = i
		crit := night.Basis(a.cid, 2, i, "crit") < 1000
		seen[crit] = true
		dmg, rolled := power.damage(a, &m, 2, night.B)
		hit := landHit{eid: 2, dmg: dmg, critical: rolled}
		for _, raw := range [][]byte{hitStrike(a, hit), hitSeg(a, hit, 201, 2, int64(i))} {
			fs, err := wire.Parse(raw)
			if err != nil {
				t.Fatal(err)
			}
			f := wire.FieldMap(fs)[12].Val
			if (len(f) > 0 && f[0] == 1) != crit {
				t.Fatalf("bad critical flag, tick %d", i)
			}
		}
	}
	if len(seen) != 2 {
		t.Fatal("expected both regular and critical strikes")
	}
}
