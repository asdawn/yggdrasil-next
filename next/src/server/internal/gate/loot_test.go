package gate

import (
	"fmt"
	"math/rand"
	"slices"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/sim"
	"reliquia/server/internal/wire"
)

func TestCoinPileAndItemRights(t *testing.T) {
	s := &NxServer{}
	item := groundItem{Owner: 1, Party: 3, X: 14, Y: 12, MapKey: "grassland", Coin: 120}
	it := s.spawnGround(item, 0)
	for _, age := range []int{0, ownerOnlyTicks, partyFreeTicks, groundLifeTick - 1} {
		if _, code := s.takeGround(it.ID, it.Rev, 2, 3, it.MapKey, 14, 12, age); code != contract.CodeOwner {
			t.Fatal("private share given away", age, code)
		}
	}
	if _, code := s.takeGround(it.ID, it.Rev, 1, 3, it.MapKey, 14, 12, groundLifeTick); code != contract.CodeMissing {
		t.Fatal("expired coin pile")
	}
	item.Tpl, item.Coin = 2100001, 0
	if item.available(2, 3, 0) || !item.available(2, 3, ownerOnlyTicks) || item.available(2, 4, ownerOnlyTicks) || !item.available(2, 4, partyFreeTicks) {
		t.Fatal("item ownership windows changed")
	}
	if (&nxConn{offered: contract.SupportedCaps &^ contract.BitLoot}).groundCoins() {
		t.Fatal("old clients require automatic credit")
	}
}

func TestGroundSweepMixedDeadlines(t *testing.T) {
	s := &NxServer{cap: new(sim.Capital)}
	var live []groundItem
	for i := 0; i < 257; i++ {
		age := int64(groundLifeTick - 1)
		if i%3 == 0 || i%13 == 0 {
			age++
		}
		item := groundItem{Tpl: 1001001 + i%20, X: 24, Y: 31, MapKey: "grassland"}
		item.protect(&huntClaim{owner: int64(i + 1)})
		got := s.spawnGround(item, -age)
		if got.Until > 0 {
			live = append(live, got)
		}
	}
	backing := s.ground
	s.sweepGround()
	if !slices.Equal(live, s.ground) {
		t.Fatal("reordered survivors", len(s.ground), len(live))
	}
	for _, it := range backing[len(live):] {
		if it != (groundItem{}) {
			t.Fatal("retained expired item", it.ID)
		}
	}
	s.sweepGround()
	if !slices.Equal(s.ground, live) {
		t.Fatal("changed live drops on same tick")
	}
	s.ground = pruneGround(s.ground, 1)
	if len(s.ground) != 0 {
		t.Fatal("late expiry", len(s.ground))
	}
}

func TestGroundRollbackOrderAndExpiry(t *testing.T) {
	s := &NxServer{cap: new(sim.Capital)}
	spawn := func(land int64) groundItem {
		it := groundItem{Tpl: 1001001, MapKey: "grassland", X: 24, Y: 32}
		it.protect(&huntClaim{owner: 5, party: []int64{7, 9}})
		return s.spawnGround(it, land)
	}
	take := func(it groundItem) {
		t.Helper()
		if got, code := s.takeGround(it.ID, it.Rev, 5, 0, it.MapKey, it.X, it.Y, 0); code != 0 || got != it {
			t.Fatal("take", code, got)
		}
	}
	first := spawn(-4)
	_ = spawn(-groundLifeTick)
	middle := spawn(-2)
	last := spawn(-1)
	take(first)
	take(middle)
	newer := spawn(0)
	s.sweepGround()
	// Two commits fail in reverse order after a new item landed and
	// another expired. The original indices no longer identify their slots.
	s.spawnGround(middle, 0)
	s.spawnGround(first, 0)
	s.spawnGround(middle, 0)
	if !slices.Equal(s.ground, []groundItem{first, middle, last, newer}) {
		t.Fatal("changed order or rights", s.ground)
	}
	s.sweepGround()
	take(newer)
	if old := s.ground[:4][3]; old.claim != nil {
		t.Fatal("removed claim retained")
	}
	s.ground[1].Until = 0
	s.sweepGround()
	if !slices.Equal(s.ground, []groundItem{first, last}) || s.ground[:3][2].claim != nil {
		t.Fatal("expired claim retained", s.ground)
	}
	if _, code := s.takeGround(last.ID, last.Rev, 5, 0, last.MapKey, last.X, last.Y, int(last.Until)); code != contract.CodeMissing || !slices.Equal(s.ground, []groundItem{first}) || s.ground[:2][1].claim != nil {
		t.Fatal("pickup at expiry retained a claim", code, s.ground)
	}
}

func TestLateCoinShareCannotUndoNewerWallet(t *testing.T) {
	s, _, players := mazeFixture(t)
	a := players[0].act
	for _, g := range []coinGrant{
		{cid: a.cid, coins: 180, rev: 3},
		{cid: a.cid, coins: 110, rev: 2},
		{cid: a.cid, coins: 90, rev: 3},
	} {
		s.refreshContributors(killSide{coins: []coinGrant{g}})
	}
	if a.coins != 180 || a.walletRev != 3 {
		t.Fatal("stale wallet", a.coins, a.walletRev)
	}
}

func TestGroundPageCutoff(t *testing.T) {
	page := func(drops []groundItem) []groundChoice {
		var visible []groundChoice
		near := 0
		for _, it := range drops {
			row := groundRow{ID: it.ID, Coin: it.Coin, Tpl: it.Tpl, X: it.X}
			visible = append(visible, groundChoice{groundRow: row, distance: it.X})
			if it.X <= pickReach {
				near++
			}
		}
		return groundPage(visible, near)
	}
	var drops []groundItem
	for i := 1; i <= 12; i++ {
		drops = append(drops, groundItem{ID: int64(i), Coin: int64(i)})
	}
	drops = append(drops, groundItem{ID: 13, Tpl: 2000004, X: pickReach + 1})
	if got := page(drops); len(got) != 12 || got[11].ID != 12 {
		t.Fatal("out-of-reach loot displaced pickup", got)
	}
	drops[12].X = pickReach
	if got := page(drops); len(got) != 12 || got[0].ID != 1 || got[10].ID != 11 || got[11].ID != 13 {
		t.Fatal("nearest duplicates not preserved", got)
	}
	for i := range drops {
		drops[i].Coin, drops[i].Tpl = 0, 1001001+i
	}
	if got := page(drops); len(got) != 12 || got[11].ID != 12 {
		t.Fatal("distinct items should stay nearest-first", got)
	}
}

// Compare against directly sorting complete rows and reserving ID sets,
// independently of the rank table or the in-place selection of indices.
func TestGroundPageStableSelection(t *testing.T) {
	rng := rand.New(rand.NewSource(104))
	for _, count := range []int{0, 1, 3, 11, 12, 13, 48, 255, 256, 257, 520} {
		for _, radius := range []int{0, pickReach, pickReach + 1, groundViewReach} {
			for _, kinds := range []int{1, 6, 13, 160} {
				rows := make([]groundChoice, count)
				near := 0
				for i := range rows {
					k, d := rng.Intn(kinds), rng.Intn(radius+1)
					rows[i] = groundChoice{groundRow: groundRow{ID: int64(i + 1), Rev: 1, Tpl: 1001001 + k%4, Grade: k / 4 % 4, Plus: k / 16 % 5, priority: byte(1 + rng.Intn(3))}, distance: d, bind: k / 80}
					if k == 0 {
						rows[i].Coin = int64(i + 1)
						rows[i].Tpl = 0
						rows[i].priority = 1
					}
					if d <= pickReach {
						near++
					}
				}
				got := groundPage(slices.Clone(rows), near)
				slices.SortStableFunc(rows, func(a, b groundChoice) int {
					if near > groundPageRows && a.distance == b.distance && a.distance <= pickReach {
						return int(a.priority) - int(b.priority)
					}
					return a.distance - b.distance
				})
				keep := map[int64]bool{}
				if near > groundPageRows {
					seen := map[[4]int]bool{}
					for _, it := range rows[:near] {
						key := [4]int{it.Tpl, it.Grade, it.Plus, it.bind}
						if !seen[key] && len(keep) < groundPageRows {
							keep[it.ID] = true
							seen[key] = true
						}
					}
				}
				for _, it := range rows {
					if len(keep) < groundPageRows {
						keep[it.ID] = true
					}
				}
				want := slices.DeleteFunc(rows, func(it groundChoice) bool { return !keep[it.ID] })
				if !slices.Equal(got, want) {
					t.Fatalf("count %d radius %d kinds %d: got %v want %v", count, radius, kinds, got, want)
				}
			}
		}
	}
}

func TestCrowdedGroundProtection(t *testing.T) {
	s, _, players := mazeFixture(t)
	n, peer := players[0], players[1]
	x, y := n.act.x, n.act.y
	peer.act.x, peer.act.y = x, y
	other := dropClient(s, x, y, contract.SupportedCaps)
	add := func(tpl int, land int64, dx int) groundItem {
		v := groundItem{Tpl: tpl, X: x + dx, Y: y, MapKey: n.act.mapKey}
		v.protect(&huntClaim{owner: n.act.cid, party: []int64{peer.act.cid}})
		return s.spawnGround(v, land)
	}
	first := func(c *nxConn, expected groundItem, priority byte) {
		t.Helper()
		c.sendGroundLocked()
		page := leapFrame(t, c, wire.MsgGroundList)
		count, _ := u8(page[3])
		row, _ := wire.Str(page[4])
		pri, _ := u8(page[16])
		want := fmt.Sprintf("%d,%d,%d,%d,%d", expected.ID, expected.Rev, expected.Tpl, expected.X, expected.Y)
		if count != 12 || row != want || pri != priority {
			t.Fatalf("rows=%d, first=%s rights=%d, want %s rights=%d", count, row, pri, want, priority)
		}
	}
	old := add(1001001, -partyFreeTicks, 0)
	for i := 1; i < 12; i++ {
		add(1001001+i, -partyFreeTicks, 0)
	}
	first(n, old, 3)
	first(peer, old, 3)
	first(other, old, 3)
	// A nearer item always wins, even against the owner's new drop.
	add(2000011, 0, 1)
	n.sendGroundLocked()
	if len(n.out) != 0 {
		t.Fatal("distant item displaced a closer one")
	}
	item := add(2000004, 0, 0)
	first(n, item, 1)
	peer.sendGroundLocked()
	if len(peer.out) != 0 {
		t.Fatal("private item leaked")
	}
	if _, code := s.takeGround(item.ID, item.Rev, peer.act.cid, 0, item.MapKey, x, y, 0); code != contract.CodeOwner {
		t.Fatal("protection changed", code)
	}
	s.ground[len(s.ground)-1].Land = -ownerOnlyTicks
	first(peer, item, 2)
	other.sendGroundLocked()
	if len(other.out) != 0 {
		t.Fatal("party item leaked to bystander")
	}
	n.sendGroundLocked()
	if len(n.out) != 0 {
		t.Fatal("unchanged owner page resent")
	}
	s.ground[len(s.ground)-1].Land = -partyFreeTicks
	first(peer, old, 3)
	first(n, old, 3)
	other.sendGroundLocked()
	if len(other.out) != 0 {
		t.Fatal("public item should keep stable insertion order")
	}
	// Repeated templates also reserve the protected instance.
	duplicate := add(old.Tpl, 0, 0)
	first(n, duplicate, 1)
	if got, code := s.takeGround(duplicate.ID, duplicate.Rev, n.act.cid, 0, duplicate.MapKey, x, y, 0); code != 0 || got != duplicate {
		t.Fatal("wrong instance", code, got)
	}
	first(n, old, 3)
	// A private item still precedes a team item when both are new.
	fresh := add(2000008, -ownerOnlyTicks, 0)
	first(peer, fresh, 2)
	own := s.spawnGround(groundItem{Owner: peer.act.cid, MapKey: n.act.mapKey, X: x, Y: y, Tpl: 2000011}, 0)
	first(peer, own, 1)
}

func TestCrowdedBossGroundList(t *testing.T) {
	s, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	eid := uint32(0)
	for i, m := range s.mobs {
		if m.WorldBoss && m.Zone == "wasteland.throne" {
			eid = uint32(i + 1)
			a.x, a.y, a.zoneKey, a.mapKey = m.X-2, m.Y, m.Zone, parentOf(m.Zone)
			break
		}
	}
	if eid == 0 {
		t.Fatal("missing throne boss")
	}
	spawn := func(it groundItem) groundItem {
		it.X, it.Y, it.Owner, it.MapKey = a.x, a.y, a.cid, a.mapKey
		return s.spawnGround(it, 0)
	}
	var coins []groundItem
	for i := 1; i <= 12; i++ {
		coins = append(coins, spawn(groundItem{Coin: int64(i)}))
	}
	// Same template but two qualities must be independently selectable.
	common := spawn(groundItem{Tpl: 1001001, Grade: 1})
	rare := spawn(groundItem{Tpl: 1001001, Grade: 5, Plus: 7})
	m := s.mobs[eid-1]
	var reward groundItem
	for _, drop := range n.payKill(landHit{elite: true, level: m.Level, eid: eid, mx: m.X, my: m.Y}).drops {
		if drop.Tpl == 2000011 {
			reward = drop
		}
	}
	if reward.ID == 0 {
		t.Fatal("missing boss pattern")
	}
	n.sendGroundLocked()
	readPage := func() map[int64]int {
		t.Helper()
		page := map[int64]int{}
		for len(n.out) > 0 {
			f, _, err := wire.Decode(<-n.out)
			if err != nil {
				t.Fatal(err)
			}
			if f.ID != wire.MsgGroundList {
				continue
			}
			fields, err := wire.Parse(f.Body)
			if err != nil {
				t.Fatal(err)
			}
			rows := wire.FieldMap(fields)
			count, ok := u8(rows[3])
			if !ok || count > 12 {
				t.Fatal("invalid ground list", count)
			}
			for i := byte(0); i < count; i++ {
				s, ok := wire.Str(rows[4+i])
				var id int64
				if _, err := fmt.Sscanf(s, "%d,", &id); !ok || err != nil {
					t.Fatal("ground id", s, err)
				}
				grade, _ := u8(rows[32+i])
				plus, _ := u8(rows[48+i])
				page[id] = int(grade)*100 + int(plus)
			}
		}
		return page
	}
	page := readPage()
	if _, ok := page[reward.ID]; !ok || len(page) != 12 || page[common.ID] != 100 || page[rare.ID] != 507 {
		t.Fatal("boss pattern or quality hidden behind currency", page)
	}
	n.sendGroundLocked()
	if len(n.out) != 0 {
		t.Fatal("unchanged crowded page resent")
	}
	n.onPick(pickRequest(t, a, reward))
	page = readPage()
	if _, ok := page[reward.ID]; ok {
		t.Fatal("picked reward still visible")
	}
	items, err := db.Holdings(a.cid)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, h := range items {
		if h.Tpl == reward.Tpl && h.Bind == reward.Bind {
			found = true
		}
	}
	if !found {
		t.Fatal("missing reward")
	}
	for _, coin := range coins {
		if _, ok := page[coin.ID]; !ok {
			t.Fatal("coin never surfaced", coin.ID, page)
		}
		n.onPick(pickRequest(t, a, coin))
		page = readPage()
	}
	if wallet, _, err := db.Wallet(a.cid); err != nil || wallet != 78 {
		t.Fatal("currency lost or merged", wallet, err)
	}
}
