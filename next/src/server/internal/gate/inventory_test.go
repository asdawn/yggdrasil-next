package gate

import (
	"errors"
	"slices"
	"testing"

	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func TestStaleMoveAndDisconnectedLocker(t *testing.T) {
	s, db, players := mazeFixture(t)
	n := players[0]
	cid := n.act.cid
	for _, tpl := range []int{1001002, 1001003} {
		if _, err := db.GiveDrop(cid, tpl, 0, 1, 0); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := db.Holdings(cid)
	if err != nil {
		t.Fatal(err)
	}
	first, second := rows[len(rows)-2], rows[len(rows)-1]
	move := nxstore.ItemMove{Verb: 2, From: nxstore.BoxBag, Slot: first.Slot, To: nxstore.BoxEquip, Target: 1, IID: first.IID, Revision: first.Rev}
	if _, err := s.dir.MoveItem(n.aid, cid, n.conn, move); err != nxstore.ErrUnmet {
		t.Fatal("connected equip requires the wearer's profile", err)
	}
	wearer := n.act.wearer()
	move.Wearer = &wearer
	send := func() error { _, err := s.dir.MoveItem(n.aid, cid, n.conn, move); return err }
	if _, err := db.Relocate(cid, 1, nxstore.BoxBag, first.Slot, nxstore.BoxBag, second.Slot); err != nil {
		t.Fatal(err)
	}
	if err := send(); !errors.Is(err, nxstore.ErrRevision) {
		t.Fatal("changed slot", err)
	}
	move.Slot = second.Slot
	if err := send(); !errors.Is(err, nxstore.ErrRevision) {
		t.Fatal("changed version", err)
	}
	move.Revision++
	if err := send(); err != nil {
		t.Fatal(err)
	}
	if err := send(); !errors.Is(err, nxstore.ErrRevision) {
		t.Fatal("repeated equip", err)
	}
	if h, ok := n.holding(first.IID); !ok || h.Container != nxstore.BoxEquip || h.Slot != 1 {
		t.Fatal(h)
	}
	s.dir.DropConn(n.conn)
	if err := send(); !errors.Is(err, nxstore.ErrOwner) {
		t.Fatal("stale connection", err)
	}
	if _, _, err := s.dir.PickDrop(n.aid, cid, n.conn, nxstore.FieldDrop{Tpl: 1001001}); !errors.Is(err, nxstore.ErrOwner) {
		t.Fatal("stale pickup", err)
	}
	if _, err := s.dir.ClaimLocker(n.aid, cid, n.conn, 1, 0, 0); !errors.Is(err, nxstore.ErrOwner) {
		t.Fatal("stale claim", err)
	}
}

func itemMoveRequest(t *testing.T, a *actor, h nxstore.Holding, verb byte, dst, slot int) []byte {
	t.Helper()
	return itemTargetRequest(t, a, h, verb, dst, slot, nxstore.Holding{})
}

func itemTargetRequest(t *testing.T, a *actor, h nxstore.Holding, verb byte, dst, slot int, target nxstore.Holding) []byte {
	t.Helper()
	var req wire.Builder
	req.U32(1, a.scene)
	_ = req.Str(2, "item")
	req.Q(3, 1)
	req.Q(5, 1)
	req.U8(7, verb)
	req.Q(8, h.IID)
	req.Q(10, h.Rev)
	req.U32(12, 1)
	req.Q(13, int64(h.Container))
	req.U32(15, uint32(h.Slot))
	req.Q(16, target.IID)
	req.U8(18, 0)
	req.Q(19, int64(dst))
	req.U32(21, uint32(slot))
	req.Q(22, target.Rev)
	body, err := req.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestBoundRegionGearAtCounter(t *testing.T) {
	s, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.mapKey, a.zoneKey, a.x, a.y = "royalia", "royalia.center", 69, 40
	// Force the atlas roll, not the resulting armour family or grade.
	for _, tc := range []struct {
		zone          string
		level         int
		elite         bool
		family, grade int
	}{
		{"frostvalley.drift", 50, false, 1064, 2},
		{"frostvalley.drift", 67, true, 1064, 2},
		{"wasteland.camp", 147, true, 1077, 2},
		{"wasteland.citadel", 187, true, 1078, 3},
		{"wasteland.camp", 155, true, 1077, 6},
		{"wasteland.citadel", 195, true, 1078, 6},
	} {
		items := regionLoot(tc.zone, 1, tc.level, tc.level, tc.elite, func(string) int { return 0 })
		found := false
		for _, item := range items {
			if item.Tpl/1000 != tc.family {
				continue
			}
			found = true
			if item.Grade != tc.grade {
				t.Fatal("atlas grade changed", item)
			}
			if _, err := db.GiveDrop(a.cid, item.Tpl, nxstore.BindStarter, item.Grade, 10); err != nil {
				t.Fatal(err)
			}
			holds, err := db.Holdings(a.cid)
			if err != nil {
				t.Fatal(err)
			}
			var gear nxstore.Holding
			for _, h := range holds {
				if h.Tpl == item.Tpl && h.Grade == item.Grade {
					gear = h
				}
			}
			n.onItem(itemMoveRequest(t, a, gear, 8, nxstore.BoxShared, 0))
			if _, ok := n.holding(gear.IID); !ok {
				t.Fatal("shared bound gear", gear)
			}
			n.onItem(itemMoveRequest(t, a, gear, 8, nxstore.BoxPersonal, 0))
			rows, err := s.dir.VaultItems(a.cid)
			if err != nil || len(rows) != 1 || rows[0].Container != nxstore.BoxPersonal || rows[0].IID != gear.IID {
				t.Fatal("personal deposit", gear, rows, err)
			}
			n.onItem(itemMoveRequest(t, a, rows[0], 9, nxstore.BoxBag, 0))
			gear.Rev += 2
			if h, ok := n.holding(gear.IID); !ok || h != gear {
				t.Fatal("personal withdrawal", gear, h)
			}
		}
		if !found {
			t.Fatal("expected regional piece", tc, items)
		}
	}
}

func TestRegionalGuardDropToVault(t *testing.T) {
	s, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	for _, tc := range []struct {
		zone                     string
		tpl, slot, def, oldGrade int
	}{{"wasteland.camp", 1077155, 4, 71, 2}, {"wasteland.citadel", 1078195, 5, 90, 3}} {
		idx := -1
		for i, m := range s.mobs {
			if m.Zone == tc.zone && m.Elite {
				if m.Level != tc.tpl%1000 {
					t.Fatal("unexpected elite level", m.Name, m.Level)
				}
				idx = i
			}
		}
		if idx < 0 {
			t.Fatal("missing elite", tc.zone)
		}
		m := s.mobs[idx]
		a.mapKey, a.zoneKey, a.x, a.y, a.level = parentOf(m.Zone), m.Zone, m.X, m.Y, m.Level
		a.hunt.Beasts = 14
		dropped := false
		for tick := 1; tick <= 1000 && !dropped; tick++ {
			_, grants := fieldRewards(a, m.Level, m.Elite, uint32(idx+1), tick)
			for _, g := range grants {
				if g.Tpl != tc.tpl {
					continue
				}
				if g.Grade != nxstore.GuardGrade || g.Plus != 0 || g.Bind != 0 {
					t.Fatal("bad guard drop", g)
				}
				drop := s.spawnGround(groundItem{Tpl: g.Tpl, Grade: g.Grade, Plus: g.Plus, Bind: g.Bind, Owner: a.cid, MapKey: a.mapKey, X: a.x, Y: a.y}, 0)
				n.onPick(pickRequest(t, a, drop))
				dropped = true
			}
		}
		if !dropped {
			t.Fatal("no drop", tc)
		}
		find := func(grade int) nxstore.Holding {
			t.Helper()
			rows, err := db.Holdings(a.cid)
			if err != nil {
				t.Fatal(err)
			}
			for _, h := range rows {
				if h.Tpl == tc.tpl && h.Grade == grade {
					return h
				}
			}
			t.Fatal("missing item", tc, grade)
			return nxstore.Holding{}
		}
		h := find(nxstore.GuardGrade)
		if h.Container != nxstore.BoxBag || h.Bind != 0 || h.MaxDur != 1000 || h.Dur != 1000 {
			t.Fatal("pickup", h)
		}
		a.mapKey, a.zoneKey, a.x, a.y = "royalia", "royalia.center", 69, 40
		a.level = m.Level - 1
		n.onItem(itemMoveRequest(t, a, h, 2, nxstore.BoxEquip, tc.slot))
		a.level = m.Level
		n.onItem(itemMoveRequest(t, a, h, 2, nxstore.BoxEquip, 3))
		if got := find(nxstore.GuardGrade); got != h {
			t.Fatal("invalid wear bound a drop", got)
		}
		n.onItem(itemMoveRequest(t, a, h, 2, nxstore.BoxEquip, tc.slot))
		worn := find(nxstore.GuardGrade)
		if worn.IID != h.IID || worn.Container != nxstore.BoxEquip || worn.Slot != tc.slot || worn.Bind != nxstore.BindStarter || armourBonus(worn) != tc.def {
			t.Fatal("wear", worn, armourBonus(worn))
		}
		n.onItem(itemMoveRequest(t, a, worn, 3, nxstore.BoxBag, 0))
		stored := find(nxstore.GuardGrade)
		n.onItem(itemMoveRequest(t, a, stored, 8, nxstore.BoxShared, 0))
		if find(nxstore.GuardGrade) != stored {
			t.Fatal("shared bound piece")
		}
		n.onItem(itemMoveRequest(t, a, stored, 8, nxstore.BoxPersonal, 0))
		stash, err := s.dir.VaultItems(a.cid)
		if err != nil {
			t.Fatal(err)
		}
		ok := false
		for _, v := range stash {
			if v.IID == stored.IID && v.Container == nxstore.BoxPersonal && v.Grade == nxstore.GuardGrade && v.Bind == nxstore.BindStarter {
				ok = true
			}
		}
		if !ok {
			t.Fatal("personal vault", stash)
		}
		if _, err = db.GiveDrop(a.cid, tc.tpl, 0, tc.oldGrade, 0); err != nil {
			t.Fatal(err)
		}
		old := find(tc.oldGrade)
		a.level = m.Level
		n.onItem(itemMoveRequest(t, a, old, 2, nxstore.BoxEquip, tc.slot))
		if got := find(tc.oldGrade); got.Container != nxstore.BoxEquip || got.Bind != 0 {
			t.Fatal("changed legacy binding", got)
		}
	}
}

func TestVaultStackAtCounter(t *testing.T) {
	s, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.mapKey, a.zoneKey, a.x, a.y = "royalia", "royalia.center", 69, 40
	give := func() nxstore.Holding {
		t.Helper()
		if _, err := db.GiveDrop(a.cid, 2000004, 0, 0, 0); err != nil {
			t.Fatal(err)
		}
		rows, err := db.Holdings(a.cid)
		if err != nil || len(rows) != 2 {
			t.Fatal(rows, err)
		}
		return rows[1]
	}
	for i := 0; i < 2; i++ {
		n.onItem(itemMoveRequest(t, a, give(), 8, nxstore.BoxPersonal, 0))
	}
	page, err := s.dir.VaultItems(a.cid)
	if err != nil || len(page) != 1 || page[0].Qty != 2 {
		t.Fatal(page, err)
	}
	target := give()
	for i := 1; i < nxstore.VaultSlots; i++ {
		if _, err := db.GiveDrop(a.cid, 1001002, 0, 1, 0); err != nil {
			t.Fatal(err)
		}
	}
	request := itemMoveRequest(t, a, page[0], 9, nxstore.BoxBag, 0)
	a.x -= 3
	n.onItem(request)
	if h, ok := n.holding(target.IID); !ok || h != target {
		t.Fatal("withdrawal outside counter", h)
	}
	a.x += 3
	n.onItem(request)
	n.onItem(request)
	if h, ok := n.holding(target.IID); !ok || h.Qty != 3 || h.Rev != target.Rev+1 {
		t.Fatal("withdrawal missing or repeated", h)
	}
	if rows, err := s.dir.VaultItems(a.cid); err != nil || len(rows) != 0 {
		t.Fatal("source not cleared", rows, err)
	}
}

func pickRequest(t *testing.T, a *actor, item groundItem) []byte {
	t.Helper()
	var request wire.Builder
	request.U32(1, a.scene)
	_ = request.Str(2, "pick")
	request.Q(3, 1)
	request.Q(5, 1)
	request.U32(7, 0)
	request.Q(8, item.ID)
	request.Q(10, item.Rev)
	body, err := request.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestCatalogueMaterialStacks(t *testing.T) {
	s, db, players := mazeFixture(t)
	cid := players[0].act.cid
	want := map[int]bool{}
	for _, it := range s.pack.Items {
		if it.Kind != 3 {
			continue
		}
		if it.Stack != 999 {
			t.Fatal("material capacity changed", it)
		}
		want[it.ID] = true
		if _, err := db.GiveDrop(cid, it.ID, 0, 0, 0); err != nil {
			t.Fatal(it, err)
		}
		if _, stored, err := db.PickDrop(cid, nxstore.FieldDrop{Tpl: it.ID}); err != nil || stored {
			t.Fatal(it, stored, err)
		}
	}
	rows, err := db.Holdings(cid)
	if err != nil || len(want) == 0 {
		t.Fatal("missing materials", err)
	}
	for _, h := range rows {
		if h.Container != nxstore.BoxBag {
			continue
		}
		if !want[h.Tpl] || h.Qty != 2 || h.Rev != 2 {
			t.Fatal("expected one stack per material", h)
		}
		delete(want, h.Tpl)
	}
	if len(want) != 0 {
		t.Fatal("missing stacks", want)
	}
}

func TestRewardStacksAtCapacity(t *testing.T) {
	s, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	// Reserve a stack of each material. The final slot for the tower
	// pattern is unbound, so a bound reward may not merge there.
	for _, it := range [][2]int{{2000003, 1}, {2000009, 0}, {2000011, 1}, {2000011, 0}} {
		if _, err := db.GiveDrop(a.cid, it[0], it[1], 0, 0); err != nil {
			t.Fatal(err)
		}
	}
	for i := 4; i < 48; i++ {
		if _, err := db.GiveDrop(a.cid, 1001002, 0, 1, 0); err != nil {
			t.Fatal(err)
		}
	}
	for _, floor := range []int{3, 6, 9, 10} {
		towerExit(t, n, floor)
		if code := n.towerAction(10); code != 0 {
			t.Fatal("blocked at floor", floor, code)
		}
	}
	if a.climb != nil || a.checkpoint() != 10 || int(a.honours())&towerCrown == 0 {
		t.Fatal("last floor did not complete")
	}
	// A repeat pickup packet cannot duplicate a material or send it to
	// the locker after the first packet merged it into the full bag.
	collect := func(it groundItem) {
		body := pickRequest(t, a, it)
		n.onPick(body)
		n.onPick(body)
	}
	for i, m := range s.mobs {
		if !m.WorldBoss || m.Zone != "wasteland.throne" {
			continue
		}
		a.x, a.y, a.zoneKey, a.mapKey = m.X, m.Y, m.Zone, parentOf(m.Zone)
		for _, drop := range n.payKill(landHit{elite: true, level: m.Level, eid: uint32(i + 1), mx: m.X, my: m.Y}).drops {
			if drop.Tpl == 2000011 {
				collect(drop)
			}
		}
	}
	a.zoneKey, a.mapKey = "cave.gallery", "cave"
	for _, m := range s.mobs {
		if m.Zone == a.zoneKey {
			a.x, a.y = m.X, m.Y
			break
		}
	}
	collect(s.spawnGround(groundItem{Tpl: 2000009, Owner: a.cid, X: a.x, Y: a.y, MapKey: a.mapKey}, 0))
	rows, err := db.Holdings(a.cid)
	if err != nil {
		t.Fatal(err)
	}
	want := map[[2]int]int{{2000003, 1}: 4, {2000009, 0}: 2, {2000011, 1}: 3, {2000011, 0}: 1}
	for _, h := range rows {
		key := [2]int{h.Tpl, h.Bind}
		if qty, ok := want[key]; ok {
			if h.Qty != qty || h.Rev != int64(qty) {
				t.Fatalf("reward %+v want %d", h, qty)
			}
			delete(want, key)
		}
	}
	if _, total, err := db.LockerItems(a.cid); err != nil || total != 0 || len(want) != 0 {
		t.Fatal("unexpected overflow or missing reward", total, err, want)
	}
}

func TestFullLockerKeepsDropUntilRetry(t *testing.T) {
	s, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	for i := 0; i < 96; i++ {
		if _, _, err := db.PickDrop(a.cid, nxstore.FieldDrop{Tpl: 1001002}); err != nil {
			t.Fatal(err)
		}
	}
	item := s.spawnGround(groundItem{Tpl: 1001004, Owner: a.cid, Grade: 5, Plus: 7, X: a.x, Y: a.y, MapKey: a.mapKey}, 0)
	for i := 0; i < groundPageRows; i++ {
		s.spawnGround(groundItem{Tpl: 1001005 + i, Owner: a.cid, Grade: 1, X: a.x, Y: a.y, MapKey: a.mapKey}, 0)
	}
	before := slices.Clone(s.ground)
	n.sendGroundLocked()
	if row, _ := wire.Str(leapFrame(t, n, wire.MsgGroundList)[4]); row != "1,1,1001004,30,32" {
		t.Fatal("missing original first row", row)
	}
	checkRollback := func() {
		t.Helper()
		leapFrame(t, n, wire.MsgReject)
		n.sendGroundLocked()
		if len(n.out) != 0 || !slices.Equal(s.ground, before) {
			t.Fatalf("pickup failure changed ground order or contents, new frames %d, items %v", len(n.out), s.ground)
		}
	}
	body := pickRequest(t, a, item)
	n.onPick(body)
	checkRollback()
	holds, err := db.Holdings(a.cid)
	if err != nil {
		t.Fatal(err)
	}
	h := holds[len(holds)-1]
	if _, err := db.Consume(a.cid, h.IID, h.Rev); err != nil {
		t.Fatal(err)
	}
	db.Hook = func() error { return errors.New("commit interrupted") }
	n.onPick(body)
	db.Hook = nil
	checkRollback()
	n.onPick(body)
	n.onPick(body)
	holds, err = db.Holdings(a.cid)
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, h := range holds {
		if h.Tpl == item.Tpl && h.Grade == item.Grade && h.Plus == item.Plus {
			found++
		}
	}
	if found != 1 || !slices.Equal(s.ground, before[1:]) || a.lockerTotal != 48 {
		t.Fatal(found, s.ground, a.lockerTotal)
	}
}
