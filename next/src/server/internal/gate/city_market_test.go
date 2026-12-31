package gate

import (
	"reflect"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
	"testing"
)

func TestCityMarkets(t *testing.T) {
	_, db, ps := mazeFixture(t)
	n := ps[0]
	a := n.act
	for _, key := range []string{"sylvan", "arcana", "royalia"} {
		if !n.s.walkable(key, 48, 36) {
			t.Fatal("blocked service", key)
		}
	}
	a.mapKey, a.zoneKey, a.x, a.y = "arcana", "arcana.center", 48, 36
	if _, _, err := db.GrantCoin(a.cid, 3000000); err != nil {
		t.Fatal(err)
	}
	n.loadPurse(a.cid)
	n.market(itemRequest{verb: 24})
	for i := 0; i < 3; i++ {
		leapFrame(t, n, marketPage)
	}
	shop := cityStock("arcana", 1, 1)
	for _, o := range shop {
		if o.Book != 0 && bookLevel(o.Book) > 60 {
			t.Fatal(o)
		}
	}
	var r itemRequest
	buy := func(i int) {
		r = itemRequest{verb: 25, q16: a.walletRev, q22: 1, bagRev: a.bagRev, srcSlot: uint32(i), dstSlot: uint32(shop[i].Price)}
		n.market(r)
		leapFrame(t, n, wire.MsgEnd)
	}
	purse := a.coins
	buy(4)
	buy(4)
	buy(4)
	buy(29)
	n.market(r)
	leapFrame(t, n, wire.MsgReject)
	if a.coins != purse-19000 {
		t.Fatal(a.coins)
	}
	items, _ := db.Holdings(a.cid)
	found := false
	for _, h := range items {
		if h.Tpl == 2010001 {
			t.Fatal("not consumed")
		}
		if h.Tpl == 2010002 {
			found = true
		}
	}
	if !found {
		t.Fatal("upgrade not delivered")
	}
	rows := cityStock("royalia", 8, 20)
	if len(rows) != 9 || !reflect.DeepEqual(rows, cityStock("royalia", 8, 120)) || reflect.DeepEqual(rows, cityStock("royalia", 9, 20)) {
		t.Fatal(rows)
	}
	for _, o := range rows[:6] {
		if o.Grade < 5 || o.Grade > 7 {
			t.Fatal(o)
		}
	}
	a.mapKey, a.zoneKey = "sylvan", "sylvan.center"
	a.level = 20
	r = itemRequest{verb: 25, q16: a.walletRev, q22: 1, bagRev: a.bagRev, revision: 20}
	n.market(r)
	leapFrame(t, n, wire.MsgEnd)
	r.bagRev = a.bagRev
	n.market(r)
	leapFrame(t, n, wire.MsgReject)
	items, _ = db.Holdings(a.cid)
	for _, h := range items {
		if h.Container == nxstore.BoxEquip && h.Slot == 1 && (h.Blessing != 20 || gearBoost(h) < 57) {
			t.Fatal("blessing", h)
		}
	}
}
