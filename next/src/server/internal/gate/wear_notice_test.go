package gate

import (
	"strings"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/nxstore"
)

func TestWearNoticeAtActualStrike(t *testing.T) {
	s, db, players := mazeFixture(t)
	n, peer := players[0], players[1]
	a := n.act
	a.x, a.y = 24, 32
	h, err := db.Holdings(a.cid)
	if err != nil || len(h) != 1 || h[0].Container != nxstore.BoxEquip || h[0].Slot != 1 {
		t.Fatal(h, err)
	}
	main := h[0]
	set := func(value int) {
		if err := db.SetDur(main.IID, value); err != nil {
			t.Fatal(err)
		}
		n.loadPurse(a.cid)
		n.writeSnapshot()
		checkPrivateHint(t, n, 0, "耐久", "")
	}
	set(101)
	s.mobs = []night.MobActor{leapMob(a.x+1, a.y)}
	strike := func(want int, text string) {
		t.Helper()
		a.swing, a.busyUntil = night.Swing{}, 0
		hp := s.mobs[0].HP
		sendFieldAction(t, n, 1, 0)
		if hp == s.mobs[0].HP {
			t.Fatal("strike missed", a.mainTemplate, a.hands, a.seq)
		}
		checkPrivateHint(t, n, want, "耐久", text)
	}
	strike(1, "主手耐久")
	strike(0, "")
	set(1)
	before := a.training.Gear
	strike(1, "主手已损坏")
	if a.mainTemplate != 0 || a.training.Gear != before+1 {
		t.Fatal(a.mainTemplate, a.training)
	}
	strike(0, "")
	if a.training.Gear != before+1 {
		t.Fatal("unarmed practice")
	}
	checkPrivateHint(t, peer, 0, "耐久", "")
	set(1000)
	set(101)
	strike(1, "免费修理")
	n.offered &^= contract.BitFieldUI
	set(1)
	strike(0, "")
}

func TestWearNoticeGroupsSameReceipt(t *testing.T) {
	var seen wearReport
	hand := nxstore.Holding{Container: nxstore.BoxEquip, Slot: 1, IID: 11, Tpl: 1001001, Qty: 1, Dur: 101, MaxDur: 1000, Bind: nxstore.BindStarter}
	off := nxstore.Holding{Container: nxstore.BoxEquip, Slot: 2, IID: 12, Tpl: 1011001, Qty: 1, Dur: 101, MaxDur: 1000}
	ring := nxstore.Holding{Container: nxstore.BoxEquip, Slot: 8, IID: 13, Tpl: 1061001, Qty: 1, Dur: 1, MaxDur: 1000, Grade: 1}
	check := func(want string) {
		t.Helper()
		msg := seen.update([]nxstore.Holding{ring, off, hand})
		if want == "" && msg != "" || !strings.Contains(msg, want) || len([]rune(msg)) > 32 {
			t.Fatalf("message %q want %q", msg, want)
		}
	}
	check("")
	hand.Dur, off.Dur = 100, 81
	check("主手和副手")
	check("")
	hand.Dur, off.Dur, ring.Dur = 0, 0, 0
	check("主手等3件")
	check("")
	hand.IID, hand.Dur = 19, 990
	ring.Dur = 1000
	check("")
	hand.IID, hand.Dur = 20, 0
	ring.Dur = 90
	check("左戒")
	hand.Container = nxstore.BoxBag
	ring.Dur = 0
	check("左戒已损坏")
	hand.Container = nxstore.BoxEquip
	check("")
}

func TestWearNoticeForNovenExcludesBagAndProof(t *testing.T) {
	var seen wearReport
	rows := []nxstore.Holding{
		{Container: nxstore.BoxBag, Slot: 1, IID: 12, Tpl: 1001001, Dur: 101, MaxDur: 1000},
		{Container: nxstore.BoxEquip, Slot: 1, IID: 13, Tpl: 1090001, Dur: 101, MaxDur: 1000},
		{Container: nxstore.BoxEquip, Slot: 4, IID: 17, Tpl: 1071001, Dur: 101, MaxDur: 1000},
		{Container: nxstore.BoxEquip, Slot: 11, IID: 19, Tpl: 1090003, Dur: 101, MaxDur: 1000},
		{Container: nxstore.BoxPersonal, Slot: 2, IID: 21, Tpl: 1011001, Dur: 101, MaxDur: 1000},
	}
	seen.update(rows)
	for i := range rows {
		rows[i].Dur = 0
	}
	if got := seen.update(rows); !strings.Contains(got, "主手和披风已损坏") {
		t.Fatal(got)
	}
}

func TestWearNoticePaidWeapon(t *testing.T) {
	var seen wearReport
	rows := []nxstore.Holding{
		{Container: nxstore.BoxEquip, Slot: 1, IID: 13, Tpl: 1001001, Grade: 2, Dur: 67, MaxDur: 667, Bind: nxstore.BindStarter},
		{Container: nxstore.BoxEquip, Slot: 11, IID: 14, Tpl: 1064080, Grade: 2, Dur: 101, MaxDur: 1000},
	}
	seen.update(rows)
	rows[0].Dur = 66
	if got := seen.update(rows); !strings.Contains(got, "主手耐久") || strings.Contains(got, "免费") {
		t.Fatal(got)
	}
	rows[0].Dur, rows[1].Dur = 0, 81
	if got := seen.update(rows); !strings.Contains(got, "主手已损坏") || strings.Contains(got, "免费") || strings.Contains(got, "披风") {
		t.Fatal(got)
	}
	rows[1].Dur = 80
	if got := seen.update(rows); got != "" {
		t.Fatal(got)
	}
}
