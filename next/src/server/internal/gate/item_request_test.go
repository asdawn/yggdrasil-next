package gate

import (
	"slices"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func TestFieldItemRequest(t *testing.T) {
	const id, rev = int64(1<<40 | 129), int64(1<<37 | 7)
	a := &actor{scene: 47}
	for _, op := range []string{"drink", "pick"} {
		t.Run(op, func(t *testing.T) {
			build := func(r int64) []byte {
				if op == "pick" {
					return pickRequest(t, a, groundItem{ID: id, Rev: r})
				}
				return potionRequest(t, a.scene, 1, id, r)
			}
			read := func(body []byte, want int64) bool {
				t.Helper()
				if op == "pick" {
					scene, got, r, ok := pickFields(body)
					if ok && want >= 0 && (scene != a.scene || got != id || r != want) {
						t.Fatal("pick fields", scene, got, r)
					}
					return ok
				}
				scene, group, got, r, ok := drinkFields(body)
				if ok && want >= 0 && (scene != a.scene || group != 1 || got != id || r != want) {
					t.Fatal("drink fields", scene, group, got, r)
				}
				return ok
			}
			body := build(rev)
			if !read(body, rev) || !read(build(0), 0) || !read(slices.Concat(body, []byte{31, 1, 42}), rev) {
				t.Fatal("full, legacy or extended message")
			}
			if read(build(-1), -1) {
				t.Error("negative revision")
			}
			for i := 0; i < len(body); {
				tag := body[i]
				next := i + 2 + int(body[i+1])
				if read(slices.Concat(body[:i], body[next:]), -1) {
					t.Error("missing", tag)
				}
				if read(slices.Concat(body, body[i:next]), -1) {
					t.Error("duplicate", tag)
				}
				if tag >= 8 && read(slices.Concat(body[:i], []byte{tag, 1, 1}, body[next:]), -1) {
					t.Error("wrong width", tag)
				}
				i = next
			}
		})
	}
}

func TestPartialRevisionKeepsLootAndPotion(t *testing.T) {
	s, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.level = 160
	a.loadEquipment(nil, s.pack.Runes)
	a.hp = 500
	h := giveCampPotion(t, db, a, 2100002)
	item := s.spawnGround(groundItem{Tpl: 1001004, Grade: 5, Plus: 7, Owner: a.cid, X: a.x, Y: a.y, MapKey: a.mapKey}, 0)
	before, err := db.Holdings(a.cid)
	if err != nil {
		t.Fatal(err)
	}
	// A complete low word with no high word must not mean revision zero.
	drink, pick := potionRequest(t, a.scene, 1, h.IID, h.Rev), pickRequest(t, a, item)
	n.onDrink(drink[:len(drink)-6])
	n.onPick(pick[:len(pick)-6])
	after, err := db.Holdings(a.cid)
	if err != nil || !slices.Equal(before, after) || len(s.ground) != 1 || s.ground[0] != item || a.hp != 500 || a.pots.HPUntil != 0 || a.bigDoseGain != 0 {
		t.Fatalf("incomplete request changed inventory or vitals: ground=%d hp=%d cooldown=%d err=%v", len(s.ground), a.hp, a.pots.HPUntil, err)
	}
	for range 2 {
		fields := leapFrame(t, n, wire.MsgReject)
		if code, _ := wire.U16(fields[3]); code != contract.CodeFormat {
			t.Fatal("wrong rejection", code)
		}
	}
	n.onDrink(drink)
	n.onPick(pick)
	rows, err := db.Holdings(a.cid)
	if err != nil || len(s.ground) != 0 || a.hp != 1300 || a.pots.HPUntil != 100 {
		t.Fatal("retry", err, a.hp, a.pots)
	}
	found := 0
	for _, row := range rows {
		if row.IID == h.IID {
			t.Fatal("potion not consumed")
		}
		if row.Tpl == item.Tpl && row.Grade == item.Grade && row.Plus == item.Plus {
			found++
		}
	}
	if found != 1 {
		t.Fatal("retried drop", found)
	}
}

func TestInventoryCommandTags(t *testing.T) {
	a := &actor{scene: 17}
	h := nxstore.Holding{Container: nxstore.BoxBag, Slot: 6}
	body := itemMoveRequest(t, a, h, 1, nxstore.BoxBag, 8)
	// An explicit zero pair is still valid on legacy bags.
	if got, ok := itemFields(slices.Concat(body, []byte{31, 1, 42})); !ok || got.iid != 0 || got.revision != 0 || got.srcSlot != 6 || got.dstSlot != 8 {
		t.Fatal("legacy move with extension", got, ok)
	}
	checkItemTags(t, body, func(cmd []byte) bool {
		_, ok := itemFields(cmd)
		return ok
	})
}

func checkItemTags(t *testing.T, body []byte, accepts func([]byte) bool) {
	t.Helper()
	if !accepts(slices.Concat(body, []byte{31, 1, 42})) {
		t.Fatal("complete command with extension")
	}
	for i := 0; i < len(body); {
		next := i + 2 + int(body[i+1])
		if accepts(slices.Concat(body[:i], body[next:])) {
			t.Error("missing", body[i])
		}
		if accepts(slices.Concat(body, body[i:next])) {
			t.Error("duplicate", body[i])
		}
		i = next
	}
}

func TestShopCommandTags(t *testing.T) {
	a := &actor{scene: 21, quote: 1<<40 | 2, quoteRev: 1, quoteWallet: 1<<35 | 6}
	checkItemTags(t, potionPriceRequest(a, 2100001, 2), func(cmd []byte) bool {
		_, _, _, _, _, _, _, _, ok := priceFields(cmd)
		return ok
	})
	checkItemTags(t, forgeAccept(a), func(cmd []byte) bool {
		_, _, _, _, ok := confirmFields(cmd)
		return ok
	})
}

func TestShopRetryAfterInvalidCommand(t *testing.T) {
	_, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.mapKey, a.zoneKey, a.x, a.y = "royalia", "royalia.city", 56, 30
	if _, _, err := db.GrantCoin(a.cid, 10000); err != nil {
		t.Fatal(err)
	}
	n.loadPurse(a.cid)
	before, err := db.Holdings(a.cid)
	if err != nil {
		t.Fatal(err)
	}
	r := potionPriceRequest(a, 2100001, 2)
	n.onPrice(r)
	leapFrame(t, n, wire.MsgQuote)
	quote, fee, coins, wallet, bag := a.quote, a.quoteTotal, a.coins, a.walletRev, a.bagRev
	if fee <= 0 {
		t.Fatal("potion price", fee)
	}
	// PC sends an explicit empty operation string and both legacy revisions.
	var accept wire.Builder
	accept.U32(1, a.scene)
	_ = accept.Str(2, "")
	accept.Q(3, 1)
	accept.Q(5, 1)
	accept.Q(7, quote)
	accept.Q(9, a.quoteRev)
	accept.Q(11, wallet)
	body, err := accept.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	reject := func() {
		t.Helper()
		if code, _ := wire.U16(leapFrame(t, n, wire.MsgReject)[3]); code != contract.CodeFormat {
			t.Fatal("shop rejection", code)
		}
		got, err := db.Holdings(a.cid)
		if err != nil || !slices.Equal(got, before) || a.quote != quote || a.settledQuote != 0 || a.coins != coins || a.walletRev != wallet || a.bagRev != bag {
			t.Fatal("invalid command changed quote or balance", err, a.quote, a.coins, a.bagRev)
		}
	}
	n.onConfirm(slices.Concat(body[:6], body[8:])) // omitted operation string
	reject()
	n.onConfirm(slices.Concat(body, body[len(body)-6:]))
	reject()
	n.onPrice(slices.Concat(r, []byte{9, 4, 1, 0, 0, 0}))
	reject()
	n.onConfirm(body)
	leapFrame(t, n, wire.MsgEnd)
	rows, err := db.Holdings(a.cid)
	amount := 0
	for _, h := range rows {
		if h.Tpl == 2100001 {
			amount += h.Qty
		}
	}
	if err != nil || amount != 2 || a.coins != coins-fee || a.walletRev != wallet+1 || a.bagRev != bag+1 || a.settledQuote != quote {
		t.Fatal("purchase retry", err, amount, a.coins, a.walletRev, a.bagRev, a.settledQuote)
	}
}

func TestEtchUsesMainHandSlot(t *testing.T) {
	n, db := smithFixture(t)
	a := n.act
	const rune = 2000033
	if _, err := db.GiveDrop(a.cid, rune, 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	n.loadPurse(a.cid)
	holdings := func() []nxstore.Holding {
		t.Helper()
		items, err := db.Holdings(a.cid)
		if err != nil {
			t.Fatal(err)
		}
		return items
	}
	find := func(tpl int) nxstore.Holding {
		t.Helper()
		for _, h := range holdings() {
			if h.Tpl == tpl {
				return h
			}
		}
		t.Fatal("fixture missing", tpl)
		return nxstore.Holding{}
	}
	for _, tc := range []struct {
		verb                     byte
		material, result, option int
	}{{11, rune, rune, 601}, {12, nxstore.RunePowder, 0, 603}} {
		before := holdings()
		weapon, src := find(1001001), find(tc.material)
		coins, wallet, bag := a.coins, a.walletRev, a.bagRev
		for _, dst := range [][2]int{{nxstore.BoxBag, 1}, {nxstore.BoxEquip, 2}} {
			n.onItem(itemTargetRequest(t, a, src, tc.verb, dst[0], dst[1], weapon))
			if !slices.Equal(before, holdings()) || a.coins != coins || a.walletRev != wallet || a.bagRev != bag {
				t.Fatalf("verb %d destination %v changed inventory or balance %d -> %d", tc.verb, dst, coins, a.coins)
			}
			if code, _ := wire.U16(leapFrame(t, n, wire.MsgReject)[3]); code != contract.CodeRange {
				t.Fatal("destination", dst, code)
			}
		}
		fee, ok := n.s.pack.Runes.SocketCoin(tc.option, 1)
		if !ok {
			t.Fatal("missing cost", tc.option)
		}
		n.onItem(itemTargetRequest(t, a, src, tc.verb, nxstore.BoxEquip, 1, weapon))
		leapFrame(t, n, wire.MsgEnd)
		after := find(1001001)
		if after.Rune1 != tc.result || after.Rev != weapon.Rev+1 || a.coins != coins-int64(fee) || a.walletRev != wallet+1 || a.bagRev != bag+1 {
			t.Fatal("retry", tc.verb, after, a.coins, a.bagRev, a.walletRev)
		}
	}
}

func TestGuardSalvageChecksCurrentPreview(t *testing.T) {
	_, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.mapKey, a.zoneKey = "royalia", "royalia.city"
	for _, piece := range []struct{ tpl, plus, bind, dust int }{
		{1077155, 0, 0, 6}, {1078195, 9, 1, 10},
	} {
		rev, err := db.GiveDrop(a.cid, piece.tpl, piece.bind, nxstore.GuardGrade, piece.plus)
		if err != nil {
			t.Fatal(err)
		}
		a.bagRev = rev
		before, err := db.Holdings(a.cid)
		if err != nil {
			t.Fatal(err)
		}
		var h nxstore.Holding
		for _, item := range before {
			if item.Tpl == piece.tpl {
				h = item
			}
		}
		if h.IID == 0 {
			t.Fatal("drop missing", piece)
		}
		preview := func(bind, dust int) []byte {
			return itemMoveRequest(t, a, h, 13, bind, dust)
		}
		body := preview(piece.bind, piece.dust)
		n.offered = contract.BitItems
		n.onItem(body)
		n.offered |= contract.BitTraining
		n.onItem(preview(1-piece.bind, piece.dust))
		n.onItem(preview(piece.bind, piece.dust-1))
		a.mapKey = "wasteland"
		n.onItem(body)
		a.mapKey = "royalia"
		got, err := db.Holdings(a.cid)
		if err != nil || !slices.Equal(got, before) || a.bagRev != rev {
			t.Fatal("unconfirmed salvage", err, got)
		}
		n.onItem(body)
		n.onItem(body)
		got, err = db.Holdings(a.cid)
		if err != nil || a.bagRev != rev+1 {
			t.Fatal("duplicate receipt", err, rev, a.bagRev)
		}
		var powder int
		for _, item := range got {
			if item.IID == h.IID {
				t.Fatal("did not consume", h)
			}
			if item.Tpl == nxstore.RunePowder && item.Bind == piece.bind {
				powder += item.Qty
			}
		}
		if powder != piece.dust {
			t.Fatal("wrong powder or binding", piece, powder)
		}
	}
}

func TestSalvageOneConfirmedItem(t *testing.T) {
	_, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.mapKey, a.zoneKey = "royalia", "royalia.city"
	rev, err := db.GiveDrop(a.cid, 1061001, 0, 2, 0)
	if err != nil {
		t.Fatal(err)
	}
	a.bagRev = rev
	before, err := db.Holdings(a.cid)
	if err != nil {
		t.Fatal(err)
	}
	var ring nxstore.Holding
	for _, h := range before {
		if h.Tpl == 1061001 {
			ring = h
		}
	}
	if nxstore.SalvagePowder(ring) != 2 {
		t.Fatal("salvage fixture", ring)
	}
	body := itemMoveRequest(t, a, ring, 13, 0, 2)
	change := func(tag, value byte) []byte {
		t.Helper()
		cmd := slices.Clone(body)
		for i := 0; i < len(cmd); i += 2 + int(cmd[i+1]) {
			if cmd[i] == tag {
				cmd[i+2] = value
				return cmd
			}
		}
		t.Fatal("missing", tag)
		return nil
	}
	for _, invalid := range [][]byte{change(12, 0), change(12, 2), change(18, 1), slices.Concat(body, []byte{7, 1, 13})} {
		n.onItem(invalid)
		got, err := db.Holdings(a.cid)
		if err != nil || !slices.Equal(got, before) || a.bagRev != rev {
			t.Fatal("unconfirmed salvage changed bag", got, a.bagRev, rev, err)
		}
		if code, _ := wire.U16(leapFrame(t, n, wire.MsgReject)[3]); code != contract.CodeFormat {
			t.Fatal("salvage rejection", code)
		}
	}
	n.onItem(body)
	got, err := db.Holdings(a.cid)
	if err != nil || a.bagRev != rev+1 {
		t.Fatal("retry", a.bagRev, rev, err)
	}
	total := 0
	for _, h := range got {
		if h.IID == ring.IID {
			t.Fatal("ring still present")
		}
		if h.Tpl == nxstore.RunePowder {
			total += h.Qty
		}
	}
	if total != 2 {
		t.Fatal("salvage powder", total)
	}
}
