package nxstore

import (
	"errors"
	"testing"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/progress"
)

func TestGuardPatternTowerToHeroGem(t *testing.T) {
	d, aid, _, other, _, _ := vaultFixture(t, t.TempDir())
	op := []byte("patternhero00001")
	who, err := d.CreatePerson(aid, op, op, Person{Name: "Pattern", Track: contract.TrackHero, Look: 16, Sex: 2, Job: contract.HeroJob, Level: 1, MapKey: "royalia"}, 1090001, 1)
	if err != nil {
		t.Fatal(err)
	}
	cid := who.CID
	// One full climb, then eleven continuations. Only clears at 3, 6
	// and 9 give fragments directly. The twelve patterns stay separate.
	for i := range 12 {
		entry, err := d.BeginTower(cid, i != 0)
		if err != nil || i != 0 && entry.Floor != 10 {
			t.Fatal("begin", i, entry, err)
		}
		for ; entry.Floor <= 10; entry.Floor++ {
			clear, err := d.ClearTower(cid, entry)
			if err != nil || clear.Stored || entry.Floor == 10 && clear.Tpl != 2000011 {
				t.Fatal("clear", i, entry, clear, err)
			}
		}
	}
	if guardItem(t, d, cid, 2000011, 1).Qty != 12 || guardItem(t, d, cid, HarmonyShard, 1).Qty != 3 {
		t.Fatal("auto converted")
	}
	if _, err = d.QuoteGuard(cid, 532); !errors.Is(err, ErrUnmet) {
		t.Fatal("hero equipment recipe", err)
	}
	for _, id := range []int64{502, 503} {
		if _, err = d.QuoteGuard(cid, id); !errors.Is(err, ErrUnmet) {
			t.Fatal("reserved recipe enabled", id, err)
		}
	}
	until := time.Now().Add(time.Minute).UnixMilli()
	for i, id := range []int64{504, 504, 504, 501, 501} {
		q, err := d.QuoteGuard(cid, id)
		if err != nil || q.Fee != 0 || q.Bind != 1 || q.Grade != 0 || q.Second != 0 {
			t.Fatal(id, q, err)
		}
		if id == 504 && (q.Tpl != HarmonyShard || q.Costs != ([2]GuardCost{{2000011, 4, 12 - i*4, 1}, {}})) {
			t.Fatal("bound cost", q)
		}
		if _, _, _, err = d.ForgeGuard(other, q, until); !errors.Is(err, ErrOwner) {
			t.Fatal("owner", err)
		}
		if _, _, _, err = d.ForgeGuard(cid, q, 1); !errors.Is(err, ErrQuoteExpired) {
			t.Fatal("expiry", err)
		}
		coin, rev, bag, err := d.ForgeGuard(cid, q, until)
		if err != nil || coin != q.balance || rev != q.WalletRev || bag != q.bagRev+1 {
			t.Fatal("payment", coin, rev, bag, err)
		}
		if _, _, _, err = d.ForgeGuard(cid, q, until); !errors.Is(err, ErrRevision) {
			t.Fatal("replay", err)
		}
	}
	gem := guardItem(t, d, cid, GemHarmony, 1)
	if gem.Qty != 2 || guardItem(t, d, cid, 2000011, 1).Qty != 0 || guardItem(t, d, cid, HarmonyShard, 1).Qty != 0 {
		t.Fatal("gem balance", gem)
	}
	if _, err = d.sql.Exec("UPDATE holding SET plus=9 WHERE cid=? AND tpl=1090001", cid); err != nil {
		t.Fatal(err)
	}
	sword := guardItem(t, d, cid, 1090001, 1)
	if _, err = d.ApplyGem(cid, GemUpgrade{Source: gem.IID, SourceRev: gem.Rev, Slot: gem.Slot, Target: sword.IID, TargetRev: sword.Rev, Box: BoxEquip, TargetSlot: 1}); err != nil {
		t.Fatal(err)
	}
	if guardItem(t, d, cid, 1090001, 1).Plus != 10 || guardItem(t, d, cid, GemHarmony, 1).Qty != 1 {
		t.Fatal("unable to use reward")
	}
	tr, err := d.Train(cid, progress.Reward{XP: 5, Practice: true, SkillNo: 1})
	if err != nil || progress.Total(tr.Level)+tr.XP != 10 || tr.Job != 2 || tr.Skills[0] != 2 {
		t.Fatal("hero training", tr, err)
	}
}

func TestGuardPatternFullPack(t *testing.T) {
	d, _, grid, old := mixedBagFixture(t, 1, 1001001)
	for key, cid := range map[string]int64{"grid": grid, "legacy": old} {
		t.Run(key, func(t *testing.T) {
			guardStock(t, d, cid, 2000011, 0, 9)
			guardStock(t, d, cid, 2000011, 1, 3)
			if _, err := d.QuoteGuard(cid, 504); !errors.Is(err, ErrUnmet) {
				t.Fatal("mixed unbound", err)
			}
			guardStock(t, d, cid, 2000011, 1, 8)
			guardStock(t, d, cid, HarmonyShard, 1, 999)
			unbound := guardItem(t, d, cid, 2000011, 0)
			for i := 0; i <= 48; i++ {
				_, err := d.GiveDrop(cid, 1061001, 0, 1, 0)
				if errors.Is(err, ErrSpace) {
					break
				}
				if err != nil || i == 48 {
					t.Fatal("fill", err)
				}
			}
			if _, err := d.QuoteGuard(cid, 504); !errors.Is(err, ErrSpace) {
				t.Fatal("out of space", err)
			}
			if guardItem(t, d, cid, 2000011, 1).Qty != 8 || guardItem(t, d, cid, HarmonyShard, 1).Qty != 999 {
				t.Fatal("rejected quote consumed items")
			}
			if _, err := d.sql.Exec("UPDATE holding SET qty=998 WHERE cid=? AND tpl=?", cid, HarmonyShard); err != nil {
				t.Fatal(err)
			}
			q, err := d.QuoteGuard(cid, 504)
			if err != nil || q.Costs[0].Have != 8 {
				t.Fatal("stack quote", q, err)
			}
			until := time.Now().Add(time.Minute).UnixMilli()
			stop := errors.New("interrupt")
			d.Hook = func() error { return stop }
			if _, _, _, err = d.ForgeGuard(cid, q, until); !errors.Is(err, stop) {
				t.Fatal(err)
			}
			d.Hook = nil
			if guardItem(t, d, cid, 2000011, 1).Qty != 8 || guardItem(t, d, cid, HarmonyShard, 1).Qty != 998 {
				t.Fatal("rollback")
			}
			for i := range 2 {
				if i != 0 {
					q, err = d.QuoteGuard(cid, 504)
					if err != nil {
						t.Fatal("use final freed slot", err)
					}
				}
				if _, _, _, err = d.ForgeGuard(cid, q, until); err != nil {
					t.Fatal("conversion", i, err)
				}
			}
			rows, err := d.Holdings(cid)
			if err != nil {
				t.Fatal(err)
			}
			have, stacks := 0, 0
			for _, h := range rows {
				if h.Tpl == HarmonyShard && h.Bind == 1 && h.Container == BoxBag {
					have += h.Qty
					stacks++
				}
			}
			if have != 1000 || stacks != 2 || guardItem(t, d, cid, 2000011, 1).Qty != 0 || guardItem(t, d, cid, 2000011, 0) != unbound {
				t.Fatal("incorrect result", have, stacks)
			}
		})
	}
}
