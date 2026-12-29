package gate

import (
	"testing"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func smithFixture(t *testing.T) (*nxConn, *nxstore.DB) {
	t.Helper()
	_, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.mapKey, a.zoneKey, a.x, a.y = "royalia", "royalia.city", 27, 35
	coin, rev, err := db.GrantCoin(a.cid, 200000)
	if err != nil {
		t.Fatal(err)
	}
	a.coins, a.walletRev = coin, rev
	for i := 0; i < 16; i++ {
		if i < 4 {
			if _, err := db.GiveBound(a.cid, 2000011, 1); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := db.GiveBound(a.cid, 2000008, 0); err != nil {
			t.Fatal(err)
		}
	}
	return n, db
}

func forgeRequest(a *actor, recipe, revision int64, qty uint32) []byte {
	var b wire.Builder
	b.U32(1, 41)
	b.U32(2, a.scene)
	b.U8(3, 5)
	b.U32(4, 2)
	b.Q(5, recipe)
	b.Q(7, revision)
	b.U32(9, qty)
	b.U32(10, 0)
	b.Q(11, 0)
	b.Q(13, 0)
	body, _ := b.Bytes()
	return body
}

func forgeAccept(a *actor) []byte {
	var b wire.Builder
	b.U32(1, a.scene)
	_ = b.Str(2, "00000000000000000000000000000001")
	b.Q(3, 0)
	b.Q(5, 0)
	b.Q(7, a.quote)
	b.Q(9, a.quoteRev)
	b.Q(11, a.quoteWallet)
	body, _ := b.Bytes()
	return body
}

func TestGuardQuoteExchange(t *testing.T) {
	n, db := smithFixture(t)
	a := n.act
	n.onPrice(forgeRequest(a, 532, 1, 1))
	if len(n.out) != 3 {
		t.Fatal("want one quote and two lines", len(n.out))
	}
	quote := leapFrame(t, n, wire.MsgQuote)
	kind, _ := u8(quote[11])
	object, _ := qOf(quote, 12)
	revision, _ := qOf(quote, 14)
	total, _ := qOf(quote, 19)
	req, _ := wire.U32(quote[29])
	wallet, _ := qOf(quote, 30)
	result, _ := wire.U32(quote[32])
	bind, _ := u8(quote[33])
	grade, _ := u8(quote[34])
	id, _ := qOf(quote, 7)
	if id <= 0 || req != 41 || kind != 5 || object != 532 || revision != 1 || total != 50000 || wallet != a.walletRev || result != 1076110 || bind != 1 || grade != 6 {
		t.Fatal("guard quote", id, req, kind, object, revision, total, wallet, result, bind, grade)
	}
	for i, c := range []nxstore.GuardCost{{Tpl: 2000011, Qty: 2, Have: 4, Bind: 1}, {Tpl: 2000008, Qty: 8, Have: 16, Bind: 0}} {
		line := leapFrame(t, n, wire.MsgCost)
		q, _ := qOf(line, 7)
		pos, _ := wire.U16(line[9])
		tpl, _ := wire.U32(line[10])
		qty, _ := wire.U32(line[11])
		have, _ := wire.U32(line[12])
		bound, ok := u8(line[13])
		if !ok || q != id || int(pos) != i+1 || int(tpl) != c.Tpl || int(qty) != c.Qty || int(have) != c.Have || int(bound) != c.Bind {
			t.Fatal("cost line", q, pos, tpl, qty, have, bound)
		}
	}
	confirmation := forgeAccept(a)
	n.onConfirm(confirmation)
	if a.coins != 150000 || a.walletRev != wallet+1 || a.settledQuote != id {
		t.Fatal(a.coins, a.walletRev, a.settledQuote)
	}
	self := leapFrame(t, n, wire.MsgSelf)
	paid, _ := qOf(self, 47)
	if paid != id {
		t.Fatal("missing settlement", paid)
	}
	n.onConfirm(confirmation)
	reason, _ := wire.U16(leapFrame(t, n, wire.MsgReject)[3])
	if reason != contract.CodeQuote {
		t.Fatal("duplicate accepted", reason)
	}
	rows, err := db.Holdings(a.cid)
	if err != nil {
		t.Fatal(err)
	}
	items := map[int]int{}
	for _, h := range rows {
		if h.Container == nxstore.BoxBag {
			items[h.Tpl] += h.Qty
		}
	}
	if items[2000011] != 2 || items[2000008] != 8 || items[1076110] != 1 || a.coins != 150000 {
		t.Fatal(items, a.coins)
	}
}

func TestGuardQuoteRequirements(t *testing.T) {
	n, db := smithFixture(t)
	a := n.act
	reject := func(code int) {
		t.Helper()
		got, _ := wire.U16(leapFrame(t, n, wire.MsgReject)[3])
		if int(got) != code || a.coins != 200000 || a.settledQuote != 0 {
			t.Fatal("unexpected result", got, code, a.coins)
		}
	}
	for _, check := range []struct {
		job         int
		mapKey      string
		ui, enabled bool
	}{
		{1, "royalia", true, true}, {90, "royalia", true, false}, {3, "royalia", false, false}, {1, "grassland", true, false},
	} {
		a.job, a.mapKey = check.job, check.mapKey
		n.offered = contract.SupportedCaps
		if !check.ui {
			n.offered &^= contract.BitFieldUI
		}
		f, err := wire.Parse(sceneBody(n, a, 0))
		if err != nil {
			t.Fatal(err)
		}
		v, ok := u8(wire.FieldMap(f)[45])
		if (ok && v&1 != 0) != check.enabled {
			t.Fatal(check, v, ok)
		}
		if !check.enabled {
			n.onPrice(forgeRequest(a, 532, 1, 1))
			if check.mapKey == "grassland" {
				reject(contract.CodeRange)
			} else {
				reject(contract.CodeClosed)
			}
		}
	}
	a.mapKey = "royalia"
	n.onPrice(forgeRequest(a, 532, 0, 1))
	reject(contract.CodeFormat)
	n.onPrice(forgeRequest(a, 532, 1, 2))
	reject(contract.CodeRange)
	n.onPrice(forgeRequest(a, 535, 1, 1))
	reject(contract.CodeClosed)
	n.onPrice(forgeRequest(a, 533, 1, 1))
	if a.quoteGuard == nil {
		t.Fatal("missing plan")
	}
	cmd := forgeAccept(a)
	a.x = 6
	n.onConfirm(cmd)
	reject(contract.CodeRange)
	a.x = 27
	a.quoteUntil = time.Now().UnixMilli()
	n.onConfirm(cmd)
	reject(contract.CodeQuote)
	n.onPrice(forgeRequest(a, 534, 1, 1))
	cmd = forgeAccept(a)
	if _, err := db.GiveBound(a.cid, 2000011, 1); err != nil {
		t.Fatal(err)
	}
	n.onConfirm(cmd)
	reject(contract.CodeRevision)
	n.onPrice(forgeRequest(a, 534, 1, 1))
	n.conn++
	n.onConfirm(forgeAccept(a))
	reject(contract.CodeOwner)
}

func TestGuardPiecesUseExistingArmour(t *testing.T) {
	var gear []nxstore.Holding
	a := &actor{job: 1, sex: 1, level: 110}
	for i, slot := range []int{11, 4, 5} {
		tpl := nxstore.GuardTpl(int64(532 + i))
		if canEquip(tpl, 1, 109, slot) || !canEquip(tpl, 1, 110, slot) {
			t.Fatal("wrong gear slot or level", tpl, slot)
		}
		gear = append(gear, nxstore.Holding{Tpl: tpl, Slot: slot, Container: nxstore.BoxEquip, Dur: 1000, MaxDur: 1000, Grade: nxstore.GuardGrade})
		a.loadEquipment(gear, dataspec.NextRuneRules{})
		if a.gearArmour != 33+51*i {
			t.Fatal("armour", a.gearArmour)
		}
	}
	gear[0].Dur = 0
	a.loadEquipment(gear, dataspec.NextRuneRules{})
	if a.gearArmour != 102 {
		t.Fatal("broken cape", a.gearArmour)
	}
	if fee, ok := repairFee(gear[0]); !ok || fee != 68000 {
		t.Fatal("repair", fee, ok)
	}
}
