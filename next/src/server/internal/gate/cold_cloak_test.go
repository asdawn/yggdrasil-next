package gate

import (
	"maps"
	"testing"

	"reliquia/server/internal/next/night"
	"reliquia/server/internal/nxstore"
)

func TestDriftDropRates(t *testing.T) {
	for _, tc := range []struct {
		level, cloaks, souls int
		elite                bool
	}{{50, 100, 0, false}, {67, 1500, 800, true}} {
		drops := map[night.Grant]int{}
		for roll := range night.B {
			for _, item := range regionLoot("frostvalley.drift", 1, tc.level, tc.level, tc.elite, func(string) int { return roll }) {
				drops[item]++
			}
		}
		t.Logf("Lv%d elite=%t region rolls=%d %+v", tc.level, tc.elite, night.B, drops)
		want := map[night.Grant]int{{Tpl: night.Gear(64, tc.level), Grade: 2}: tc.cloaks}
		if tc.souls != 0 {
			want[night.Grant{Tpl: nxstore.GemSoul}] = tc.souls
		}
		if !maps.Equal(drops, want) {
			t.Errorf("expected %d cold cloaks and %d soul stones", tc.cloaks, tc.souls)
		}
	}
}

func TestDriftLegacyCloaks(t *testing.T) {
	for _, tc := range []struct{ tpl, grade, defence int }{
		{1076050, 1, 8}, {1076067, 2, 13}, {1076110, 6, 33},
		{1064050, 2, 10}, {1064067, 2, 13}, {1063050, 2, 0},
	} {
		h := nxstore.Holding{Tpl: tc.tpl, Grade: tc.grade, Container: nxstore.BoxEquip, Slot: 11, Dur: 1, MaxDur: 1000}
		if armourBonus(h) != tc.defence || nxstore.BindsOnEquip(h.Tpl, h.Grade) != (h.Tpl == 1076110) {
			t.Error(tc, "armour or binding changed", armourBonus(h))
		}
	}
}

func TestDriftCloakPickupAndUpgrade(t *testing.T) {
	s, db, players := mazeFixture(t)
	n, a := players[0], players[0].act
	for i, m := range s.mobs {
		if m.Zone != "frostvalley.drift" || !m.Elite {
			continue
		}
		a.mapKey, a.zoneKey, a.x, a.y, a.level = parentOf(m.Zone), m.Zone, m.X, m.Y, m.Level
		a.hunt.Beasts = 14
		tpl := night.Gear(64, m.Level)
		var drop groundItem
		for tick := 1; tick <= 1000 && drop.ID == 0; tick++ {
			_, items := fieldRewards(a, m.Level, m.Elite, uint32(i+1), tick)
			for _, g := range items {
				if g.Tpl == tpl {
					drop = s.spawnGround(groundItem{Tpl: g.Tpl, Grade: g.Grade, Plus: g.Plus, Bind: g.Bind, Owner: a.cid, MapKey: a.mapKey, X: a.x, Y: a.y}, 0)
				}
			}
		}
		if drop.ID == 0 {
			t.Fatal("no cold cloak from", m.Name, m.Level)
		}
		n.onPick(pickRequest(t, a, drop))
		get := func(id int) nxstore.Holding {
			t.Helper()
			rows, err := db.Holdings(a.cid)
			if err != nil {
				t.Fatal(err)
			}
			for _, h := range rows {
				if h.Tpl == id {
					return h
				}
			}
			t.Fatal("missing item", id)
			return nxstore.Holding{}
		}
		first := get(tpl)
		if first.Grade != 2 || first.Plus != 0 || first.Dur != 1000 || first.Bind != 0 || nxstore.SalvagePowder(first) != 0 {
			t.Fatal(first)
		}
		a.level--
		n.onItem(itemMoveRequest(t, a, first, 2, nxstore.BoxEquip, 11))
		a.level++
		n.onItem(itemMoveRequest(t, a, first, 2, nxstore.BoxEquip, 10))
		if get(tpl) != first {
			t.Fatal("ignored cloak level or slot")
		}
		n.onItem(itemMoveRequest(t, a, first, 2, nxstore.BoxEquip, 11))
		worn := get(tpl)
		armour := m.Level/6 + 1 + m.Level/40
		if worn.IID != first.IID || worn.Container != nxstore.BoxEquip || worn.Slot != 11 || worn.Bind != 0 || a.gearArmour != armour {
			t.Fatal("wear", worn, a.gearArmour)
		}
		if _, err := db.GiveDrop(a.cid, nxstore.GemLife, nxstore.BindStarter, 0, 0); err != nil {
			t.Fatal(err)
		}
		req := itemTargetRequest(t, a, get(nxstore.GemLife), 14, nxstore.BoxEquip, 11, worn)
		n.onItem(req)
		n.onItem(req)
		up := get(tpl)
		if up.IID != first.IID || up.Plus != 1 || up.Bind != nxstore.BindStarter || a.gearArmour != armour+3 || a.outfit.Armour[5] != 1 {
			t.Fatal("upgrade", up, a.gearArmour, a.outfit.Armour)
		}
		t.Logf("%s Lv%d tpl=%d grade=%d armour=%d -> %d bind=%d peer plus=%d", m.Name, m.Level, up.Tpl, up.Grade, armour, a.gearArmour, up.Bind, a.outfit.Armour[5])
		up.Dur = 0
		n.prepareEquipment([]nxstore.Holding{up})
		n.writeEquippedSnapshot([]nxstore.Holding{up})
		if a.gearArmour != 0 || a.outfit.Armour[5] != 0 {
			t.Fatal("broken cloak still effective")
		}
		return
	}
	t.Fatal("missing drift elite")
}
