package gate

import (
	"encoding/binary"
	"reliquia/server/internal/contract"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
	"slices"
	"testing"
)

func previewMaterial(body []byte, qty int, mode byte) []byte {
	cmd := slices.Clone(body)
	for i := 0; i < len(cmd); i += 2 + int(cmd[i+1]) {
		switch cmd[i] {
		case 12:
			binary.LittleEndian.PutUint32(cmd[i+2:], uint32(qty))
		case 18:
			cmd[i+2] = mode
		}
	}
	return cmd
}

func checkMaterialPreview(t *testing.T, n *nxConn, db *nxstore.DB, body []byte, qty int) {
	t.Helper()
	a := n.act
	before, err := db.Holdings(a.cid)
	if err != nil {
		t.Fatal(err)
	}
	coins, wallet, err := db.Wallet(a.cid)
	if err != nil {
		t.Fatal(err)
	}
	bag, err := db.BagRev(a.cid)
	if err != nil {
		t.Fatal(err)
	}
	mismatch := qty + 1
	if qty == 999 {
		mismatch = 998
	}
	for _, test := range []struct {
		count int
		mode  byte
		code  int
	}{
		{0, 0, contract.CodeFormat}, {1000, 0, contract.CodeFormat}, {1, 1, contract.CodeFormat}, {mismatch, 0, contract.CodeRevision},
	} {
		for len(n.out) > 0 {
			<-n.out
		}
		n.onItem(previewMaterial(body, test.count, test.mode))
		code, _ := wire.U16(leapFrame(t, n, wire.MsgReject)[3])
		if int(code) != test.code {
			t.Fatal("preview", test, code)
		}
	}
	after, err := db.Holdings(a.cid)
	if err != nil || !slices.Equal(after, before) {
		t.Fatal("materials changed", err)
	}
	if c, r, err := db.Wallet(a.cid); err != nil || coins != c || wallet != r {
		t.Fatal("wallet changed", c, r, err)
	}
	if r, err := db.BagRev(a.cid); err != nil || bag != r {
		t.Fatal("bag changed", r, err)
	}
}

func TestHeroGearMaterialPreview(t *testing.T) {
	n, db := heroSmithFixture(t)
	a := n.act
	if _, _, err := db.GrantCoin(a.cid, 1540); err != nil {
		t.Fatal(err)
	}
	for _, tpl := range []int{2000035, 2000035, 2000036, 2000008, 2000008, 2000008, 2000008, 2000001, 2000001, 2000001} {
		if _, err := db.GiveBound(a.cid, tpl, 1); err != nil {
			t.Fatal(err)
		}
	}
	n.loadPurse(a.cid)
	items, err := db.Holdings(a.cid)
	if err != nil {
		t.Fatal(err)
	}
	n.prepareEquipment(items)
	start, ok := a.attack()
	if !ok || a.level != 1 || a.gearArmour != 1 {
		t.Fatal("hero starting gear", start, a.level, a.gearArmour)
	}
	item := func(tpl int) nxstore.Holding {
		t.Helper()
		rows, err := db.Holdings(a.cid)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range rows {
			if h.Tpl == tpl {
				return h
			}
		}
		return nxstore.Holding{}
	}
	cast := func(verb byte, src, dst int, legacy bool) {
		t.Helper()
		h, w := item(src), item(dst)
		if h.IID <= 0 || w.IID <= 0 {
			t.Fatal("fixture", src, dst)
		}
		body := itemTargetRequest(t, a, h, verb, nxstore.BoxEquip, w.Slot, w)
		checkMaterialPreview(t, n, db, body, h.Qty)
		if !legacy {
			body = previewMaterial(body, h.Qty, 0)
		}
		n.onItem(body)
		if item(src).Qty != h.Qty-1 || item(dst).Rev != w.Rev+1 {
			t.Fatal("valid request", h, w, item(src), item(dst))
		}
		n.onItem(body)
		if item(src).Qty != h.Qty-1 || item(dst).Rev != w.Rev+1 {
			t.Fatal("replayed", h, w)
		}
	}
	cast(11, 2000035, 1090001, false)
	cast(11, 2000036, 1090001, false)
	if !a.runes.ordered(2000035) || a.runes.skill != 1 || a.coins != 500 {
		t.Fatal("engrave", a.runes, a.coins)
	}
	cast(14, 2000001, 1090001, false)
	cast(14, 2000001, 1090002, true)
	if power, ok := a.attack(); !ok || power != start+3 || a.gearArmour != 4 || !a.runes.ordered(2000035) {
		t.Fatal("upgrade", power, start, a.gearArmour, a.runes)
	}
	gem, cape := item(2000001), item(1090003)
	n.onItem(itemTargetRequest(t, a, gem, 14, nxstore.BoxEquip, 11, cape))
	if gem != item(2000001) || cape != item(1090003) {
		t.Fatal("cosmetic cape consumed a gem")
	}
	cast(12, 2000008, 1090001, false)
	if a.runes.first != 0 || a.runes.second != 0 || a.coins != 0 || item(1090001).Plus != 1 || item(1090002).Plus != 1 {
		t.Fatal("clear changed upgrades", a.runes, a.coins)
	}
	t.Log("attack", start, a.weaponBonus, "armour", a.gearArmour)
}
