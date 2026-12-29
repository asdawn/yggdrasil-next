package nxstore

import (
	"errors"
	"testing"
	"time"

	"reliquia/server/internal/contract"
)

func TestForestFeatherForgeAndBind(t *testing.T) {
	d, aid, grid, legacy := mixedBagFixture(t, 1, 1001001)
	for _, cid := range []int64{grid, legacy} {
		guardStock(t, d, cid, ForestFeather, 0, 3)
		guardStock(t, d, cid, RunePowder, 0, 4)
		if _, err := d.QuoteGuard(cid, 531); !errors.Is(err, ErrBalance) {
			t.Fatal("free craft", err)
		}
		if _, _, err := d.GrantCoin(cid, 10000); err != nil {
			t.Fatal(err)
		}
		q, err := d.QuoteGuard(cid, 531)
		if err != nil || q.Costs != ([2]GuardCost{{2000010, 3, 3, 0}, {2000008, 4, 4, 0}}) || q.Fee != 10000 || q.Tpl != 1063080 || q.Grade != 1 || q.Bind != 0 {
			t.Fatal(q, err)
		}
		until := time.Now().Add(time.Minute).UnixMilli()
		stop := errors.New("stop before commit")
		d.Hook = func() error { return stop }
		if _, _, _, err = d.ForgeGuard(cid, q, until); !errors.Is(err, stop) {
			t.Fatal("rollback", err)
		}
		d.Hook = nil
		if now, err := d.QuoteGuard(cid, 531); err != nil || q != now {
			t.Fatal("changed inputs", now, err)
		}
		coin, rev, bag, err := d.ForgeGuard(cid, q, until)
		if err != nil || coin != 0 || rev != q.WalletRev+1 || bag != q.bagRev+1 {
			t.Fatal(coin, rev, bag, err)
		}
		if _, _, _, err = d.ForgeGuard(cid, q, until); !errors.Is(err, ErrRevision) {
			t.Fatal("duplicate", err)
		}
		item := guardItem(t, d, cid, FeatherCloak, 0)
		if item.IID == 0 || item.Grade != 1 || item.Slot != 0 || item.Dur != 1000 || item.MaxDur != 1000 || item.Plus != 0 || item.Qty != 1 {
			t.Fatal(item)
		}
		toVault := VaultMove{From: BoxBag, To: BoxShared, Slot: item.Slot, IID: item.IID, Revision: item.Rev}
		if _, err := d.MoveVault(aid, cid, toVault); err != nil {
			t.Fatal("shared", err)
		}
		held, err := d.VaultItems(cid)
		if err != nil || len(held) != 1 || held[0].IID != item.IID {
			t.Fatal("unbound deposit", held, err)
		}
		if _, err := d.MoveVault(aid, cid, VaultMove{From: BoxShared, To: BoxBag, Slot: held[0].Slot, IID: item.IID, Revision: held[0].Rev}); err != nil {
			t.Fatal(err)
		}
		item = guardItem(t, d, cid, FeatherCloak, 0)
		if _, err := d.MoveItem(cid, satchelMove(t, d, cid, item, 2, BoxEquip, 11)); err != nil {
			t.Fatal("wear", err)
		}
		bound := guardItem(t, d, cid, FeatherCloak, BindStarter)
		if bound.IID != item.IID || bound.Container != BoxEquip || bound.Slot != 11 {
			t.Fatal("wear binding", bound)
		}
	}
}

func TestForestFeatherBoundPriorityAndSpace(t *testing.T) {
	d, _, cid, _ := mixedBagFixture(t, 3, 1002001)
	guardStock(t, d, cid, ForestFeather, 0, 4)
	guardStock(t, d, cid, ForestFeather, BindStarter, 1)
	guardStock(t, d, cid, RunePowder, 0, 4)
	if _, _, err := d.GrantCoin(cid, 10000); err != nil {
		t.Fatal(err)
	}
	for i := range 8 {
		if _, err := d.GiveDrop(cid, 1061001+i, 0, 1, 0); err != nil {
			t.Fatal(err)
		}
		ring := guardItem(t, d, cid, 1061001+i, 0)
		if _, err := d.MoveItem(cid, satchelMove(t, d, cid, ring, 1, BoxBag, 16+i)); err != nil {
			t.Fatal(err)
		}
	}
	unchanged := checkUnchanged(t, d, cid)
	if _, err := d.QuoteGuard(cid, 531); !errors.Is(err, ErrSpace) {
		t.Fatal("fragmented space", err)
	}
	unchanged()
	if _, err := d.MoveItem(cid, tidyRequest(t, d, cid)); err != nil {
		t.Fatal(err)
	}
	q, err := d.QuoteGuard(cid, 531)
	if err != nil || q.Bind != BindStarter || q.Costs[0].Bind != BindStarter {
		t.Fatal(q, err)
	}
	if _, _, _, err = d.ForgeGuard(cid, q, time.Now().Add(time.Minute).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if guardItem(t, d, cid, ForestFeather, 0).Qty != 2 || guardItem(t, d, cid, ForestFeather, BindStarter).Qty != 0 || guardItem(t, d, cid, RunePowder, 0).Qty != 0 || guardItem(t, d, cid, FeatherCloak, BindStarter).Grade != 1 {
		t.Fatal("bound stack priority")
	}
}

func TestForestFeatherFullLegacyBag(t *testing.T) {
	d, aid, _, cid, _, _ := vaultFixture(t, t.TempDir())
	guardStock(t, d, cid, ForestFeather, 0, 4)
	guardStock(t, d, cid, RunePowder, 0, 5)
	if _, _, err := d.GrantCoin(cid, 10000); err != nil {
		t.Fatal(err)
	}
	for i := 2; i < 48; i++ {
		if _, err := d.GiveDrop(cid, 1061000+i, 0, 1, 0); err != nil {
			t.Fatal(i, err)
		}
	}
	unchanged := checkUnchanged(t, d, cid)
	if _, err := d.QuoteGuard(cid, 531); !errors.Is(err, ErrSpace) {
		t.Fatal("full legacy bag", err)
	}
	unchanged()
	h := guardItem(t, d, cid, ForestFeather, 0)
	if _, err := d.MoveVault(aid, cid, VaultMove{From: BoxBag, To: BoxShared, Slot: h.Slot, IID: h.IID, Revision: h.Rev}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.QuoteGuard(cid, 531); !errors.Is(err, ErrUnmet) {
		t.Fatal("consumed from shared vault", err)
	}
	guardStock(t, d, cid, ForestFeather, BindStarter, 3)
	q, err := d.QuoteGuard(cid, 531)
	if err != nil || q.Bind != BindStarter || q.Costs[0].Have != 3 {
		t.Fatal("wrong inputs", q, err)
	}
	if _, _, _, err := d.ForgeGuard(cid, q, time.Now().Add(time.Minute).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if r := guardItem(t, d, cid, FeatherCloak, BindStarter); r.IID == 0 || r.Slot != h.Slot {
		t.Fatal("released slot not used", r)
	}
	if rows, err := d.VaultItems(cid); err != nil || len(rows) != 1 || rows[0].Tpl != ForestFeather || rows[0].Qty != 4 || rows[0].Container != BoxShared {
		t.Fatal("shared stock", rows, err)
	}
}

func TestForestFeatherFixedOutfit(t *testing.T) {
	d, aid, _, _, _, _ := vaultFixture(t, t.TempDir())
	op := []byte("featherhero00001")
	who, err := d.CreatePerson(aid, op, op, Person{Name: "Feather", Track: contract.TrackHero, Look: 16, Sex: 2, Job: contract.HeroJob, Level: 180, MapKey: "royalia"}, 1090001, 1)
	if err != nil {
		t.Fatal(err)
	}
	cid := who.CID
	guardStock(t, d, cid, ForestFeather, 0, 3)
	guardStock(t, d, cid, RunePowder, 0, 4)
	if _, _, err := d.GrantCoin(cid, 10000); err != nil {
		t.Fatal(err)
	}
	if _, err := d.QuoteGuard(cid, 531); !errors.Is(err, ErrUnmet) {
		t.Fatal("fixed outfit quote", err)
	}
	if _, err := d.GiveDrop(cid, FeatherCloak, 0, 1, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := d.MoveItem(cid, satchelMove(t, d, cid, guardItem(t, d, cid, FeatherCloak, 0), 2, BoxEquip, 11)); !errors.Is(err, ErrBound) {
		t.Fatal("fixed outfit changed", err)
	}
}
