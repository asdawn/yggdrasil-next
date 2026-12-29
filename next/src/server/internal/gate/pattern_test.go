package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func TestGuardPatternAbility(t *testing.T) {
	n, _ := smithFixture(t)
	a := n.act
	for _, tc := range []struct {
		job  int
		key  string
		caps uint32
		ok   bool
	}{
		{1, "royalia", contract.SupportedCaps, true},
		{90, "royalia", contract.BitFieldUI | contract.BitItems, true},
		{2, "royalia", contract.SupportedCaps &^ contract.BitFieldUI, false},
		{1, "royalia", contract.SupportedCaps &^ contract.BitItems, false},
		{1, "grassland", contract.SupportedCaps, false},
	} {
		a.job, a.mapKey, n.offered = tc.job, tc.key, tc.caps
		fields, err := wire.Parse(sceneBody(n, a, 0))
		if err != nil {
			t.Fatal(err)
		}
		mask, _ := u8(wire.FieldMap(fields)[45])
		if (mask&64 != 0) != tc.ok || n.smithRecipeEnabled(a, 504) != tc.ok {
			t.Fatal("pattern ability", tc, mask)
		}
		if !tc.ok {
			n.onPrice(forgeRequest(a, 504, 1, 1))
			leapFrame(t, n, wire.MsgReject)
			if a.quoteGuard != nil {
				t.Fatal("prepared without service", tc)
			}
		}
	}
}

func TestGuardPatternQuote(t *testing.T) {
	n, db := smithFixture(t)
	a := n.act
	wallet := a.walletRev
	check := func(left, fragments int) {
		t.Helper()
		rows, err := db.Holdings(a.cid)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range rows {
			if h.Container != nxstore.BoxBag || h.Bind != nxstore.BindStarter {
				continue
			}
			switch h.Tpl {
			case 2000011:
				left -= h.Qty
			case 2000003:
				fragments -= h.Qty
			}
		}
		if left != 0 || fragments != 0 || a.coins != 200000 || a.walletRev != wallet {
			t.Fatal("unexpected balance", left, fragments, a.coins, a.walletRev)
		}
	}
	quote := func(inStock int) {
		t.Helper()
		n.onPrice(forgeRequest(a, 504, 1, 1))
		if len(n.out) != 2 {
			t.Fatal("quote and one cost required", len(n.out))
		}
		msg := leapFrame(t, n, wire.MsgQuote)
		id, _ := qOf(msg, 7)
		obj, _ := qOf(msg, 12)
		rev, _ := qOf(msg, 14)
		total, hasFee := qOf(msg, 19)
		result, _ := wire.U32(msg[32])
		bind, _ := u8(msg[33])
		grade, hasGrade := u8(msg[34])
		if id <= 0 || obj != 504 || rev != 1 || !hasFee || total != 0 || result != 2000003 || bind != 1 || !hasGrade || grade != 0 {
			t.Fatal("wrong quote", id, obj, rev, total, result, bind, grade)
		}
		cost := leapFrame(t, n, wire.MsgCost)
		linked, _ := qOf(cost, 7)
		pos, _ := wire.U16(cost[9])
		tpl, _ := wire.U32(cost[10])
		need, _ := wire.U32(cost[11])
		have, _ := wire.U32(cost[12])
		bound, _ := u8(cost[13])
		if linked != id || pos != 1 || tpl != 2000011 || need != 4 || have != uint32(inStock) || bound != 1 {
			t.Fatal("cost", linked, pos, tpl, need, have, bound)
		}
	}
	reject := func(code int) {
		t.Helper()
		n.onConfirm(forgeAccept(a))
		if got, _ := wire.U16(leapFrame(t, n, wire.MsgReject)[3]); int(got) != code {
			t.Fatal("reject", got, code)
		}
	}
	quote(4)
	check(4, 0)
	a.x = 6
	reject(contract.CodeRange)
	a.x = 27
	n.offered &^= contract.BitFieldUI
	reject(contract.CodeClosed)
	n.offered |= contract.BitFieldUI
	if _, err := db.GiveBound(a.cid, 2000011, 1); err != nil {
		t.Fatal(err)
	}
	reject(contract.CodeRevision)
	check(5, 0)
	quote(5)
	n.onConfirm(forgeAccept(a))
	if got, _ := qOf(leapFrame(t, n, wire.MsgSelf), 47); got != a.quote {
		t.Fatal("payment receipt", got, a.quote)
	}
	reject(contract.CodeQuote)
	check(1, 1)
}
