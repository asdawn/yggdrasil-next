package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func TestForestFeatherRates(t *testing.T) {
	for _, zone := range []string{"elfwood.grove", "elfwood.blight"} {
		for _, elite := range []bool{false, true} {
			want := 100
			if elite {
				want = 1500
			}
			count := 0
			for roll := range night.B {
				drops := regionLoot(zone, 3, 80, 80, elite, func(string) int { return roll })
				for _, g := range drops {
					if g != (night.Grant{Tpl: nxstore.ForestFeather}) {
						t.Fatal("unexpected grant", zone, g)
					}
					count++
				}
			}
			if count != want {
				t.Fatal(zone, elite, count)
			}
			t.Logf("%s elite=%v feathers=%d/%d", zone, elite, count, night.B)
			a := actor{cid: 77, job: 3, level: 80, zoneKey: zone}
			a.hunt.Beasts = 40
			hit := false
			for tick := 1; tick <= 2000; tick++ {
				_, items := fieldRewards(&a, 80, elite, 17, tick)
				for _, it := range items {
					if it.Tpl == nxstore.ForestFeather {
						hit = true
						break
					}
				}
				if !hit {
					continue
				}
				a.level = 106
				_, items = fieldRewards(&a, 80, elite, 17, tick)
				for _, it := range items {
					if it.Tpl == nxstore.ForestFeather {
						t.Fatal("trivial mob granted forest feather", zone)
					}
				}
				break
			}
			if !hit {
				t.Fatal("never delivered", zone, elite)
			}
		}
	}
	for zone, rows := range atlas.Drops {
		for _, row := range rows {
			if zone != "elfwood.grove" && zone != "elfwood.blight" && row.Item == "2000010" {
				t.Fatal("feather leaked", zone)
			}
		}
	}
}

func TestForestFeatherQuote(t *testing.T) {
	n, db := smithFixture(t)
	a := n.act
	for _, tc := range []struct {
		job     int
		world   string
		caps    uint32
		enabled bool
	}{
		{1, "royalia", contract.SupportedCaps, true},
		{5, "royalia", contract.SupportedCaps, true},
		{90, "royalia", contract.SupportedCaps, false},
		{3, "royalia", contract.SupportedCaps &^ contract.BitItems, false},
		{1, "royalia", contract.SupportedCaps &^ contract.BitFieldUI, false},
		{1, "grassland", contract.SupportedCaps, false},
	} {
		a.job, a.mapKey, n.offered = tc.job, tc.world, tc.caps
		fs, err := wire.Parse(sceneBody(n, a, 0))
		if err != nil {
			t.Fatal(err)
		}
		v, _ := u8(wire.FieldMap(fs)[45])
		if (v&16 != 0) != tc.enabled || n.smithRecipeEnabled(a, 531) != tc.enabled {
			t.Fatal(tc, v)
		}
	}
	a.job, a.mapKey, n.offered = 1, "royalia", contract.SupportedCaps
	for i := 0; i < 3; i++ {
		if _, err := db.GiveBound(a.cid, nxstore.ForestFeather, 0); err != nil {
			t.Fatal(err)
		}
	}
	n.onPrice(forgeRequest(a, 531, 1, 1))
	if len(n.out) != 3 {
		t.Fatal("quote and two lines", len(n.out))
	}
	q := leapFrame(t, n, wire.MsgQuote)
	recipe, _ := qOf(q, 12)
	total, _ := qOf(q, 19)
	result, _ := wire.U32(q[32])
	grade, _ := u8(q[34])
	bind, _ := u8(q[33])
	if recipe != 531 || total != 10000 || result != 1063080 || grade != 1 || bind != 0 {
		t.Fatal(recipe, total, result, grade, bind)
	}
	for _, want := range [][2]uint32{{2000010, 3}, {2000008, 4}} {
		row := leapFrame(t, n, wire.MsgCost)
		tpl, _ := wire.U32(row[10])
		qty, _ := wire.U32(row[11])
		if tpl != want[0] || qty != want[1] {
			t.Fatal("cost", tpl, qty)
		}
	}
	accept := forgeAccept(a)
	n.onConfirm(accept)
	if a.coins != 190000 || a.settledQuote == 0 {
		t.Fatal("debit", a.coins, a.settledQuote)
	}
	n.onConfirm(accept)
	if code, _ := wire.U16(leapFrame(t, n, wire.MsgReject)[3]); code != contract.CodeQuote || a.coins != 190000 {
		t.Fatal("duplicate", code, a.coins)
	}
	holds, err := db.Holdings(a.cid)
	if err != nil {
		t.Fatal(err)
	}
	var got int
	for _, h := range holds {
		if h.Tpl != nxstore.FeatherCloak {
			continue
		}
		got++
		if h.Grade != 1 || h.Bind != 0 || h.Plus != 0 || h.Dur != 1000 || h.MaxDur != 1000 || h.Container != nxstore.BoxBag {
			t.Fatal(h)
		}
		if canEquip(h.Tpl, 1, 79, 11) || canEquip(h.Tpl, 1, 80, 10) || !canEquip(h.Tpl, 1, 80, 11) {
			t.Fatal("wrong requirements")
		}
		h.Slot = 11
		if v := armourBonus(h); v != 13 {
			t.Fatal("armour", v)
		}
		h.Plus = 1
		if v := armourBonus(h); v != 16 {
			t.Fatal("enhancement", v)
		}
		h.Dur = 0
		if v := armourBonus(h); v != 0 {
			t.Fatal("broken", v)
		}
	}
	if got != 1 {
		t.Fatal("outputs", got)
	}
}
