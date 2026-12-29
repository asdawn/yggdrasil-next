package nxstore

import (
	"errors"
	"testing"
)

func TestVaultFitsAcrossStacks(t *testing.T) {
	const hp = 2100001
	for _, tc := range []struct {
		name      string
		to, slots int
	}{
		{"grid", BoxBag, 40},
		{"legacy", BoxBag, 48},
		{"personal", BoxPersonal, 48},
		{"shared", BoxShared, 48},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, aid, cid, sibling := mixedBagFixture(t, 1, 1001001)
			if tc.name == "legacy" {
				cid, sibling = sibling, cid
			}
			buy := func(owner int64, qty int) Holding {
				t.Helper()
				cost := int64(qty * 100)
				_, rev, err := d.GrantCoin(owner, cost)
				if err != nil {
					t.Fatal(err)
				}
				if _, _, _, err = d.Buy(owner, rev, cost, hp, qty); err != nil {
					t.Fatal(err)
				}
				return guardItem(t, d, owner, hp, 0)
			}
			find := func(iid int64) Holding {
				t.Helper()
				rows, err := d.items("iid=?", iid)
				if err != nil || len(rows) != 1 {
					t.Fatal(iid, rows, err)
				}
				return rows[0]
			}
			move := func(h Holding, to int) Holding {
				t.Helper()
				if _, err := d.MoveVault(aid, h.CID, VaultMove{int64(h.Container), int64(to), h.Slot, h.IID, h.Rev}); err != nil {
					t.Fatal(err)
				}
				return find(h.IID)
			}
			// Generate split stacks through purchases and ordinary transfers.
			var first, second, src Holding
			if tc.to == BoxBag {
				src = move(buy(cid, 7), BoxPersonal)
				spare := move(buy(cid, 96), BoxShared)
				first = buy(cid, 95)
				second = move(spare, BoxBag)
				fillRings(t, d, cid, tc.slots-2)
			} else {
				owner := cid
				if tc.to == BoxShared {
					owner = sibling
				}
				first = move(buy(owner, 95), tc.to)
				second = move(buy(cid, 96), tc.to)
				for range tc.slots - 2 {
					fillRings(t, d, cid, 1)
					move(guardItem(t, d, cid, 1061001, 0), tc.to)
				}
				src = buy(cid, 8)
			}
			if first.Qty != 95 || second.Qty != 96 || first.Slot != 0 || second.Slot != 1 {
				t.Fatal(first, second)
			}
			op := VaultMove{int64(src.Container), int64(tc.to), src.Slot, src.IID, src.Rev}
			reject := func(want error) {
				t.Helper()
				defer checkUnchanged(t, d, cid)()
				defer checkUnchanged(t, d, sibling)()
				if _, err := d.MoveVault(aid, cid, op); !errors.Is(err, want) {
					t.Fatal("expected", want, "got", err)
				}
			}
			if tc.to != BoxBag {
				reject(ErrSpace)
				if _, err := d.Consume(cid, src.IID, src.Rev); err != nil {
					t.Fatal(err)
				}
				reject(ErrRevision)
				op.Revision++
			}
			for _, field := range []string{"grade", "bind", "dig_x"} {
				for _, v := range []int{1, 0} {
					if _, err := d.sql.Exec("UPDATE holding SET "+field+"=? WHERE iid=?", v, second.IID); err != nil {
						t.Fatal(err)
					}
					if v == 1 {
						reject(ErrSpace)
					}
				}
			}
			fail := errors.New("failed commit")
			d.Hook = func() error { return fail }
			reject(fail)
			d.Hook = nil
			rev, err := d.BagRev(cid)
			if err != nil {
				t.Fatal(err)
			}
			if next, err := d.MoveVault(aid, cid, op); err != nil || next != rev+1 {
				t.Fatal(next, rev, err)
			}
			reject(ErrMissing)
			for _, want := range []Holding{first, second} {
				want.Rev++
				want.Qty = shopStack
				if got := find(want.IID); got != want {
					t.Fatal("wrong destination", got, want)
				}
			}
			t.Log("95 + 96 + 7 -> 99 + 99", tc.slots, "slots, source consumed once")
		})
	}
}

func TestVaultMaterialOrder(t *testing.T) {
	d, aid, _, cid, _, _ := vaultFixture(t, t.TempDir())
	const powder = RunePowder
	transfer := func(h Holding, to int) {
		t.Helper()
		if _, err := d.MoveVault(aid, cid, VaultMove{int64(h.Container), int64(to), h.Slot, h.IID, h.Rev}); err != nil {
			t.Fatal(err)
		}
	}
	stock := func(qty int) Holding {
		t.Helper()
		if _, err := d.GiveBound(cid, powder, BindStarter); err != nil {
			t.Fatal(err)
		}
		h := guardItem(t, d, cid, powder, BindStarter)
		if _, err := d.sql.Exec("UPDATE holding SET qty=? WHERE iid=?", qty, h.IID); err != nil {
			t.Fatal(err)
		}
		h.Qty = qty
		return h
	}
	check := func(expected ...int) []Holding {
		t.Helper()
		rows, err := d.items("cid=? AND tpl=? AND container=?", cid, powder, BoxPersonal)
		if err != nil || len(rows) != len(expected) {
			t.Fatal(rows, err)
		}
		for i, h := range rows {
			if h.Slot != i || h.Qty != expected[i] || h.Bind != BindStarter {
				t.Fatal(expected, rows)
			}
		}
		return rows
	}
	for _, qty := range []int{995, 996, 992, 7} {
		transfer(stock(qty), BoxPersonal)
	}
	// The later single fit takes precedence over two earlier stacks.
	check(995, 996, 999)
	source := stock(6)
	transfer(source, BoxPersonal)
	free := check(995, 996, 999, 6)[3]
	if free.IID != source.IID {
		t.Fatal("free slot did not preserve source", free)
	}
	transfer(free, BoxBag)
	for range VaultSlots - 3 {
		fillRings(t, d, cid, 1)
		transfer(guardItem(t, d, cid, 1061001, 0), BoxPersonal)
	}
	transfer(guardItem(t, d, cid, powder, BindStarter), BoxPersonal)
	check(999, 998, 999)
}
