package gate

import (
	"slices"
	"testing"

	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func TestAccessoryRoll(t *testing.T) {
	for school := 1; school <= 5; school++ {
		for _, tc := range []struct {
			level, grade int
			allow        bool
			expected     int
		}{{50, 1, true, 0}, {51, 1, true, 1500}, {200, 1, true, 1500}, {145, 2, true, 0}, {145, 1, false, 0}} {
			start := night.Grant{Tpl: night.Gear(school, min(200, tc.level+1)), Grade: tc.grade}
			var ring, crest, secondary int
			for i := 0; i < night.B; i++ {
				g := start
				rollFieldGear(&g, tc.level, i, tc.allow)
				switch g.Tpl {
				case night.Gear(61, tc.level):
					ring++
				case night.Gear(62, tc.level):
					crest++
				case night.Gear(10+school, tc.level):
					if i < 1250 || i >= 2750 || !nxstore.MatchingHands(start.Tpl, g.Tpl) {
						t.Fatal("wrong offhand", i, g)
					}
					secondary++
				case start.Tpl:
				default:
					t.Fatal("changed family", start, g)
				}
				if g.Grade != tc.grade || g.Bind != 0 || g.Plus != 0 {
					t.Fatal("grade, bind or enhancement changed", g)
				}
			}
			if ring != 1000 || crest != 250 || secondary != tc.expected {
				t.Fatal(school, tc, ring, crest, secondary)
			}
		}
	}
	for _, g := range []night.Grant{
		{Tpl: 1001060}, {Tpl: 1001060, Grade: 3}, {Tpl: 1001060, Grade: 1, Plus: 1}, {Tpl: 1001060, Grade: 1, Bind: 1},
		{Tpl: 1006060, Grade: 1}, {Tpl: 1011060, Grade: 1}, {Tpl: 1021060, Grade: 1}, {Tpl: 1041060, Grade: 1},
		{Tpl: nxstore.SpineBow, Grade: 1}, {Tpl: 1090001, Grade: 1}, {Tpl: 2100002, Bind: 1},
	} {
		before := g
		rollFieldGear(&g, 60, 0, true)
		if before != g {
			t.Fatal("unrelated accessory", before, g)
		}
		rollFieldGear(&g, 60, 1250, true)
		if before != g {
			t.Fatal("unrelated grant", before, g)
		}
	}
}

func TestAccessoryStats(t *testing.T) {
	rules := atlasPack(t).Runes
	for _, noa := range []byte{0, progress.Jobless} {
		a := actor{job: 2, sex: 1, level: 80, training: progress.Training{Level: 80, Noa: noa}}
		item := func(slot, tpl int) nxstore.Holding {
			return nxstore.Holding{Container: nxstore.BoxEquip, Slot: slot, Tpl: tpl, Dur: 47, MaxDur: 1000, Grade: 2, Qty: 1}
		}
		staff, focus := item(1, 1003080), item(2, 1013080)
		charm := nxstore.Holding{Container: nxstore.BoxBag, Slot: 1, Tpl: 2100133, Qty: 1}
		a.loadEquipment([]nxstore.Holding{staff, focus, charm}, rules)
		hp, mp, luck := a.maxHP, a.maxMP, fieldLuck(&a)
		a.hp, a.mp = hp, mp
		row, _ := night.SkillOf(202)
		cost := a.skillCost(row)
		left, right, crest := item(8, 1061080), item(9, 1061080), item(10, 1062070)
		for range 2 {
			a.loadEquipment([]nxstore.Holding{left, crest, staff, charm, right, focus}, rules)
			if a.maxHP != hp+170 || a.maxMP != mp+75 || a.hp != hp || a.mp != mp || a.skillCost(row) != cost ||
				fieldLuck(&a) != luck+30 || a.equipmentLuck() != 205 || a.offhand.mana != 90 {
				t.Fatal("stats", noa, a.accessories, a.offhand, a.equipmentLuck(), a.maxHP, a.maxMP, a.skillCost(row), cost)
			}
		}
		a.hp, a.mp = a.maxHP, a.maxMP
		left.Dur = 0
		right.Slot = 10
		crest.Tpl = 1062081
		a.loadEquipment([]nxstore.Holding{staff, focus, charm, left, right, crest}, rules)
		if a.accessories != (accessoryBonus{}) || a.hp != hp || a.mp != mp || fieldLuck(&a) != luck {
			t.Fatal("broken, wrong slot or locked", a.accessories)
		}
		a.job = 90
		a.loadEquipment([]nxstore.Holding{item(8, 1061001), item(10, 1062001)}, rules)
		if a.accessories == (accessoryBonus{}) {
			t.Fatal("hero lost accessory bonuses")
		}
	}
}

// Pick matching deterministic spawn IDs to test the actual pay, owner,
// pickup, item move and self snapshot paths without a wall-clock battle.
func TestAccessoryWildOwner(t *testing.T) {
	s, db, p := mazeFixture(t)
	owner, last := p[0], p[1]
	a, b := owner.act, last.act
	a.level, b.level = 88, 92
	for _, n := range p {
		x := n.act
		x.hunt.Beasts = 14
		x.mapKey, x.zoneKey, x.x, x.y = "elfwood", "elfwood.blight", 30, 32
		n.writeSnapshot()
	}
	xp, hp, mp := a.training, a.maxHP, a.maxMP
	var eid uint32
	for _, target := range []int{8, 9, 10} {
		tpl := 1061088
		if target == 10 {
			tpl = 1062088
		}
		first := s.claimAt(a, nil)
		var old []night.Grant
		// Search more seeds for the rarer upgraded amulet after equipment thinning.
		for end := eid + 400000; eid < end; {
			eid++
			if night.Basis(a.cid, eid, 0, "gear") >= 300 || night.Basis(a.cid, eid, 0, "reward.kind") >= 2000 {
				continue
			}
			r := fieldRoll{first: first}
			_, items := r.rewards(b, 90, false, eid, 0)
			if len(items) != 0 && items[0] == (night.Grant{Tpl: tpl, Grade: 2}) {
				old = items
				break
			}
		}
		if len(old) == 0 {
			t.Fatal("no accessory", target)
		}
		for _, beasts := range []int{1, 10, 20, 30, 100} {
			b.hunt.Beasts = beasts
			r := fieldRoll{first: first}
			_, gs := r.rewards(b, 90, false, eid, 0)
			if len(gs) == 0 || !slices.Contains(r.personal, 0) {
				t.Fatal("missing guaranteed weapon", beasts, gs)
			}
			if _, _, ok := weaponInfo(gs[0].Tpl); !ok {
				t.Fatal("changed milestone", gs)
			}
		}
		b.hunt.Beasts = 14
		for _, tc := range []struct {
			elite       bool
			maze, level int
		}{{true, 0, 88}, {false, 1, 88}, {false, 0, 65}, {false, 0, 116}} {
			m := *first
			m.level = tc.level
			b.maze.ID = int64(tc.maze)
			r := fieldRoll{first: &m}
			_, gs := r.rewards(b, 90, tc.elite, eid, 0)
			if len(gs) == 0 {
				t.Fatal("missing baseline grant", tc)
			}
			if _, _, ok := weaponInfo(gs[0].Tpl); !ok {
				t.Fatal("unexpected conversion", tc, gs)
			}
		}
		// Suppress conversion, keeping the region and every other roll.
		b.maze.ID = 1
		r := fieldRoll{first: first}
		_, base := r.rewards(b, 90, false, eid, 0)
		if len(base) == 0 || base[0].Grade != 2 || base[0].Plus != 0 || !slices.Equal(base[1:], old[1:]) {
			t.Fatal("unrelated drop", base, old)
		}
		b.maze.ID = 0
		side := last.payKill(landHit{eid: eid, level: 90, first: first, mx: a.x, my: a.y})
		var drop groundItem
		for _, g := range side.drops {
			if g.Tpl == tpl {
				drop = g
			}
		}
		if drop.ID == 0 || drop.Owner != a.cid || drop.Grade != 2 {
			t.Fatal("ownership", drop)
		}
		checkRights(t, s, drop, b.cid, 0, 4)
		checkRights(t, s, drop, a.cid, 0, 1)
		req := pickRequest(t, a, drop)
		owner.onPick(req)
		owner.onPick(req)
		rows, err := db.Holdings(a.cid)
		if err != nil {
			t.Fatal(err)
		}
		h := nxstore.Holding{}
		for _, v := range rows {
			if v.Tpl == tpl && v.Container == nxstore.BoxBag {
				if h.IID != 0 {
					t.Fatal("duplicate", v)
				}
				h = v
			}
		}
		if !nxstore.FieldAccessory(h) || h.Dur != 1000 {
			t.Fatal("picked", h)
		}
		owner.onItem(itemMoveRequest(t, a, h, 2, nxstore.BoxEquip, target))
		w, ok := owner.holding(h.IID)
		if !ok || w.Slot != target || w.Container != nxstore.BoxEquip || w.Bind != 0 {
			t.Fatal("worn", w)
		}
		if first.luck != fieldLuck(a)-10 {
			t.Fatal("opening luck was not frozen")
		}
	}
	fields, err := wire.Parse(selfBody(owner, a, 0))
	if err != nil {
		t.Fatal(err)
	}
	m := wire.FieldMap(fields)
	life, _ := wire.U32(m[18])
	mana, _ := wire.U32(m[20])
	luck, _ := wire.U16(m[52])
	if int(life) != hp+186 || int(mana) != mp+93 || luck != 30 || a.training != xp {
		t.Fatal(life, mana, luck, hp, mp)
	}
	t.Logf("L88 rings and crest HP %d -> %d MP %d -> %d luck +%d", hp, life, mp, mana, luck)
}

func TestCommonOffhandOwner(t *testing.T) {
	s, db, p := mazeFixture(t)
	opener, finisher := p[0], p[1]
	a, b := opener.act, finisher.act
	for _, n := range p {
		x := n.act
		x.hunt.Beasts = 14
		x.mapKey, x.zoneKey, x.x, x.y = "sands", "sands.shoal", 48, 50
		x.level = 108
		n.writeSnapshot()
	}
	b.job, b.level = 2, 116
	first := s.claimAt(a, nil)
	find := func(claim *huntClaim, eid uint32, elite bool) []night.Grant {
		r := fieldRoll{first: claim}
		_, gs := r.rewards(b, 110, elite, eid, 0)
		return gs
	}
	const shield = 1011108
	var eid uint32
	var grants []night.Grant
	for i := uint32(1); i <= 50000; i++ {
		if night.Basis(a.cid, i, 0, "gear") >= night.GearRowBP(false) {
			continue
		}
		it := find(first, i, false)
		if len(it) > 0 && it[0] == (night.Grant{Tpl: shield, Grade: 1}) {
			eid, grants = i, it
			break
		}
	}
	if eid == 0 {
		t.Fatal("no shield")
	}
	// The opener has changed school, level and weapon since the first hit.
	a.level, a.training.Noa, a.mainTemplate = 110, progress.Jobless, 1003100
	if !slices.Equal(find(first, eid, false), grants) {
		t.Fatal("re-read live hand")
	}
	foreignClaim := *first
	foreignClaim.replacement = s.claimAt(a, nil).replacement
	foreign := find(&foreignClaim, eid, false)
	if len(foreign) == 0 || foreign[0] != (night.Grant{Tpl: 1003109, Grade: 1}) || !slices.Equal(foreign[1:], grants[1:]) {
		t.Fatal("foreign main cannot use shield", foreign, grants)
	}
	for _, tc := range []struct {
		level, kills int
		elite, maze  bool
	}{{108, 1, false, false}, {108, 20, false, false}, {108, 14, true, false}, {108, 14, false, true}, {85, 14, false, false}, {136, 14, false, false}} {
		old := *first
		old.level = tc.level
		b.hunt.Beasts = tc.kills
		if tc.maze {
			b.maze.ID = 1
		}
		it := find(&old, eid, tc.elite)
		b.maze.ID = 0
		if len(it) == 0 {
			t.Fatal("missing weapon", tc)
		}
		if _, _, ok := weaponInfo(it[0].Tpl); !ok {
			t.Fatal("displaced weapon", tc, it)
		}
		if tc.maze && !slices.Equal(it[1:], grants[1:]) {
			t.Fatal("other roll changed", it, grants)
		}
	}
	b.hunt.Beasts = 14
	a.training.Noa, a.mainTemplate = 0, 1001001
	side := finisher.payKill(landHit{eid: eid, level: 110, first: first, mx: a.x, my: a.y})
	var drop groundItem
	for _, g := range side.drops {
		if g.Tpl == shield {
			drop = g
		}
	}
	if drop.ID == 0 || drop.Owner != a.cid || drop.Grade != 1 || drop.Plus != 0 || drop.Bind != 0 {
		t.Fatal("ownership", drop)
	}
	checkRights(t, s, drop, a.cid, 0, 1)
	checkRights(t, s, drop, b.cid, 0, 4)
	opener.onPick(pickRequest(t, a, drop))
	rows, err := db.Holdings(a.cid)
	if err != nil {
		t.Fatal(err)
	}
	var h nxstore.Holding
	for _, it := range rows {
		if it.Tpl == shield {
			h = it
		}
	}
	if price, ok := fieldResale(h); !ok || price != 1110 || nxstore.SalvagePowder(h) != 1 {
		t.Fatal("common item", h, price)
	}
	opener.onItem(itemMoveRequest(t, a, h, 2, nxstore.BoxEquip, 2))
	if a.hands[1] != h.IID || a.offhand.armour != 34 {
		t.Fatal("shield not active", a.hands, a.offhand)
	}
	t.Logf("shield=%d owner=%d armour=%d", h.Tpl, a.cid, a.offhand.armour)
}
