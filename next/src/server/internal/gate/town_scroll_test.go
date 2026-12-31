package gate

import (
	"reliquia/server/internal/contract"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
	"testing"
)

func TestTownMerchantsAndScroll(t *testing.T) {
	_, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	if _, _, err := db.GrantCoin(a.cid, 50000); err != nil {
		t.Fatal(err)
	}
	n.loadPurse(a.cid)
	buy := func(city string, npc uint32, tpl int, qty uint32) {
		t.Helper()
		site := ".potion"
		if npc == smithNPC {
			site = ".smith"
		}
		a.mapKey, a.zoneKey = city, city+".city"
		for _, m := range n.s.pack.Merchants {
			if m.Key == city+site {
				a.x, a.y = m.Path[0], m.Path[1]
			}
		}
		body := potionPriceRequest(a, int64(tpl), qty)
		if npc == smithNPC {
			var b wire.Builder
			b.U32(1, 70)
			b.U32(2, a.scene)
			b.U8(3, 1)
			b.U32(4, npc)
			b.Q(5, int64(tpl))
			b.Q(7, 0)
			b.U32(9, qty)
			b.U32(10, 0)
			b.Q(11, 0)
			b.Q(13, 0)
			body, _ = b.Bytes()
		}
		n.onPrice(body)
		leapFrame(t, n, wire.MsgQuote)
		coins, price := a.coins, a.quoteTotal
		x, y := a.x, a.y
		a.x, a.y = 1, 1
		n.onConfirm(forgeAccept(a))
		code, _ := wire.U16(leapFrame(t, n, wire.MsgReject)[3])
		if code != contract.CodeRange || a.coins != coins {
			t.Fatal(city, "range", code)
		}
		a.x, a.y = x, y
		n.onConfirm(forgeAccept(a))
		leapFrame(t, n, wire.MsgEnd)
		if price <= 0 || a.coins != coins-price {
			t.Fatal(city, "payment", a.coins, price)
		}
	}
	for _, city := range []string{"royalia", "sylvan", "arcana"} {
		buy(city, smithNPC, 1001001, 1)
		buy(city, smithNPC, 1042001, 1)
		buy(city, potNPC, nxstore.TownScroll, 2)
	}
	rows, err := db.Holdings(a.cid)
	if err != nil {
		t.Fatal(err)
	}
	var h nxstore.Holding
	gear := 0
	for _, r := range rows {
		if r.Container != nxstore.BoxBag {
			continue
		}
		if r.Tpl == nxstore.TownScroll {
			h = r
		}
		if r.Tpl == 1001001 || r.Tpl == 1042001 {
			if r.Qty != 1 || r.Dur != 1000 || r.MaxDur != 1000 || r.Grade != 1 {
				t.Fatal("bad equipment", r)
			}
			gear++
		}
	}
	if gear != 6 || h.Qty != 6 {
		t.Fatal("gear and scroll stacks", rows)
	}
	cmd := itemRequest{srcBox: nxstore.BoxBag, srcSlot: uint32(h.Slot), iid: h.IID, revision: h.Rev, qty: uint32(h.Qty)}
	n.useTownScroll(cmd)
	leapFrame(t, n, wire.MsgReject)
	a.mapKey, a.zoneKey, a.x, a.y = "greenmarch", "greenmarch.path", 21, 32
	a.layer = 1
	n.useTownScroll(cmd)
	leapFrame(t, n, wire.MsgReject)
	a.layer = 0
	hp := a.hp
	cmd.dstSlot = 4
	n.useTownScroll(cmd)
	leapFrame(t, n, wire.MsgReject)
	cmd.dstSlot = 0
	n.useTownScroll(cmd)
	leapFrame(t, n, wire.MsgEnd)
	p, err := db.Person(a.cid)
	r, ok := n.holding(h.IID)
	if err != nil || !ok || r.Qty != 5 || a.hp != hp || a.mapKey != "sylvan" || p.MapKey != a.mapKey || p.X != 48 || p.Y != 28 {
		t.Fatal("scroll travel", p, r, err)
	}
	a.mapKey = "grassland"
	n.useTownScroll(cmd)
	leapFrame(t, n, wire.MsgReject)
	if r, ok := n.holding(h.IID); !ok || r.Qty != 5 {
		t.Fatal("replayed scroll", r)
	}
	for i, dest := range []string{"royalia", "sylvan", "arcana"} {
		a.mapKey = "grassland"
		r, _ = n.holding(h.IID)
		cmd.qty, cmd.revision, cmd.dstSlot = uint32(r.Qty), r.Rev, uint32(i+1)
		n.useTownScroll(cmd)
		leapFrame(t, n, wire.MsgEnd)
		p, err = db.Person(a.cid)
		next, ok := n.holding(h.IID)
		if err != nil || !ok || p.MapKey != dest || a.mapKey != dest || next.Qty != r.Qty-1 {
			t.Fatal("select town", p, next, err)
		}
	}
}

func TestHeroLootMatchesSwordSchool(t *testing.T) {
	for _, k := range []int{1, 2, 4, 7, 10, 13, 20, 30, 80} {
		sword := actor{job: 1, level: 12, cid: 17, sex: 2}
		hero := sword
		hero.job = 90
		for i := 0; i < k; i++ {
			sword.recordBeast()
			hero.recordBeast()
		}
		wa, ha := armourDrop(&sword, 12)
		wb, hb := armourDrop(&hero, 12)
		if wa != wb || ha != hb {
			t.Fatal("armour", k)
		}
		w1, w2 := fieldGear(&sword, 12, nil), fieldGear(&hero, 12, nil)
		if len(w1) != len(w2) || len(w1) > 0 && w1[0] != w2[0] {
			t.Fatal("main hand", k)
		}
	}
}
