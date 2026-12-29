package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func TestOpeningRepairPrices(t *testing.T) {
	for lv := 1; lv <= 200; lv++ {
		old := min(68, max(2, 5+lv-max(0, 12-lv)))
		want := old
		switch {
		case lv >= 7 && lv <= 13:
			want = 5
		case lv >= 14 && lv <= 19:
			want = []int{8, 11, 14, 17, 20, 20}[lv-14]
		case lv >= 20 && lv <= 30:
			want = lv
		case lv >= 31 && lv <= 60:
			want = 30
		case lv >= 61 && lv <= 85:
			want = lv - 30 + (lv-60)/2
		}
		if got := repairUnit(lv); got != want || got > old || lv > 1 && got < repairUnit(lv-1) {
			t.Fatal("unit price", lv, got, want)
		}
		for _, base := range []int{1001000, 1011000, 1032000, 1061000} {
			h := nxstore.Holding{Tpl: base + lv, Grade: 2, Plus: 6, Dur: 975, MaxDur: 1000}
			unit := want
			if base == 1011000 {
				unit = (unit + 4) / 5
			}
			if fee, ok := repairFee(h); !ok || fee != int64(25*unit) {
				t.Fatal("repair fee", h, fee, unit, ok)
			}
		}
	}
}

func TestOpeningRepairQuote(t *testing.T) {
	checkRepairQuote(t, 1032013, 5)
}

func TestSnowRepairQuote(t *testing.T) {
	checkRepairQuote(t, 1032047, 30)
	checkRepairQuote(t, 1004058, 30)
	checkRepairQuote(t, 1014058, 6)
	checkRepairQuote(t, 1061078, 57)
}

func checkRepairQuote(t *testing.T, tpl int, unit int64) {
	t.Helper()
	_, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.mapKey, a.zoneKey, a.x, a.y, a.level = "royalia", "royalia.city", 27, 35, 40
	if _, err := db.GiveDrop(a.cid, tpl, 0, 1, 0); err != nil {
		t.Fatal(err)
	}
	rows, err := db.Holdings(a.cid)
	if err != nil {
		t.Fatal(err)
	}
	var id int64
	for _, h := range rows {
		if h.Tpl == tpl {
			id = h.IID
		}
	}
	if err = db.SetDur(id, 975); err != nil {
		t.Fatal(err)
	}
	if _, _, err = db.GrantCoin(a.cid, 25*unit); err != nil {
		t.Fatal(err)
	}
	n.loadPurse(a.cid)
	before, bag, wallet := a.coins, a.bagRev, a.walletRev
	quote := func(want int64) []byte {
		t.Helper()
		h, ok := n.holding(id)
		if !ok {
			t.Fatal("missing armour")
		}
		n.onPrice(mendPeerRequest(a, h))
		total, ok := qOf(leapFrame(t, n, wire.MsgQuote), 19)
		if !ok || total != want || a.coins != before || a.bagRev != bag {
			t.Fatal("quote", total, want, a.coins, a.bagRev)
		}
		return forgeAccept(a)
	}
	old := quote(25 * unit)
	if err = db.SetDur(id, 976); err != nil {
		t.Fatal(err)
	}
	n.onConfirm(old)
	if code, _ := wire.U16(leapFrame(t, n, wire.MsgReject)[3]); code != contract.CodeRevision {
		t.Fatal("stale quote", code)
	}
	body := quote(24 * unit)
	n.onConfirm(body)
	leapFrame(t, n, wire.MsgEnd)
	n.onConfirm(body)
	if code, _ := wire.U16(leapFrame(t, n, wire.MsgReject)[3]); code != contract.CodeQuote {
		t.Fatal("repeat", code)
	}
	if got, ok := n.holding(id); !ok || got.Dur != 1000 || a.coins != before-24*unit || a.walletRev != wallet+1 || a.bagRev != bag+1 {
		t.Fatal("payment", got, a.coins, a.walletRev, a.bagRev)
	}
}
