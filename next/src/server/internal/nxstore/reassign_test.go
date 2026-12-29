package nxstore

import (
	"errors"
	"testing"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/progress"
)

func TestReassignLeavesWalletAndPersistedStats(t *testing.T) {
	root := t.TempDir()
	d, aid, _, cid, _, _ := vaultFixture(t, root)
	before, target := progress.Axes{32, 6, 2, 5}, progress.Axes{2, 6, 32, 5}
	if _, err := d.Train(cid, progress.Reward{XP: progress.Total(10)}); err != nil {
		t.Fatal(err)
	}
	if err := d.SaveAxes(cid, 2, progress.Axes{}, before); err != nil {
		t.Fatal(err)
	}
	q, err := d.QuoteReassignment(cid, target)
	if err != nil || q.Have != 0 {
		t.Fatal("unfunded preview", q, err)
	}
	until := time.Now().Add(time.Minute).UnixMilli()
	if _, err = d.CommitReassignment(cid, q, 300, until); !errors.Is(err, ErrUnmet) {
		t.Fatal(err)
	}
	coin, rev, err := d.GrantCoin(cid, DewPrice*3)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err = d.Buy(cid, rev, DewPrice, ReassignDew, 2); !errors.Is(err, ErrRange) {
		t.Fatal(err)
	}
	if _, _, _, err = d.Buy(cid, rev, 1, ReassignDew, 1); !errors.Is(err, ErrRange) {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		coin, rev, _, err = d.Buy(cid, rev, DewPrice, ReassignDew, 1)
		if err != nil {
			t.Fatal(err)
		}
	}
	h := guardItem(t, d, cid, ReassignDew, BindStarter)
	if h.Qty != 2 || coin != DewPrice {
		t.Fatal(h, coin)
	}
	m := VaultMove{From: BoxBag, To: BoxShared, Slot: h.Slot, IID: h.IID, Revision: h.Rev}
	if _, err := d.MoveVault(aid, cid, m); !errors.Is(err, ErrBound) {
		t.Fatal(err)
	}
	m.To = BoxPersonal
	if _, err := d.MoveVault(aid, cid, m); err != nil {
		t.Fatal(err)
	}
	if v, err := d.QuoteReassignment(cid, target); err != nil || v.Have != 0 {
		t.Fatal("counted vaulted dew", err, v)
	}
	vault, err := d.VaultItems(cid)
	if err != nil || len(vault) != 1 {
		t.Fatal(err, vault)
	}
	m.From, m.To, m.Slot, m.Revision = BoxPersonal, BoxBag, vault[0].Slot, vault[0].Rev
	if _, err := d.MoveVault(aid, cid, m); err != nil {
		t.Fatal(err)
	}
	q, err = d.QuoteReassignment(cid, target)
	if err != nil || q.Have != 2 || q.Before != before || q.CharRev != 2 || q.Level != 10 {
		t.Fatal(q, err)
	}
	if _, err = d.CommitReassignment(cid, q, 300, time.Now().UnixMilli()); !errors.Is(err, ErrQuoteExpired) {
		t.Fatal(err)
	}
	stop := errors.New("simulate failed save")
	d.Hook = func() error { return stop }
	_, err = d.CommitReassignment(cid, q, 300, until)
	d.Hook = nil
	if !errors.Is(err, stop) {
		t.Fatal(err)
	}
	if recheck, err := d.QuoteReassignment(cid, target); err != nil || recheck != q {
		t.Fatal("partial write", recheck, err)
	}
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() { _, err := d.CommitReassignment(cid, q, 300, until); results <- err }()
	}
	a, b := <-results, <-results
	if a != nil {
		a, b = b, a
	}
	if a != nil || !errors.Is(b, ErrRevision) {
		t.Fatal("double confirm", a, b)
	}
	if err = d.SaveAxes(cid, q.CharRev, before, progress.Axes{45}); !errors.Is(err, ErrRevision) {
		t.Fatal("stale stat allocation", err)
	}
	if err = d.Close(); err != nil {
		t.Fatal(err)
	}
	d, err = Open(root, "next")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	inv, err := d.Axes(cid)
	if err != nil || inv != target {
		t.Fatal("restored axes", inv, err)
	}
	now, wr, err := d.Wallet(cid)
	if err != nil || now != coin || wr != rev || guardItem(t, d, cid, ReassignDew, 1).Qty != 1 {
		t.Fatal("fee or count", now, wr, err)
	}
	var hp int
	if err := d.sql.QueryRow("SELECT hp FROM roster WHERE cid=?", cid).Scan(&hp); err != nil || hp != 300 {
		t.Fatal("persisted HP", hp, err)
	}
}

func TestReassignStopsOnStackChangeAndPreservesHeroTraining(t *testing.T) {
	d, aid, _, other, _, _ := vaultFixture(t, t.TempDir())
	op := []byte("axis-hero-000001")
	who, err := d.CreatePerson(aid, op, op, Person{Name: "AxisHero", Track: contract.TrackHero, Look: 16, Sex: 2, Job: contract.HeroJob, Level: 1, MapKey: "royalia"}, 1090001, 1)
	if err != nil {
		t.Fatal(err)
	}
	cid := who.CID
	t0, err := d.Train(cid, progress.Reward{XP: progress.Total(12), Practice: true})
	if err != nil || progress.Total(t0.Level)+t0.XP != 2*progress.Total(12) || t0.Job != 2 {
		t.Fatal("initial hero rates", t0, err)
	}
	if err := d.SaveAxes(cid, 2, progress.Axes{}, progress.Axes{55}); err != nil {
		t.Fatal(err)
	}
	guardStock(t, d, cid, ReassignDew, BindStarter, 2)
	target := progress.Axes{0, 0, 55, 0}
	q, err := d.QuoteReassignment(cid, target)
	if err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(time.Minute).UnixMilli()
	if _, err = d.CommitReassignment(other, q, 10, until); !errors.Is(err, ErrOwner) {
		t.Fatal(err)
	}
	if _, err = d.sql.Exec("UPDATE holding SET rev=rev+1 WHERE cid=? AND tpl=?", cid, ReassignDew); err != nil {
		t.Fatal(err)
	}
	if _, err = d.CommitReassignment(cid, q, 10, until); !errors.Is(err, ErrRevision) {
		t.Fatal("changed dew", err)
	}
	q, err = d.QuoteReassignment(cid, target)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = d.CommitReassignment(cid, q, 10, until); err != nil {
		t.Fatal(err)
	}
	after, err := d.Train(cid, progress.Reward{XP: 10, Practice: true})
	if err != nil || progress.Total(after.Level)+after.XP != progress.Total(t0.Level)+t0.XP+20 || after.Job != t0.Job+2 {
		t.Fatal("hero rates changed", after, err)
	}
	for _, tpl := range []int{1090001, 1090002, 1090003} {
		if guardItem(t, d, cid, tpl, 1).Container != BoxEquip {
			t.Fatal("removed preset", tpl)
		}
	}
}
