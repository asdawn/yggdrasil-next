package gate

import (
	"errors"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func TestPotionTiers(t *testing.T) {
	for i, price := range []int{100, 400, 1000} {
		hp, mp := 2100001+i, 2100011+i
		p := night.Pots{Life: 1, Mana: 1, HP: 2, MP: 2}
		for _, tpl := range []int{hp, mp} {
			if v, ok := potionPrice(int64(tpl)); !ok || v != price {
				t.Fatalf("wrong price for %d: %d", tpl, v)
			}
			if !p.Drink(1, 3000, tpl) {
				t.Fatalf("%d failed", tpl)
			}
		}
		if p.Life != 1+[]int{132, 800, 2400}[i] || p.Mana != 1+[]int{60, 240, 600}[i] || p.HPUntil != 101 || p.MPUntil != 81 {
			t.Fatalf("tier %d: %+v", i+1, p)
		}
		old := p
		if p.Drink(80, 3000, 2100011) || p.Drink(100, 3000, 2100001) || p.Drink(101, 3000, 2100004) || p != old {
			t.Fatal("cooldown or invalid template consumed a dose")
		}
		if !p.Drink(81, p.Mana+1, mp) || !p.Drink(101, p.Life+1, hp) || p.Mana != old.Mana+1 || p.Life != old.Life+1 || p.HP+p.MP != 0 {
			t.Fatal("recovery did not clamp to deficit", p)
		}
	}
}

func TestLifePotionUpgrade(t *testing.T) {
	var prev night.Potion
	for tpl := 2100001; tpl <= 2100003; tpl++ {
		cur, ok := night.PotionOf(tpl)
		if !ok || cur.Group != 1 || cur.Restore <= prev.Restore ||
			prev.Price != 0 && cur.Restore*prev.Price <= prev.Restore*cur.Price {
			t.Fatalf("higher tiers must still restore more HP both per dose and per AQUA: %+v -> %+v", prev, cur)
		}
		prev = cur
	}
	// The smallest sufficient tier changes exactly at the 132/133 boundary.
	for _, missing := range []int{132, 133, 800, 801} {
		e := expeditionLab{
			a:    actor{level: 110, hp: 100, maxHP: 100 + missing, mp: 100, maxMP: 100},
			pots: [2][3]int{{1, 1, 1}, {}},
		}
		e.supply()
		want := [3]int{1, 1, 1}
		want[map[int]int{132: 0, 133: 1, 800: 1, 801: 2}[missing]] = 0
		if e.pots[0] != want || e.a.hp != e.a.maxHP || e.a.pots.HPUntil != 100 {
			t.Fatalf("missing %d, stock %v, health %d, deadline %d", missing, e.pots[0], e.a.hp, e.a.pots.HPUntil)
		}
	}
}

func TestMediumPotionShopAtLevelOne(t *testing.T) {
	_, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.level, a.mapKey, a.zoneKey, a.x, a.y = 1, "royalia", "royalia.city", 56, 30
	if _, _, err := db.GrantCoin(a.cid, 9600); err != nil {
		t.Fatal(err)
	}
	n.loadPurse(a.cid)
	n.onPrice(potionPriceRequest(a, 2100002, 100))
	code, _ := wire.U16(leapFrame(t, n, wire.MsgReject)[3])
	if code != contract.CodeRange {
		t.Fatal("over limit", code)
	}
	for _, qty := range []uint32{25, 24} {
		n.onPrice(potionPriceRequest(a, 2100002, qty))
		q := leapFrame(t, n, wire.MsgQuote)
		total, _ := qOf(q, 19)
		if total != int64(qty)*400 {
			t.Fatal("unexpected price", total)
		}
		n.onConfirm(forgeAccept(a))
		if qty == 25 {
			code, _ = wire.U16(leapFrame(t, n, wire.MsgReject)[3])
			if code != contract.CodeBalance || a.coins != 9600 {
				t.Fatal("unfunded purchase", code, a.coins)
			}
		} else {
			leapFrame(t, n, wire.MsgEnd)
		}
	}
	rows, err := db.Holdings(a.cid)
	if err != nil || a.coins != 0 {
		t.Fatal(err, a.coins)
	}
	count := 0
	for _, h := range rows {
		if h.Tpl == 2100002 && h.Container == nxstore.BoxBag && h.Bind == 0 {
			count += h.Qty
		}
	}
	if count != 24 {
		t.Fatal("stock", count)
	}
}

func potionRequest(t *testing.T, scene uint32, group byte, iid, rev int64) []byte {
	t.Helper()
	var b wire.Builder
	b.U32(1, scene)
	_ = b.Str(2, "drink")
	b.Q(3, 1)
	b.Q(5, 1)
	b.U8(7, group)
	b.Q(8, iid)
	b.Q(10, rev)
	body, err := b.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func drinkHeld(t *testing.T, n *nxConn, h nxstore.Holding, group byte, rev int64) {
	t.Helper()
	n.onDrink(potionRequest(t, n.act.scene, group, h.IID, rev))
}

func TestShoalDoseAdvice(t *testing.T) {
	_, db, players := mazeFixture(t)
	n, peer := players[0], players[1]
	a := n.act
	a.level, a.mapKey, a.zoneKey, a.x, a.y = 75, "sands", "sands.shoal", 23, 32
	n.writeSnapshot()
	checkPrivateHint(t, n, 0, "补给", "")
	a.hp = a.maxHP - 800
	small := giveCampPotion(t, db, a, potHP)
	medium := giveCampPotion(t, db, a, potHP+1)
	drinkHeld(t, n, small, 1, small.Rev+1)
	checkPrivateHint(t, n, 0, "补给", "")
	drinkHeld(t, n, small, 1, small.Rev)
	checkPrivateHint(t, n, 1, "补给", "这瓶回132点。中生命药回800点，比小瓶贵300 AQUA。生命药共用5秒冷却。")
	if a.hp != a.maxHP-668 || !a.shortDose || a.pots.HPUntil == 0 {
		t.Fatal("small dose changed", a.hp, a.maxHP, a.pots)
	}
	drinkHeld(t, n, medium, 1, medium.Rev)
	if h, ok := n.holding(medium.IID); !ok || h.Rev != medium.Rev || a.hp != a.maxHP-668 {
		t.Fatal("shared cooldown or manual inventory", h, a.hp)
	}
	checkPrivateHint(t, n, 0, "补给", "")
	n.hurt(50000)
	checkCampHint(t, n, 0, "")
	a.hp, a.pots.HPUntil = a.maxHP-1200, 0
	small = giveCampPotion(t, db, a, potHP)
	drinkHeld(t, n, small, 1, small.Rev)
	checkPrivateHint(t, n, 0, "补给", "")
	checkPrivateHint(t, peer, 0, "补给", "")
}

func TestShoalDoseAfterCamp(t *testing.T) {
	_, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.level, a.mapKey, a.zoneKey, a.x, a.y = 75, "elfwood", "elfwood.post", 23, 32
	n.writeSnapshot()
	checkCampHint(t, n, 0, "")
	useSmall := func() {
		t.Helper()
		a.hp, a.pots.HPUntil = a.maxHP-900, 0
		small := giveCampPotion(t, db, a, potHP)
		drinkHeld(t, n, small, 1, small.Rev)
		checkPrivateHint(t, n, 0, "补给", "")
	}
	useSmall()
	n.hurt(50000)
	checkCampHint(t, n, 1, "中生命药回800点")
	a.mapKey, a.zoneKey, a.x, a.y = "sands", "sands.shoal", 23, 32
	useSmall()
}

func TestShoalDoseWindow(t *testing.T) {
	_, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.mapKey, a.x, a.y = "sands", 23, 32
	for _, tc := range []struct {
		level, missing, tpl int
		zone                string
		legacy              bool
		want                int
	}{
		{74, 900, potHP, "sands.shoal", false, 0},
		{91, 900, potHP, "sands.shoal", false, 0},
		{83, 799, potHP, "sands.shoal", false, 0},
		{83, 900, potHP, "sands.coral", false, 0},
		{83, 900, potHP, "sands.shoal", true, 0},
		{83, 900, potHP + 1, "sands.shoal", false, 0},
		{83, 900, potHP + 10, "sands.shoal", false, 0},
		{90, 900, potHP, "sands.shoal", false, 1},
	} {
		a.level, a.zoneKey, a.pots.HPUntil, a.pots.MPUntil = tc.level, tc.zone, 0, 0
		a.huntAdvice.returned = true
		n.offered = contract.SupportedCaps
		if tc.legacy {
			n.offered &^= contract.BitFieldUI
		}
		n.writeSnapshot()
		checkPrivateHint(t, n, 0, "补给", "")
		a.hp, a.mp = a.maxHP-tc.missing, 1
		h := giveCampPotion(t, db, a, tc.tpl)
		dose, _ := night.PotionOf(tc.tpl)
		drinkHeld(t, n, h, dose.Group, h.Rev)
		if _, found := n.holding(h.IID); found {
			t.Fatalf("unconsumed potion %+v", tc)
		}
		checkPrivateHint(t, n, tc.want, "补给", "回800点")
	}
}

func TestGalleryDrinkOnMove(t *testing.T) {
	s, db, _ := mazeFixture(t)
	acc, err := db.Register("gallery", nxstore.HashPass("test"))
	if err != nil {
		t.Fatal(err)
	}
	op := make([]byte, 16)
	op[0] = 16
	hero, err := db.CreatePerson(acc.AID, op, op, nxstore.Person{Name: "gallery", Track: contract.TrackHero, Look: 16, Job: 90, Sex: 2, Level: 36, MapKey: "cave"}, 1090001, 1)
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.dir.Select(acc.AID, hero.CID, 0, false, 3)
	if err != nil || !out.OK {
		t.Fatal(out, err)
	}
	e := labSetup(s.pack.Runes, 90, 36, 36, 60, 0, hero.CID)
	a := &e.a
	a.scene, a.mapKey, a.zoneKey, a.hp = out.Scene, "cave", "cave.gallery", 120
	for _, m := range s.mobs {
		if m.Zone == a.zoneKey && m.Elite {
			a.x, a.y = m.X, m.Y
			a.path, _ = route(s.terrain(a.mapKey), a.x, a.y, a.x/dataspec.FieldWidth*dataspec.FieldWidth+8, 32, a.mapKey)
			break
		}
	}
	if len(a.path) == 0 {
		t.Fatal("expected a valid route back to camp")
	}
	next := a.path[0]
	maxHP, armour := a.maxHP, a.arm
	n := &nxConn{s: s, act: a, aid: acc.AID, conn: 3, offered: contract.SupportedCaps, out: make(chan []byte, 256)}
	if _, err = db.GiveDrop(a.cid, 2100002, 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	holds, err := db.Holdings(a.cid)
	if err != nil || len(holds) != 4 {
		t.Fatal(holds, err)
	}
	pot := holds[3]
	drinkHeld(t, n, pot, 1, pot.Rev)
	if _, ok := n.holding(pot.IID); ok || a.hp != 920 || a.pots.HPUntil == 0 || len(a.path) == 0 || a.path[0] != next {
		t.Fatal("a medium dose must work while moving below level 40", a.hp, a.pots)
	}
	if a.maxHP != maxHP || a.arm != armour || learnedMask(a) != 15 {
		t.Fatal("lab and hero equipment or skills disagree", a.maxHP, maxHP, a.arm, armour, learnedMask(a))
	}
}

func TestDrinkUsesHeldDose(t *testing.T) {
	_, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.level = 200
	a.loadEquipment(nil, n.s.pack.Runes)
	a.hp, a.mp = 500, 100
	give := func(tpl int) nxstore.Holding {
		if _, err := db.GiveDrop(a.cid, tpl, 1, 0, 0); err != nil {
			t.Fatal(err)
		}
		rows, err := db.Holdings(a.cid)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range rows {
			if h.Tpl == tpl && h.Container == nxstore.BoxBag {
				return h
			}
		}
		t.Fatal("missing potion")
		return nxstore.Holding{}
	}
	medium, large, mana := give(2100002), give(2100003), give(2100013)
	drink := func(h nxstore.Holding, group byte, rev int64) {
		drinkHeld(t, n, h, group, rev)
	}
	drink(medium, 2, medium.Rev)
	drink(medium, 1, medium.Rev+1)
	if h, ok := n.holding(medium.IID); !ok || h.Rev != medium.Rev || a.hp != 500 || a.mp != 100 || a.pots.HPUntil != 0 {
		t.Fatal("invalid group or stale item consumed a potion")
	}
	drink(medium, 1, medium.Rev)
	if _, ok := n.holding(medium.IID); ok || a.hp != 1300 {
		t.Fatal("wrong HP dose", a.hp)
	}
	drink(large, 1, large.Rev)
	drink(mana, 2, mana.Rev)
	if _, ok := n.holding(large.IID); !ok || a.hp != 1300 || a.mp != min(700, a.maxMP) {
		t.Fatal("size bypassed group cooldown or blocked other group")
	}
	a.pots.HPUntil = 0
	a.hp = a.maxHP
	drink(large, 1, large.Rev)
	if _, ok := n.holding(large.IID); !ok || a.pots.HPUntil != 0 {
		t.Fatal("full health consumed a potion")
	}
}

func TestDrinkSavesLifeWithDose(t *testing.T) {
	_, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.hp, a.mp, a.maxMP = 100, 20, 200
	if err := db.SavePlace(a.cid, "grassland", 24, 32, 0, a.hp); err != nil {
		t.Fatal(err)
	}
	bag, ok, err := db.ClaimStarterSupplies(a.cid)
	if err != nil || !ok {
		t.Fatal("starter pack", ok, err)
	}
	n.loadPurse(a.cid)
	rows, err := db.Holdings(a.cid)
	if err != nil {
		t.Fatal(err)
	}
	var red, blue nxstore.Holding
	for _, h := range rows {
		switch h.Tpl {
		case 2100001:
			red = h
		case 2100011:
			blue = h
		}
	}
	if red.Qty != 5 || blue.Qty != 3 {
		t.Fatal("supplies", red, blue)
	}
	before := a.pots
	check := func(hp, mp, x int, rev int64) {
		t.Helper()
		saved, _, _, _, err := db.Trail(a.cid)
		if err != nil || saved != hp || a.hp != hp || a.mp != mp {
			t.Fatal("live and saved vitals", a.hp, a.mp, saved, err)
		}
		if p, err := db.Person(a.cid); err != nil || p.MapKey != "grassland" || p.X != x || p.Y != 32 {
			t.Fatal("saved position", p, err)
		}
		if got, err := db.BagRev(a.cid); err != nil || got != rev || a.bagRev != rev {
			t.Fatal("bag", got, a.bagRev, err)
		}
	}
	reject := func(h nxstore.Holding, group byte) {
		t.Helper()
		drinkHeld(t, n, h, group, h.Rev)
		if got, found := n.holding(h.IID); !found || got != h || a.pots != before {
			t.Fatal("lost dose or started cooldown", got, a.pots)
		}
		check(100, 20, 24, bag)
		if code, _ := wire.U16(leapFrame(t, n, wire.MsgReject)[3]); code != contract.CodeClosed {
			t.Fatal("save failure", code)
		}
	}
	a.mapKey = "closed" // saveLayer must reject the destination after the stack update.
	reject(red, 1)
	a.mapKey = "grassland"
	db.Hook = func() error { return errors.New("interrupt drink") }
	reject(red, 1)
	reject(blue, 2)
	db.Hook = nil
	drinkHeld(t, n, red, 1, red.Rev)
	check(232, 20, a.x, bag+1)
	drinkHeld(t, n, blue, 2, 0) // legacy request without an item revision
	check(232, 80, a.x, bag+2)
	if a.pots.HPUntil == 0 || a.pots.MPUntil == 0 {
		t.Fatal("missing cooldown", a.pots)
	}
	for _, h := range []nxstore.Holding{red, blue} {
		h.Qty--
		h.Rev++
		if got, found := n.holding(h.IID); !found || got != h {
			t.Fatal("wrong dose", h, got)
		}
	}
}

func TestDrinkReturnPlace(t *testing.T) {
	a := actor{mapKey: "royalia", x: 48, y: 46, layer: 1, board: 2, hp: 100}
	check := func(m string, x, y int, layer byte) {
		t.Helper()
		want := nxstore.FieldPlace{MapKey: m, X: x, Y: y, Board: 2, HP: 232, Layer: layer}
		if got := a.fieldPlace(232); got != want || a.hp != 100 {
			t.Fatal("staged return position", got, want, a.hp)
		}
	}
	check("royalia", 48, 46, 1)
	a.mapKey = "tower"
	a.changeFloor(3)
	check("tower", 48, 32, 0)
	a.climb = nil
	a.maze = mazeVisit{ID: 2, Site: nxstore.DigSite{Map: "grassland", X: 30, Y: 32}}
	check("grassland", 30, 32, 0)
}

func TestPotionSupplyModel(t *testing.T) {
	e := expeditionLab{
		a:    actor{level: 110, hp: 400, maxHP: 1000, mp: 40, maxMP: 100},
		pots: [2][3]int{{1, 1, 1}, {1, 1, 1}},
	}
	e.supply()
	if e.a.hp != 1000 || e.a.mp != 100 || e.pots != [2][3]int{{1, 0, 1}, {0, 1, 1}} || e.buy != 0 {
		t.Fatal("use the smallest dose that fills each deficit", e.pots, e.buy)
	}
	e.now = 100
	e.a.maxHP = 5000
	e.supply()
	if e.a.hp != 3400 || e.pots[0] != [3]int{1, 0, 0} || e.buy != 0 {
		t.Fatal("missing fallback to largest dose", e.pots, e.buy)
	}
	e.now = 200
	e.a.hp = 1000
	e.pots = [2][3]int{}
	e.matchDeficit = true
	e.supply()
	if e.a.hp != 3400 || e.bought != [3]int{0, 0, 1} || e.buy != 1000 {
		t.Fatal("purchased dose and charge disagree", e.bought, e.buy)
	}
}

func TestMediumDoseCampHint(t *testing.T) {
	const hint = "缺血超800可试大生命药，回2400点，比中瓶多花600 AQUA。生命药共用5秒冷却。"
	for _, tc := range []struct {
		name                           string
		level, missing, overkill, want int
	}{
		{"one left", 110, 900, 99, 1},
		{"exactly zero", 110, 900, 100, 0},
		{"recovered", 160, 800, 0, 0},
		{"early", 109, 900, 0, 0},
		{"limited", 197, 2600, 1600, 0},
		{"last point", 197, 2600, 1599, 1},
		{"expired", 197, 1200, 1, 0},
		{"full heal", 197, 1200, 1, 0},
		{"partial heal", 197, 1200, 50, 0},
		{"partial survived", 197, 1200, 49, 1},
		{"other drinks", 197, 1200, 50, 1},
		{"replaced", 197, 1200, 50, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db, players := mazeFixture(t)
			n, peer := players[0], players[1]
			a := n.act
			a.job, a.sex, a.level = 3, 2, tc.level
			a.mapKey, a.zoneKey, a.x, a.y = "wasteland", "wasteland.throne", 836, 32
			a.loadEquipment(nil, s.pack.Runes)
			a.hp, a.mp = a.maxHP-tc.missing, 1
			if a.hp <= 0 || zoneAt(a.mapKey, a.x, a.y) != a.zoneKey {
				t.Fatal("invalid fixture", a.hp, a.maxHP)
			}
			medium := giveCampPotion(t, db, a, 2100002)
			drinkHeld(t, n, medium, 1, medium.Rev+1)
			if a.bigDoseGain != 0 || a.pots.HPUntil != 0 || a.hp != a.maxHP-tc.missing {
				t.Fatal("stale dose affected camp advice")
			}
			drinkHeld(t, n, medium, 1, medium.Rev)
			if a.hp != a.maxHP-tc.missing+800 || a.pots.HPUntil != 100 {
				t.Fatal("medium dose", a.hp, a.maxHP, a.pots)
			}
			switch tc.name {
			case "expired":
				a.pots.HPUntil = 0
			case "full heal", "partial heal", "partial survived":
				a.hp = a.maxHP
				if tc.name != "full heal" {
					a.hp -= 50
				}
				n.hurt(100)
			case "other drinks", "replaced":
				large := giveCampPotion(t, db, a, 2100003)
				if tc.name == "replaced" {
					a.pots.HPUntil = 0
					a.hp = a.maxHP - 2600
				}
				drinkHeld(t, n, large, 1, large.Rev)
				if _, left := n.holding(large.IID); left != (tc.name == "other drinks") {
					t.Fatal("large dose cooldown", left)
				}
				mp := giveCampPotion(t, db, a, 2100011)
				drinkHeld(t, n, mp, 2, mp.Rev)
			}
			until := a.pots.HPUntil
			n.hurt(a.hp + tc.overkill)
			if a.returns != 1 || a.pots.HPUntil != until || a.hp != a.maxHP {
				t.Fatal("camp or cooldown", a.returns, a.pots)
			}
			checkCampHint(t, n, tc.want, hint)
			checkCampHint(t, peer, 0, "")
			n.hurt(a.hp)
			checkCampHint(t, n, 0, "")
		})
	}
}
