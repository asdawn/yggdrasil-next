package nxstore

import (
	"errors"
	"testing"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/progress"
)

func TestHarmonyHeroReplayAndEquipment(t *testing.T) {
	d, aid, _, other, _, _ := vaultFixture(t, t.TempDir())
	op := []byte("smithhero0000001")
	who, err := d.CreatePerson(aid, op, op, Person{Name: "Harmony", Track: contract.TrackHero, Look: 16, Sex: 2, Job: contract.HeroJob, Level: 1, MapKey: "royalia"}, 1090001, 1)
	if err != nil {
		t.Fatal(err)
	}
	cid := who.CID
	guardStock(t, d, cid, HarmonyShard, 0, 9)
	guardStock(t, d, cid, HarmonyShard, 1, 2)
	if _, err := d.QuoteGuard(cid, HarmonyRecipe); !errors.Is(err, ErrUnmet) {
		t.Fatal("unbound consumed", err)
	}
	if _, err := d.GiveBound(cid, HarmonyShard, BindStarter); err != nil {
		t.Fatal(err)
	}
	if _, err := d.QuoteGuard(cid, 532); !errors.Is(err, ErrUnmet) {
		t.Fatal("fixed outfit accepted", err)
	}
	q, err := d.QuoteGuard(cid, HarmonyRecipe)
	if err != nil || q.Tpl != GemHarmony || q.Bind != BindStarter || q.Grade != 0 || q.Fee != 0 || q.Costs != ([2]GuardCost{{HarmonyShard, 3, 3, BindStarter}, {}}) {
		t.Fatal("recipe", q, err)
	}
	until := time.Now().Add(time.Minute).UnixMilli()
	if _, _, _, err := d.ForgeGuard(other, q, until); !errors.Is(err, ErrOwner) {
		t.Fatal("wrong owner", err)
	}
	if _, _, _, err := d.ForgeGuard(cid, q, time.Now().UnixMilli()); !errors.Is(err, ErrQuoteExpired) {
		t.Fatal("expired", err)
	}
	outcome := make(chan error, 2)
	for range 2 {
		go func() { _, _, _, err := d.ForgeGuard(cid, q, until); outcome <- err }()
	}
	e1, e2 := <-outcome, <-outcome
	if !((e1 == nil && errors.Is(e2, ErrRevision)) || (e2 == nil && errors.Is(e1, ErrRevision))) {
		t.Fatal("replayed", e1, e2)
	}
	if guardItem(t, d, cid, HarmonyShard, 0).Qty != 9 || guardItem(t, d, cid, HarmonyShard, 1).Qty != 0 {
		t.Fatal("source mismatch")
	}
	gem := guardItem(t, d, cid, GemHarmony, 1)
	if gem.Qty != 1 || gem.Plus != 0 || gem.Grade != 0 {
		t.Fatal("output", gem)
	}
	if _, err = d.sql.Exec("UPDATE holding SET plus=9 WHERE cid=? AND tpl=1090001", cid); err != nil {
		t.Fatal(err)
	}
	sword := guardItem(t, d, cid, 1090001, 1)
	if _, err = d.ApplyGem(cid, GemUpgrade{Source: gem.IID, SourceRev: gem.Rev, Slot: gem.Slot, Target: sword.IID, TargetRev: sword.Rev, Box: BoxEquip, TargetSlot: 1}); err != nil {
		t.Fatal("usable on hero", err)
	}
	got := guardItem(t, d, cid, 1090001, 1)
	if got.Plus != 10 || got.IID != sword.IID || guardItem(t, d, cid, GemHarmony, 1).Qty != 0 {
		t.Fatal("gear", got)
	}
	tr, err := d.Train(cid, progress.Reward{XP: 5, Practice: true, SkillNo: 1})
	if err != nil || progress.Total(tr.Level)+tr.XP != 10 || tr.Job != 2 || tr.Skills[0] != 2 {
		t.Fatal("training", tr, err)
	}
}

func TestHarmonyFullBagAndMetadata(t *testing.T) {
	d, _, _, cid, _, _ := vaultFixture(t, t.TempDir())
	guardStock(t, d, cid, HarmonyShard, 1, 6)
	guardStock(t, d, cid, GemHarmony, 1, 998)
	for i := 2; i < 48; i++ {
		if _, err := d.GiveBound(cid, 1001001, 0); err != nil {
			t.Fatal(err)
		}
	}
	mutate := func(change string) {
		t.Helper()
		if _, err := d.sql.Exec("UPDATE holding SET "+change+" WHERE cid=? AND tpl=?", cid, GemHarmony); err != nil {
			t.Fatal(err)
		}
	}
	for _, bad := range []string{"grade=2", "plus=1", "rune1=2000035", "dig_x=8", "dur=1", "bind=0", "qty=999"} {
		mutate(bad)
		if _, err := d.QuoteGuard(cid, HarmonyRecipe); !errors.Is(err, ErrSpace) {
			t.Fatal("would merge incompatible stack", bad, err)
		}
		mutate("grade=0,plus=0,rune1=0,dig_x=0,dur=0,bind=1,qty=998")
	}
	q, err := d.QuoteGuard(cid, HarmonyRecipe)
	if err != nil {
		t.Fatal("partial compatible stack must work", err)
	}
	stop := errors.New("interrupted")
	until := time.Now().Add(time.Minute).UnixMilli()
	d.Hook = func() error { return stop }
	_, _, _, err = d.ForgeGuard(cid, q, until)
	d.Hook = nil
	if !errors.Is(err, stop) || guardItem(t, d, cid, HarmonyShard, 1).Qty != 6 || guardItem(t, d, cid, GemHarmony, 1).Qty != 998 {
		t.Fatal("failed transaction", err)
	}
	for round := 0; round < 2; round++ {
		q, err = d.QuoteGuard(cid, HarmonyRecipe)
		if err != nil {
			t.Fatal(round, err)
		}
		coin, rev, bag, err := d.ForgeGuard(cid, q, until)
		if err != nil || coin != 0 || rev != q.WalletRev || bag != q.bagRev+1 {
			t.Fatal("free craft", coin, rev, bag, err)
		}
	}
	rows, err := d.Holdings(cid)
	count, stacks := 0, 0
	for _, h := range rows {
		if h.Tpl == GemHarmony {
			count += h.Qty
			stacks++
			if h.Qty > 999 || h.Bind != 1 {
				t.Fatal(h)
			}
		}
	}
	if err != nil || count != 1000 || stacks != 2 || guardItem(t, d, cid, HarmonyShard, 1).Qty != 0 {
		t.Fatal("full bag rollover", count, stacks, err)
	}
}

func TestHarmonyBoundStorageAndStaleQuote(t *testing.T) {
	d, aid, _, cid, alt, _ := vaultFixture(t, t.TempDir())
	move := func(owner int64, h Holding, to int64) error {
		_, err := d.MoveVault(aid, owner, VaultMove{From: int64(h.Container), To: to, Slot: h.Slot, IID: h.IID, Revision: h.Rev})
		return err
	}
	for _, tpl := range []int{HarmonyShard, GemHarmony, 2000008, 2000011} {
		guardStock(t, d, cid, tpl, 1, 3)
		h := guardItem(t, d, cid, tpl, 1)
		if err := move(cid, h, BoxShared); !errors.Is(err, ErrBound) {
			t.Fatal("shared", tpl, err)
		}
		var q GuardQuote
		var err error
		if tpl == HarmonyShard {
			q, err = d.QuoteGuard(cid, HarmonyRecipe)
			if err != nil {
				t.Fatal(err)
			}
		}
		if err := move(cid, h, BoxPersonal); err != nil {
			t.Fatal("personal", tpl, err)
		}
		rows, err := d.VaultItems(cid)
		if err != nil || len(rows) != 1 || rows[0].Bind != 1 || rows[0].Tpl != tpl || rows[0].Qty != 3 {
			t.Fatal("vault metadata", rows, err)
		}
		if err := move(alt, rows[0], BoxBag); err == nil {
			t.Fatal("cross owner", tpl)
		}
		if tpl == HarmonyShard {
			if _, err := d.QuoteGuard(cid, HarmonyRecipe); !errors.Is(err, ErrUnmet) {
				t.Fatal("took stored materials", err)
			}
			if _, _, _, err := d.ForgeGuard(cid, q, time.Now().Add(time.Minute).UnixMilli()); !errors.Is(err, ErrRevision) {
				t.Fatal("stale", err)
			}
		}
		if err := move(cid, rows[0], BoxBag); err != nil {
			t.Fatal("take back", tpl, err)
		}
	}
}

func TestHarmonyStackCompatibilityAndLocker(t *testing.T) {
	d, _, _, cid, _, _ := vaultFixture(t, t.TempDir())
	guardStock(t, d, cid, HarmonyShard, 1, 2)
	tainted := guardItem(t, d, cid, HarmonyShard, 1)
	if _, err := d.sql.Exec("UPDATE holding SET dig_x=5 WHERE iid=?", tainted.IID); err != nil {
		t.Fatal(err)
	}
	for i := 1; i < 48; i++ {
		if _, err := d.GiveBound(cid, 1001001, 0); err != nil {
			t.Fatal(err)
		}
	}
	if _, stored, err := d.PickDrop(cid, FieldDrop{Tpl: HarmonyShard, Bind: 1}); err != nil || !stored {
		t.Fatal("merged with non-plain material", stored, err)
	}
	var iid, rev int64
	var slot int
	if err := d.sql.QueryRow("SELECT iid,slot,rev FROM holding WHERE container=? AND cid=? AND tpl=?", BoxLocker, cid, HarmonyShard).Scan(&iid, &slot, &rev); err != nil {
		t.Fatal(err)
	}
	if _, err := d.QuoteGuard(cid, HarmonyRecipe); !errors.Is(err, ErrUnmet) {
		t.Fatal("locker counted", err)
	}
	if _, err := d.ClaimLocker(cid, slot, iid, rev); !errors.Is(err, ErrSpace) {
		t.Fatal("incompatible stack accepted", err)
	}
	if _, err := d.sql.Exec("UPDATE holding SET dig_x=0 WHERE iid=?", tainted.IID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.sql.Exec("UPDATE holding SET dig_x=1 WHERE iid=?", iid); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ClaimLocker(cid, slot, iid, rev); !errors.Is(err, ErrSpace) {
		t.Fatal("attributed source merged", err)
	}
	if _, err := d.sql.Exec("UPDATE holding SET dig_x=0 WHERE iid=?", iid); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ClaimLocker(cid, slot, iid, rev); err != nil {
		t.Fatal("plain source rejected", err)
	}
	if q, err := d.QuoteGuard(cid, HarmonyRecipe); err != nil || q.Costs[0].Have != 3 {
		t.Fatal("claimed materials", q, err)
	}
}
