package gate

import (
	"encoding/binary"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
	"testing"
)

func TestDirectSaleAtMerchant(t *testing.T) {
	_, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.mapKey, a.zoneKey, a.x, a.y = "royalia", "royalia.city", 48, 28
	if _, err := db.GiveDrop(a.cid, 1061042, 0, 1, 0); err != nil {
		t.Fatal(err)
	}
	n.loadPurse(a.cid)
	rows, err := db.Holdings(a.cid)
	if err != nil {
		t.Fatal(err)
	}
	var item nxstore.Holding
	for _, h := range rows {
		if h.Tpl == 1061042 {
			item = h
		}
	}
	unit := resaleUnit(item)
	if unit <= 0 {
		t.Fatal("no offer", item)
	}
	var body [40]byte
	le := binary.LittleEndian
	le.PutUint32(body[:], uint32(a.scene))
	le.PutUint64(body[4:], uint64(a.walletRev))
	le.PutUint64(body[12:], uint64(unit))
	le.PutUint64(body[20:], uint64(item.IID))
	le.PutUint64(body[28:], uint64(item.Rev))
	le.PutUint32(body[36:], 1)
	before := a.coins
	n.onDirectSale(body[:])
	leapFrame(t, n, wire.MsgReject)
	if a.coins != before {
		t.Fatal("sold away from merchant")
	}
	a.x, a.y = 56, 30
	n.onDirectSale(body[:])
	if a.coins != before+int64(unit) {
		t.Fatal("direct sale", a.coins, before, unit)
	}
	if _, ok := n.holding(item.IID); ok {
		t.Fatal("item still held")
	}
}
