package nxstore

import (
	"errors"
	"testing"
)

func TestBoundGearPersonalVault(t *testing.T) {
	d, aid, other, cid, sibling, stranger := vaultFixture(t, t.TempDir())
	// Exercise the binding path that owners use with high-tower stones.
	for _, item := range []struct{ tpl, grade int }{
		{1001180, 7}, {1023140, 3}, {1035150, 1}, {1042110, 4}, {1053120, 6},
		{1063080, 1},
		{1064050, 2}, {1064067, 2}, {1076050, 1}, {1076055, 2}, {1077160, 2}, {1078175, 3}, {1074040, 0},
	} {
		tpl := item.tpl
		if _, err := d.GiveDrop(cid, tpl, 0, item.grade, 9); err != nil {
			t.Fatal(err)
		}
		if _, err := d.GiveDrop(cid, GemHarmony, BindStarter, 0, 0); err != nil {
			t.Fatal(err)
		}
		h, g := guardItem(t, d, cid, tpl, 0), guardItem(t, d, cid, GemHarmony, BindStarter)
		if _, err := d.ApplyGem(cid, GemUpgrade{Source: g.IID, SourceRev: g.Rev, Slot: g.Slot, Target: h.IID, TargetRev: h.Rev, Box: BoxBag, TargetSlot: h.Slot}); err != nil {
			t.Fatal(tpl, err)
		}
		bound := guardItem(t, d, cid, tpl, BindStarter)
		if bound.IID != h.IID || bound.Plus != 10 || bound.Grade != item.grade {
			t.Fatal("bind", bound)
		}
		deposit := VaultMove{From: BoxBag, To: BoxShared, Slot: bound.Slot, IID: bound.IID, Revision: bound.Rev}
		if _, err := d.MoveVault(aid, cid, deposit); !errors.Is(err, ErrBound) {
			t.Fatal("shared", tpl, err)
		}
		deposit.To = BoxPersonal
		if _, err := d.MoveVault(aid, cid, deposit); err != nil {
			t.Errorf("personal: %d grade %d: %v", tpl, item.grade, err)
			continue
		}
		held, err := d.VaultItems(cid)
		if err != nil || len(held) != 1 {
			t.Fatal(held, err)
		}
		old := held[0]
		back := VaultMove{From: BoxPersonal, To: BoxBag, Slot: old.Slot, IID: old.IID, Revision: old.Rev}
		if _, err := d.MoveVault(aid, sibling, back); !errors.Is(err, ErrOwner) {
			t.Fatal("sibling", err)
		}
		if _, err := d.MoveVault(other, stranger, back); !errors.Is(err, ErrMissing) {
			t.Fatal("other account", err)
		}
		if _, err := d.MoveVault(aid, cid, back); err != nil {
			t.Fatal("withdraw", err)
		}
		if _, err := d.MoveVault(aid, cid, deposit); !errors.Is(err, ErrRevision) {
			t.Fatal("stale", err)
		}
		bound.Rev += 2
		if got := guardItem(t, d, cid, tpl, BindStarter); got != bound {
			t.Fatal("changed gear", bound, got)
		}
	}
}

func TestBoundGearProvenance(t *testing.T) {
	for _, tc := range []struct {
		tpl, grade int
		allow      bool
	}{
		{1001001, 0, false}, {1001001, 1, true}, {1001201, 7, false}, {1022000, 1, false},
		{1006001, 1, true}, {1006001, 2, false}, {1031001, 8, false}, {1036001, 1, false},
		{1011001, 1, false}, {1061001, 6, false}, {1062001, 3, false}, {1063001, 1, false},
		{1064050, 1, false}, {1064050, 2, true}, {1064067, 3, false}, {1064067, 6, false},
		{1071001, 1, false}, {1072001, 1, false}, {1073022, 0, true},
		{1074040, 0, true}, {1074040, 1, true}, {1074040, 2, false}, {1074041, 1, false},
		{1075135, 6, false}, {1076110, 6, true}, {1076111, 6, false}, {1076055, 3, false},
		{1063080, 1, true}, {1063080, 0, false}, {1063080, 2, false}, {1063081, 1, false},
		{2000010, 0, true}, {2000010, 1, false},
		{1077155, 2, true}, {1077155, 6, true}, {1077155, 3, false}, {1077154, 6, false}, {1077156, 6, false},
		{1078195, 3, true}, {1078195, 6, true}, {1078195, 2, false}, {1078194, 6, false}, {1078196, 6, false},
		{1077160, 1, false}, {1078175, 2, false}, {1090001, 1, false}, {1090002, 1, false},
		{1090003, 6, false}, {2200012, 1, false},
	} {
		if got := storable(tc.tpl, BindStarter, tc.grade, false); got != tc.allow {
			t.Errorf("%+v: personal %v", tc, got)
		}
		if storable(tc.tpl, BindStarter, tc.grade, true) {
			t.Errorf("shared bound item %+v", tc)
		}
	}
}
