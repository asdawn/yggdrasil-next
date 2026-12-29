package gate

import (
	"slices"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/nxstore"
)

func TestWhiteClassPool(t *testing.T) {
	for _, tc := range []struct {
		zone      string
		level, bp int
	}{
		{"grassland.quarry", 25, 1500}, {"cave.horn", 50, 2000}, {"wasteland.prison", 180, 1800},
	} {
		for job, base := range map[int]int{1: 1, 2: 3, 3: 2, 4: 4, 5: 5, 90: 0} {
			hits := map[int]int{}
			for i := 0; i < night.B; i++ {
				roll := func(domain string) int {
					switch domain {
					case "region.white.hand":
						return i % 2 * 5000
					case "region.white.school":
						return (i / 2) % 5 * 2000
					default:
						return i
					}
				}
				for _, elite := range []bool{false, true} {
					drops := regionLoot(tc.zone, job, tc.level-1, tc.level, elite, roll)
					pieces := 0
					for _, g := range drops {
						if g.Tpl >= 2000000 {
							continue
						}
						pieces++
						if !elite || g.Grade != 1 || g.Plus != 0 || g.Bind != 0 || g.Tpl%1000 != tc.level-1 {
							t.Fatal("bad white gear", job, tc, g)
						}
						k := (g.Tpl - 1000000) / 1000
						hits[k]++
						if job == 90 {
							if k%10 < 1 || k%10 > 5 || canEquip(g.Tpl, job, 200, k/10+1) {
								t.Fatal("hero or closed job", g)
							}
						} else if !canEquip(g.Tpl, job, tc.level, k/10+1) {
							t.Fatal("wrong school", job, g)
						}
					}
					if pieces > 1 || (pieces == 1) != (elite && i < tc.bp) {
						t.Fatal("extra or missing draw", tc, job, i, elite, drops)
					}
				}
			}
			if job == 90 {
				if len(hits) != 10 {
					t.Fatal("hero pool", hits)
				}
				for k := 1; k <= 5; k++ {
					if hits[k] != tc.bp/10 || hits[k+10] != tc.bp/10 {
						t.Fatal("hero weights", hits)
					}
				}
			} else if len(hits) != 2 || hits[base] != tc.bp/2 || hits[base+10] != tc.bp/2 {
				t.Fatal("weights", tc, job, hits)
			}
			t.Logf("zone=%s job=%d eligible=%d/%d hits=%v", tc.zone, job, tc.bp, night.B, hits)
		}
	}
}

func TestWhiteClassJourney(t *testing.T) {
	p := atlasPack(t)
	for _, card := range []int{11, 3} {
		var j journeyLab
		e := j.init(p, card, 77, 0, 0)
		e.a.level, e.a.training.Level = 50, 50
		j.refresh(&e)
		family := 11
		if card == 3 {
			family = 12
		}
		keep := func(k, lv int) {
			j.loot = []night.Grant{{Tpl: night.Gear(k, lv), Grade: 1}}
			j.keep(&e)
		}
		keep(family, 25)
		keep(family, 25)
		keep(family, 50)
		if j.offhands != 2 || j.gear[2].Tpl != night.Gear(family, 50) || e.a.offhand.skill == 0 {
			t.Fatal("offhand replacement", card, j.gear[2])
		}
		if card == 3 {
			keep(23, 50)
			if j.gear[2].Tpl != 1012050 || e.a.offhand.skill != 301 {
				t.Fatal("quiver not retained", j.gear[2])
			}
		} else {
			keep(21, 50)
			keep(family, 50)
			if j.gear[1].Tpl != 1021050 || j.gear[2].Tpl != 0 || j.offhands != 2 || e.a.offhand.skill != 0 {
				t.Fatal("shield worn with greatsword", j.gear[1], j.gear[2])
			}
		}
	}
}

func TestWhiteClassClaim(t *testing.T) {
	a := actor{cid: 661, job: 1, level: 180, zoneKey: "wasteland.prison"}
	a.hunt.Beasts = 14
	for _, job := range []int{2, 3, 90} {
		first := &huntClaim{owner: 717, job: job, level: 170}
		counts := [2]int{}
		for tick := 0; tick < 10000; tick++ {
			r := fieldRoll{first: first}
			_, drops := r.rewards(&a, 180, true, 19, tick)
			for _, g := range drops {
				if g.Tpl >= 2000000 || g.Tpl%1000 != 170 {
					continue
				}
				if len(r.personal) > 0 || g.Bind != 0 || g.Grade != 1 || g.Plus != 0 {
					t.Fatal("not a plain public piece", g, r.personal)
				}
				slot := (g.Tpl/1000-1000)/10 + 1
				if job != 90 && !canEquip(g.Tpl, job, 170, slot) {
					t.Fatalf("opener job=%d drop=%+v", job, g)
				}
				counts[slot-1]++
			}
		}
		t.Logf("claim owner job=%d prison main=%d off=%d", job, counts[0], counts[1])
		if counts[0] < 800 || counts[1] < 800 {
			t.Fatal("missing pool", counts)
		}
		first.level = 155
		for tick := 0; tick < 120; tick++ {
			r := fieldRoll{first: first}
			_, drops := r.rewards(&a, 180, true, 19, tick)
			for _, g := range drops {
				if g.Tpl >= 1001001 && g.Tpl <= 1015200 && g.Tpl%1000 == 155 {
					t.Fatal("outside experience window", g)
				}
			}
		}
	}
}

func TestWhiteClassHeroTransfer(t *testing.T) {
	_, db, players := mazeFixture(t)
	n := players[0]
	op := []byte("hero_shared_0001")
	hero, err := db.CreatePerson(n.aid, op, op, nxstore.Person{Name: "hero", Track: contract.TrackHero, Look: 16, Job: 90, Sex: 2, Level: 1, MapKey: "royalia"}, 1090001, 1)
	if err != nil {
		t.Fatal(err)
	}
	before, err := db.Holdings(hero.CID)
	if err != nil || len(before) != 3 {
		t.Fatal("hero preset", err, before)
	}
	// L1 is just inside the XP window for the L25 elite. Select the first
	// shield the same way a player would, without giving the hero a class.
	a := actor{cid: hero.CID, job: 90, sex: 2, level: 1, zoneKey: "grassland.quarry"}
	a.hunt.Beasts = 1
	var shield night.Grant
	for tick := 0; tick < 10000 && shield.Tpl == 0; tick++ {
		_, items := fieldRewards(&a, 25, true, 1, tick)
		for _, it := range items {
			if it.Tpl == 1011001 {
				shield = it
			}
		}
	}
	if shield != (night.Grant{Tpl: 1011001, Grade: 1}) {
		t.Fatal("missing natural gear", shield)
	}
	if _, err := db.GiveDrop(a.cid, shield.Tpl, shield.Bind, shield.Grade, shield.Plus); err != nil {
		t.Fatal(err)
	}
	items, err := db.Holdings(a.cid)
	if err != nil || len(items) != 4 {
		t.Fatal("pickup", items, err)
	}
	var h nxstore.Holding
	for _, it := range items {
		if it.Tpl == shield.Tpl {
			h = it
		}
	}
	if _, err := db.MoveItem(a.cid, nxstore.ItemMove{Verb: 2, From: nxstore.BoxBag, Slot: h.Slot, To: nxstore.BoxEquip, Target: 2, IID: h.IID, Revision: h.Rev}); err != nxstore.ErrBound {
		t.Fatal("changed hero preset", err)
	}
	if _, err := db.MoveVault(n.aid, a.cid, nxstore.VaultMove{From: nxstore.BoxBag, To: nxstore.BoxShared, Slot: h.Slot, IID: h.IID, Revision: h.Rev}); err != nil {
		t.Fatal("deposit", err)
	}
	after, err := db.Holdings(a.cid)
	if err != nil || !slices.Equal(before, after) {
		t.Fatal("preset changed", err, after)
	}
	rows, err := db.VaultItems(n.act.cid)
	if err != nil || len(rows) != 1 || rows[0].IID != h.IID {
		t.Fatal("shared item", rows, err)
	}
	if _, err := db.MoveVault(n.aid, n.act.cid, nxstore.VaultMove{From: nxstore.BoxShared, To: nxstore.BoxBag, Slot: rows[0].Slot, IID: h.IID, Revision: rows[0].Rev}); err != nil {
		t.Fatal("withdraw", err)
	}
	moved, ok := n.holding(h.IID)
	if !ok || moved.CID != n.act.cid || moved.Bind != 0 || moved.Grade != 1 || moved.Rev != h.Rev+2 {
		t.Fatal("sibling handoff", moved)
	}
	n.onItem(itemMoveRequest(t, n.act, moved, 2, nxstore.BoxEquip, 2))
	if n.act.offhand.skill != 104 || n.act.hands[1] != moved.IID {
		t.Fatal("shield not active", moved)
	}
}

func TestWhiteClassOffhandField(t *testing.T) {
	s, db, players := mazeFixture(t)
	n, a := players[0], players[0].act
	for _, zone := range []string{"grassland.quarry", "cave.horn", "wasteland.prison"} {
		idx := -1
		for i, m := range s.mobs {
			if m.Zone == zone && m.Elite {
				idx = i
				break
			}
		}
		if idx < 0 {
			t.Fatal("missing elite", zone)
		}
		m := s.mobs[idx]
		a.mapKey, a.zoneKey, a.x, a.y, a.level = parentOf(zone), zone, m.X, m.Y, m.Level
		a.hunt.Beasts = 14
		var item groundItem
		tpl := night.Gear(11, m.Level)
		for tick := 1; tick <= 1000 && item.ID == 0; tick++ {
			_, gs := fieldRewards(a, m.Level, true, uint32(idx+1), tick)
			for _, g := range gs {
				if g.Tpl == tpl {
					item = s.spawnGround(groundItem{Tpl: g.Tpl, Grade: g.Grade, Plus: g.Plus, Bind: g.Bind, Owner: a.cid, MapKey: a.mapKey, X: a.x, Y: a.y}, 0)
				}
			}
		}
		if item.ID == 0 {
			t.Fatal("no shield", zone)
		}
		n.onPick(pickRequest(t, a, item))
		found := func(id int) nxstore.Holding {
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
			t.Fatal("missing", id)
			return nxstore.Holding{}
		}
		h := found(tpl)
		if h.Bind != 0 || h.Grade != 1 || h.Plus != 0 || h.Dur != 1000 || nxstore.SalvagePowder(h) != 1 {
			t.Fatal("invalid pickup", h)
		}
		a.mapKey, a.zoneKey, a.x, a.y = "royalia", "royalia.center", 69, 40
		for _, box := range []int{nxstore.BoxShared, nxstore.BoxPersonal} {
			n.onItem(itemMoveRequest(t, a, h, 8, box, 0))
			vault, err := db.VaultItems(a.cid)
			if err != nil || len(vault) != 1 || vault[0].IID != h.IID || vault[0].Container != box {
				t.Fatal("deposit", box, vault, err)
			}
			n.onItem(itemMoveRequest(t, a, vault[0], 9, nxstore.BoxBag, 0))
			old := h
			h = found(tpl)
			if h.Rev != old.Rev+2 || h.IID != old.IID || h.Bind != 0 {
				t.Fatal("withdraw", old, h)
			}
		}
		a.level--
		n.onItem(itemMoveRequest(t, a, h, 2, nxstore.BoxEquip, 2))
		if found(tpl) != h {
			t.Fatal("wore too early", tpl)
		}
		a.level++
		n.onItem(itemMoveRequest(t, a, h, 2, nxstore.BoxEquip, 2))
		worn := found(tpl)
		if worn.Bind != 0 || worn.Slot != 2 || worn.Container != nxstore.BoxEquip || a.offhand.skill != 104 {
			t.Fatal("wear", worn, a.offhand)
		}
		n.onItem(itemMoveRequest(t, a, worn, 3, nxstore.BoxBag, 0))
		h = found(tpl)
		n.onItem(itemMoveRequest(t, a, h, 13, 0, 2))
		if found(tpl) != h {
			t.Fatal("forged yield", h)
		}
		use := itemMoveRequest(t, a, h, 13, 0, 1)
		n.onItem(use)
		n.onItem(use)
		if _, ok := n.holding(h.IID); ok {
			t.Fatal("item survived salvage", h)
		}
		dust := found(nxstore.RunePowder)
		t.Logf("elite=%s zone=%s level=%d shield=%d powder=%d", m.Name, zone, m.Level, tpl, dust.Qty)
		if dust.Bind != 0 {
			t.Fatal("changed binding", dust)
		}
	}
	rows, err := db.Holdings(a.cid)
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, h := range rows {
		if h.Tpl == nxstore.RunePowder {
			total += h.Qty
		}
	}
	if total != 3 {
		t.Fatal("duplicate or missing dust", total)
	}
}
