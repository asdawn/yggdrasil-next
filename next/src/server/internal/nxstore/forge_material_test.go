package nxstore

import (
	"errors"
	"testing"
	"time"
)

func TestSalvageMakesUsablePowder(t *testing.T) {
	db, _, grid, old := mixedBagFixture(t, 1, 1001001)
	for name, cid := range map[string]int64{"grid": grid, "legacy": old} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := db.GrantCoin(cid, 4000); err != nil {
				t.Fatal(err)
			}
			guardStock(t, db, cid, RunePowder, 1, 1)
			if _, err := db.sql.Exec("UPDATE holding SET rune1=2000031 WHERE cid=? AND tpl=?", cid, RunePowder); err != nil {
				t.Fatal(err)
			}
			reserved := guardItem(t, db, cid, RunePowder, 1)
			guardStock(t, db, cid, RunePowder, 0, 1)
			plain := guardItem(t, db, cid, RunePowder, 0)
			guardStock(t, db, cid, RecipeScrap, 0, 3)
			if _, err := db.GiveDrop(cid, 1042001, 1, 2, 0); err != nil {
				t.Fatal(err)
			}
			armour := guardItem(t, db, cid, 1042001, 1)
			for i := 0; i <= 48; i++ {
				_, err := db.GiveDrop(cid, 1061001, 0, 1, 0)
				if errors.Is(err, ErrSpace) {
					break
				}
				if err != nil || i == 48 {
					t.Fatal("fill bag", err)
				}
			}
			q := SalvageQuote{IID: armour.IID, Revision: armour.Rev, Slot: armour.Slot, Bind: 1, Powder: 2}
			if _, err := db.Salvage(cid, q); err != nil {
				t.Fatal(err)
			}
			quote, err := db.QuoteGuard(cid, 511)
			t.Logf("forgeable powder: %d, bound output: %d, quote: %v", quote.Costs[1].Have, quote.Bind, err)
			if err != nil || quote.Costs[1].Have != 3 || quote.Bind != 1 {
				t.Fatal("salvaged powder not usable", err)
			}
			if _, _, _, err := db.ForgeGuard(cid, quote, time.Now().Add(time.Minute).UnixMilli()); err != nil {
				t.Fatal(err)
			}
			if guardItem(t, db, cid, RunePowder, 1) != reserved || guardItem(t, db, cid, RunePowder, 0) != plain ||
				guardItem(t, db, cid, GuardTpl(511), 1).Qty != 1 {
				t.Fatal("changed unrelated stacks or lost product")
			}
		})
	}
}

func TestGemRequiresPlainMaterial(t *testing.T) {
	db, _, grid, old := mixedBagFixture(t, 1, 1001001)
	for name, cid := range map[string]int64{"grid": grid, "legacy": old} {
		t.Run(name, func(t *testing.T) {
			guardStock(t, db, cid, GemLife, 0, 2)
			gem := guardItem(t, db, cid, GemLife, 0)
			sword := guardItem(t, db, cid, 1001001, 1)
			op := GemUpgrade{Source: gem.IID, SourceRev: gem.Rev, Slot: gem.Slot, Target: sword.IID, TargetRev: sword.Rev, TargetSlot: sword.Slot, Box: int64(sword.Container)}
			for _, attr := range []string{"bind=2", "grade=1", "plus=1", "rune2=2000033", "dur=7", "max_dur=1000", "dig_map='grassland'", "qty=1000"} {
				if _, err := db.sql.Exec("UPDATE holding SET "+attr+" WHERE iid=?", gem.IID); err != nil {
					t.Fatal(err)
				}
				if _, err := db.ApplyGem(cid, op); !errors.Is(err, ErrUnmet) {
					t.Fatal("accepted nonstandard source", attr, err)
				}
				if _, err := db.sql.Exec("UPDATE holding SET bind=0,grade=0,plus=0,rune2=0,dur=0,max_dur=0,dig_map='',qty=2 WHERE iid=?", gem.IID); err != nil {
					t.Fatal(err)
				}
			}
			if guardItem(t, db, cid, GemLife, 0) != gem || guardItem(t, db, cid, 1001001, 1) != sword {
				t.Fatal("invalid source changed item")
			}
			if _, err := db.ApplyGem(cid, op); err != nil {
				t.Fatal(err)
			}
			if guardItem(t, db, cid, GemLife, 0).Qty != 1 || guardItem(t, db, cid, 1001001, 1).Plus != 1 {
				t.Fatal("valid gem rejected")
			}
		})
	}
}
