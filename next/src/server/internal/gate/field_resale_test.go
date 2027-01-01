package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func TestFieldResaleTable(t *testing.T) {
	h := nxstore.Holding{Tpl: 1064067, Container: nxstore.BoxBag, Grade: 2, Qty: 1, Dur: 1000, MaxDur: 1000}
	for _, tc := range []struct{ dur, pay int }{{1000, 1390}, {999, 1389}, {500, 1042}, {1, 695}, {0, 695}} {
		h.Dur = tc.dur
		if pay, ok := fieldResale(h); !ok || pay != tc.pay {
			t.Fatal("cold cloak", tc, pay, ok)
		}
	}
	for _, mutate := range []func(*nxstore.Holding){
		func(h *nxstore.Holding) { h.Dur = -1 }, func(h *nxstore.Holding) { h.Dur = 1001 }, func(h *nxstore.Holding) { h.MaxDur = 0 },
		func(h *nxstore.Holding) { h.MaxDur = 999 }, func(h *nxstore.Holding) { h.Container = nxstore.BoxEquip },
		func(h *nxstore.Holding) { h.Container = nxstore.BoxPersonal }, func(h *nxstore.Holding) { h.Container = nxstore.BoxLocker },
		func(h *nxstore.Holding) { h.Grade = 1 }, func(h *nxstore.Holding) { h.Bind = 1 }, func(h *nxstore.Holding) { h.Qty = 2 },
		func(h *nxstore.Holding) { h.Rune1 = 2000031 }, func(h *nxstore.Holding) { h.Rune2 = 2000031 }, func(h *nxstore.Holding) { h.Plus = 1 },
	} {
		bad := h
		mutate(&bad)
		if _, ok := fieldResale(bad); ok {
			t.Fatal("unexpected offer", bad)
		}
	}
	for _, tpl := range []int{1001001, 1016001, 1022001, 1030001, 1036001, 1046001, 1056001, 1061000, 1062201, 1063080, 1065140, 1071001, 1072001, 1073022, 1074040, 1075135, 1076050, 1076067, 1076110, 1077155, 1078195, 1090001, 1090002, 1090003, 2000008, 2100001} {
		for q := 0; q <= 7; q++ {
			h.Tpl, h.Grade = tpl, q
			if _, ok := fieldResale(h); ok {
				t.Fatal("unsupported", h)
			}
		}
	}
	for _, family := range []int{1011, 1012, 1013, 1014, 1015, 1031, 1032, 1033, 1034, 1035, 1041, 1042, 1043, 1044, 1045, 1051, 1052, 1053, 1054, 1055, 1061, 1062, 1064} {
		for level := 1; level <= 200; level++ {
			h.Tpl, h.Dur = family*1000+level, 1000
			for q := 0; q <= 7; q++ {
				h.Grade = q
				allowed := (q == 1 && family != 1064) || (q == 2 && family >= 1031)
				amount, ok := fieldResale(h)
				if ok != allowed || ok && amount != 50+20*level {
					t.Fatal("eligibility", h, amount, allowed)
				}
			}
		}
	}
	// Bound all 200,000 possible wear/level combinations for each rate.
	for _, family := range []int{1011, 1031} {
		h.Grade = 1
		for lv := 1; lv <= 200; lv++ {
			h.Tpl = family*1000 + lv
			for dur := 0; dur < 1000; dur++ {
				h.Dur = dur
				fee, ok := repairFee(h)
				pay, buy := fieldResale(h)
				if !ok || !buy || int64(50+20*lv-pay) > fee {
					t.Fatal("repair profit", h, fee, pay)
				}
			}
		}
	}
}

func sellPriceRequest(a *actor, id, version int64, qty uint32) []byte {
	var b wire.Builder
	b.U32(1, 81)
	b.U32(2, a.scene)
	b.U8(3, 2)
	b.U32(4, potNPC)
	b.Q(5, id)
	b.Q(7, version)
	b.U32(9, qty)
	b.U32(10, 0)
	b.Q(11, 0)
	b.Q(13, 0)
	body, _ := b.Bytes()
	return body
}

func TestFieldResaleQuote(t *testing.T) {
	s, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.mapKey, a.zoneKey, a.x, a.y = "royalia", "royalia.city", 56, 30
	n.loadPurse(a.cid)
	give := func(tpl, grade, bind int) nxstore.Holding {
		t.Helper()
		if _, err := db.GiveDrop(a.cid, tpl, bind, grade, 0); err != nil {
			t.Fatal(err)
		}
		n.loadPurse(a.cid)
		holds, err := db.Holdings(a.cid)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range holds {
			if h.Container == nxstore.BoxBag && h.Tpl == tpl && h.Bind == bind {
				return h
			}
		}
		t.Fatal("missing", tpl)
		return nxstore.Holding{}
	}
	reject := func(want int) {
		t.Helper()
		code, _ := wire.U16(leapFrame(t, n, wire.MsgReject)[3])
		if int(code) != want {
			t.Fatal("reject", want, code)
		}
	}
	quote := func(h nxstore.Holding, revision, price int64) []byte {
		t.Helper()
		before := a.coins
		n.onPrice(sellPriceRequest(a, h.IID, revision, 1))
		q := leapFrame(t, n, wire.MsgQuote)
		kind, _ := u8(q[11])
		id, _ := qOf(q, 12)
		rev, ok := qOf(q, 14)
		total, _ := qOf(q, 19)
		if kind != 2 || !ok || id != h.IID || rev != revision || total != price || a.quoteItemRev != h.Rev {
			t.Fatal("quote", h, kind, id, rev, total)
		}
		if got, found := n.holding(h.IID); !found || got != h || a.coins != before {
			t.Fatal("inquiry changed state", got)
		}
		return forgeAccept(a)
	}
	sell := func(h nxstore.Holding, revision, price int64) {
		t.Helper()
		before, bag, wallet := a.coins, a.bagRev, a.walletRev
		body := quote(h, revision, price)
		n.onConfirm(body)
		leapFrame(t, n, wire.MsgEnd)
		n.onConfirm(body)
		reject(contract.CodeQuote)
		if _, ok := n.holding(h.IID); ok || a.coins != before+price || a.bagRev != bag+1 || a.walletRev != wallet+1 {
			t.Fatal("settlement", h, a.coins, a.bagRev, a.walletRev)
		}
	}
	cloak := give(1064067, 2, 0)
	n.offered &^= contract.BitTraining
	n.onPrice(sellPriceRequest(a, cloak.IID, cloak.Rev, 1))
	reject(contract.CodeClosed)
	n.offered |= contract.BitTraining
	for _, rev := range []int64{0, cloak.Rev + 1} {
		n.onPrice(sellPriceRequest(a, cloak.IID, rev, 1))
		reject(contract.CodeRevision)
	}
	n.onPrice(sellPriceRequest(a, cloak.IID, cloak.Rev, 2))
	reject(contract.CodeClosed)
	body := quote(cloak, cloak.Rev, 1390)
	a.x = 10
	n.onConfirm(body)
	reject(contract.CodeRange)
	a.x = 56
	if err := db.SetDur(cloak.IID, 500); err != nil {
		t.Fatal(err)
	}
	n.onConfirm(body)
	reject(contract.CodeRevision)
	cloak, _ = n.holding(cloak.IID)
	sell(cloak, cloak.Rev, 1042)
	for _, row := range [][2]int{{1012055, 1}, {1031021, 2}, {1041112, 1}, {1055121, 2}, {1061100, 2}, {1062100, 1}} {
		h := give(row[0], row[1], 0)
		sell(h, h.Rev, int64(50+20*(h.Tpl%1000)))
	}
	// Neither a previous new-style sale nor a missing training bit can
	// change the echoed revision of a classic potion or main hand quote.
	n.offered &^= contract.BitTraining
	sell(give(1003030, 4, 0), 0, 650)
	sell(give(2100002, 0, 0), 0, 100)
	n.offered |= contract.BitTraining
	bound := give(1064050, 2, nxstore.BindStarter)
	n.onPrice(sellPriceRequest(a, bound.IID, bound.Rev, 1))
	reject(contract.CodeBound)
	legacy := give(1076050, 2, 0)
	n.onPrice(sellPriceRequest(a, legacy.IID, legacy.Rev, 1))
	reject(contract.CodeClosed)
	ring := give(1061001, 1, 0)
	before := a.coins
	body = quote(ring, ring.Rev, 70)
	// Simulate an in-flight request from the old connection after the
	// directory switches ownership but before the previous actor detaches.
	out, err := s.dir.Select(n.aid, a.cid, 0, true, 3)
	if err != nil || !out.OK || out.Replaced != n.conn {
		t.Fatal("takeover", out, err)
	}
	n.onConfirm(body)
	reject(contract.CodeOwner)
	if got, ok := n.holding(ring.IID); !ok || got != ring || a.coins != before {
		t.Fatal("stale owner", got, a.coins)
	}
}
