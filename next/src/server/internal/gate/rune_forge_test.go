package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func TestRuneForgeGalleryToSmith(t *testing.T) {
	n, db := smithFixture(t)
	a := n.act
	reject := func(recipe int64, want int) {
		t.Helper()
		n.onPrice(forgeRequest(a, recipe, 1, 1))
		if len(n.out) != 1 {
			t.Fatal("unexpected partial quote", recipe, len(n.out))
		}
		code, _ := wire.U16(leapFrame(t, n, wire.MsgReject)[3])
		if int(code) != want {
			t.Fatal("rejection", recipe, code, want)
		}
	}
	reject(511, contract.CodeUnmet)
	reject(523, contract.CodeUnmet)
	reject(524, contract.CodeClosed)
	n.offered &^= contract.BitFieldUI
	reject(511, contract.CodeClosed)
	n.offered = contract.SupportedCaps
	a.zoneKey, a.level = "cave.gallery", 36
	// Run the same XP and region gates as a field kill. The elite drops
	// unbound scraps, and neither ordinary nor grey enemies can supply them.
	collect := func(level int, elite bool) int {
		t.Helper()
		count := 0
		for tick := 1; tick <= 500 && count < 3; tick++ {
			_, loot := fieldRewards(a, level, elite, 137, tick)
			for _, it := range loot {
				if it.Tpl != nxstore.RecipeScrap {
					continue
				}
				if it.Bind != 0 || it.Grade != 0 || it.Plus != 0 {
					t.Fatal("unexpected scrap", it)
				}
				if _, err := db.GiveBound(a.cid, it.Tpl, it.Bind); err != nil {
					t.Fatal(err)
				}
				count++
			}
		}
		return count
	}
	if collect(36, false) != 0 || collect(36, true) != 3 {
		t.Fatal("wrong gallery source")
	}
	a.level = 76
	if collect(36, true) != 0 {
		t.Fatal("grey mob dropped a recipe scrap")
	}
	a.zoneKey = "royalia.city"
	if _, err := db.GiveBound(a.cid, nxstore.RunePowder, 1); err != nil {
		t.Fatal(err)
	}
	n.loadPurse(a.cid)
	accept := func(recipe, fee int64, first, second uint32, costs [2]nxstore.GuardCost) {
		t.Helper()
		n.onPrice(forgeRequest(a, recipe, 1, 1))
		q := leapFrame(t, n, wire.MsgQuote)
		id, _ := qOf(q, 7)
		obj, _ := qOf(q, 12)
		total, _ := qOf(q, 19)
		tpl, _ := wire.U32(q[32])
		bind, _ := u8(q[33])
		grade, ok := u8(q[34])
		other, pair := wire.U32(q[35])
		if obj != recipe || id <= 0 || total != fee || tpl != first || !ok || grade != 0 || bind != 1 || pair != (second != 0) || other != second {
			t.Fatal("quote", obj, id, total, tpl, grade, bind, other, pair)
		}
		for i, want := range costs {
			line := leapFrame(t, n, wire.MsgCost)
			ref, _ := qOf(line, 7)
			pos, _ := wire.U16(line[9])
			item, _ := wire.U32(line[10])
			qty, _ := wire.U32(line[11])
			have, _ := wire.U32(line[12])
			b, ok := u8(line[13])
			if ref != id || int(pos) != i+1 || !ok || int(item) != want.Tpl || int(qty) != want.Qty || int(have) != want.Have || int(b) != want.Bind {
				t.Fatal("cost", ref, pos, item, qty, have, b, want)
			}
		}
		cmd := forgeAccept(a)
		n.onConfirm(cmd)
		done, _ := qOf(leapFrame(t, n, wire.MsgSelf), 47)
		if done != id {
			t.Fatal("settlement", done, id)
		}
		n.onConfirm(cmd)
		code, _ := wire.U16(leapFrame(t, n, wire.MsgReject)[3])
		if code != contract.CodeQuote {
			t.Fatal("replay", code)
		}
	}
	accept(512, 2000, 2000022, 0, [2]nxstore.GuardCost{
		{Tpl: 2000009, Qty: 3, Have: 3}, {Tpl: 2000008, Qty: 2, Have: 17, Bind: 1},
	})
	accept(522, 3000, 2000033, 2000034, [2]nxstore.GuardCost{
		{Tpl: 2000022, Qty: 1, Have: 1, Bind: 1}, {Tpl: 2000008, Qty: 2, Have: 15},
	})
	rows, err := db.Holdings(a.cid)
	if err != nil {
		t.Fatal(err)
	}
	have := map[[2]int]int{}
	for _, h := range rows {
		if h.Container == nxstore.BoxBag {
			have[[2]int{h.Tpl, h.Bind}] += h.Qty
		}
	}
	if a.coins != 195000 || have[[2]int{2000008, 0}] != 13 || have[[2]int{2000033, 1}] != 1 || have[[2]int{2000034, 1}] != 1 || have[[2]int{2000022, 1}] != 0 || have[[2]int{2000009, 0}] != 0 {
		t.Fatal("wallet or bag", a.coins, have)
	}
}
