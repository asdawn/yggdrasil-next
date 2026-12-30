package gate

import (
	"testing"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func axesFixture(t *testing.T, before progress.Axes) (*nxConn, *nxstore.DB) {
	t.Helper()
	_, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.x, a.y, a.mapKey, a.zoneKey = mentorX, mentorY, "royalia", "royalia.city"
	tr, err := db.Train(a.cid, progress.Reward{XP: progress.Total(22)})
	if err != nil {
		t.Fatal(err)
	}
	a.setTraining(tr)
	a.charRev = 2
	if err := db.SaveAxes(a.cid, a.charRev, progress.Axes{}, before); err != nil {
		t.Fatal(err)
	}
	a.invested = before
	if _, _, err := db.GrantCoin(a.cid, nxstore.DewPrice*2); err != nil {
		t.Fatal(err)
	}
	n.loadPurse(a.cid)
	holds, err := db.Holdings(a.cid)
	if err != nil {
		t.Fatal(err)
	}
	n.prepareEquipment(holds)
	a.hp, a.mp = a.maxHP, a.maxMP
	return n, db
}

func statRequest(a *actor, mode byte, points progress.Axes) []byte {
	var b wire.Builder
	b.U32(1, a.scene)
	_ = b.Str(2, "00000000000000000000000000000123")
	b.Q(3, a.charRev)
	b.U8(5, mode)
	for i, v := range points {
		b.U16(byte(6+i), uint16(v))
	}
	if mode == 4 {
		b.Q(10, a.quote)
		b.Q(12, a.quoteRev)
	} else {
		b.Q(10, 0)
		b.Q(12, 0)
	}
	body, _ := b.Bytes()
	return body
}

func dewPriceRequest(a *actor, qty uint32) []byte {
	return potionPriceRequest(a, 2000050, qty)
}

func potionPriceRequest(a *actor, tpl int64, qty uint32) []byte {
	var b wire.Builder
	b.U32(1, 70)
	b.U32(2, a.scene)
	b.U8(3, 1)
	b.U32(4, potNPC)
	b.Q(5, tpl)
	b.Q(7, 0)
	b.U32(9, qty)
	b.U32(10, 0)
	b.Q(11, 0)
	b.Q(13, 0)
	body, _ := b.Bytes()
	return body
}

func TestReassignShopAndMentor(t *testing.T) {
	before, target := progress.Axes{398, 299, 199, 99}, progress.Axes{398, 299, 99, 199}
	n, db := axesFixture(t, before)
	a := n.act
	n.onStats(statRequest(a, 3, target))
	quote := leapFrame(t, n, wire.MsgQuote)
	have, ok := wire.U16(quote[50])
	if !ok || have != 0 || a.invested != before {
		t.Fatal("preview without dew")
	}
	n.onStats(statRequest(a, 4, target))
	reason, _ := wire.U16(leapFrame(t, n, wire.MsgReject)[3])
	if reason != contract.CodeUnmet {
		t.Fatal("deferred cost", reason)
	}
	a.x, a.y = 56, 30
	n.onPrice(dewPriceRequest(a, 2))
	reason, _ = wire.U16(leapFrame(t, n, wire.MsgReject)[3])
	if reason != contract.CodeRange {
		t.Fatal("single purchase", reason)
	}
	n.onPrice(dewPriceRequest(a, 1))
	purchase := leapFrame(t, n, wire.MsgQuote)
	price, _ := qOf(purchase, 19)
	if price != 50000 || purchase[32].Val != nil || a.quoteAxes != nil {
		t.Fatal("old preview leaked", price)
	}
	n.conn++
	n.onConfirm(forgeAccept(a))
	reason, _ = wire.U16(leapFrame(t, n, wire.MsgReject)[3])
	if reason != contract.CodeOwner || a.coins != 100000 {
		t.Fatal("superseded buyer", reason, a.coins)
	}
	n.conn--
	n.onConfirm(forgeAccept(a))
	leapFrame(t, n, wire.MsgEnd)
	if a.coins != 50000 {
		t.Fatal("purchase", a.coins)
	}
	wallet, mp, oldHP := a.walletRev, a.mp, a.hp
	a.x, a.y = mentorX+2, mentorY-2
	n.onStats(statRequest(a, 3, target))
	quote = leapFrame(t, n, wire.MsgQuote)
	kind, _ := u8(quote[11])
	cost, _ := qOf(quote, 19)
	tpl, _ := qOf(quote, 12)
	have, _ = wire.U16(quote[50])
	remove, ok := u8(quote[49])
	if kind != 11 || cost != 0 || tpl != 2000050 || have != 1 || !ok || remove != 0 || a.invested != before || a.hp != oldHP {
		t.Fatal("invalid preview", kind, cost, tpl, have, remove)
	}
	for i, want := range []int{398, 299, 99, 199, 42, 32, 10, 21, 356, 267, 89, 178, 0} {
		v, ok := wire.U16(quote[byte(32+i)])
		if !ok || int(v) != want {
			t.Fatal("historical value, effective, pending or unused", i, v, ok)
		}
	}
	n.onConfirm(forgeAccept(a))
	reason, _ = wire.U16(leapFrame(t, n, wire.MsgReject)[3])
	if reason != contract.CodeClosed || a.invested != before {
		t.Fatal("shop consumed allocation", reason)
	}
	cmd := statRequest(a, 4, target)
	n.onStats(cmd)
	self := leapFrame(t, n, wire.MsgSelf)
	done, _ := qOf(self, 47)
	if done != a.quote || a.charRev != 3 || a.coins != 50000 || a.walletRev != wallet || a.hp != a.maxHP || a.hp >= oldHP || a.mp != mp || a.maxMP <= mp {
		t.Fatal("commit", done, a.coins, a.hp, oldHP, a.mp, mp, a.charRev)
	}
	atk, _ := a.attack()
	for i, want := range []int{a.maxHP, a.maxMP, atk, a.arm} {
		v, ok := wire.U32(quote[byte(45+i)])
		if !ok || int(v) != want {
			t.Fatal("attribute preview diverged", i, v, want)
		}
	}
	for i := 0; i < 4; i++ {
		fields := leapFrame(t, n, wire.MsgAxes)
		hist, _ := wire.U32(fields[10])
		if int(hist) != target[i] {
			t.Fatal("missing committed axes", i, hist)
		}
	}
	n.onStats(cmd)
	reason, _ = wire.U16(leapFrame(t, n, wire.MsgReject)[3])
	if reason != contract.CodeQuote {
		t.Fatal("replay", reason)
	}
	points, err := db.Axes(a.cid)
	if err != nil || points != target {
		t.Fatal(points, err)
	}
}

func TestReassignDeclinesAndOldClient(t *testing.T) {
	before, target := progress.Axes{40, 20, 30, 0}, progress.Axes{30, 20, 40, 0}
	n, db := axesFixture(t, before)
	a := n.act
	if _, err := db.GiveBound(a.cid, nxstore.ReassignDew, 1); err != nil {
		t.Fatal(err)
	}
	n.loadPurse(a.cid)
	reject := func(mode byte, v progress.Axes, want int) {
		t.Helper()
		n.onStats(statRequest(a, mode, v))
		reason, _ := wire.U16(leapFrame(t, n, wire.MsgReject)[3])
		if int(reason) != want || a.invested != before {
			t.Fatal("bad rejection", reason, want, a.invested)
		}
	}
	for _, check := range []struct {
		job            int
		field, pending bool
		want           byte
	}{{1, true, false, 95}, {90, true, false, 95}, {1, true, true, 127}, {90, true, true, 127}, {1, false, true, 0}} {
		a.job, a.starterPending = check.job, check.pending
		n.offered = contract.SupportedCaps
		if !check.field {
			n.offered &^= contract.BitFieldUI
		}
		fs, err := wire.Parse(sceneBody(n, a, 0))
		if err != nil {
			t.Fatal(err)
		}
		caps, ok := u8(wire.FieldMap(fs)[45])
		if caps != check.want || ok != check.field {
			t.Fatal(check, caps, ok)
		}
	}
	reject(3, target, contract.CodeClosed)
	n.offered = contract.SupportedCaps
	a.x = mentorX - 3
	reject(3, target, contract.CodeRange)
	a.x = mentorX
	a.layer = 1
	reject(3, target, contract.CodeRange)
	a.layer = 0
	a.casting = true
	reject(3, target, contract.CodeBusy)
	a.casting = false
	reject(3, before, contract.CodeUnmet)
	reject(3, progress.Axes{91}, contract.CodeUnmet)
	reject(3, progress.Axes{89}, contract.CodeUnmet)
	reject(2, target, contract.CodeUnmet)
	n.onStats(statRequest(a, 3, target))
	q := leapFrame(t, n, wire.MsgQuote)
	free, _ := wire.U16(q[44])
	if free != 15 {
		t.Fatal("free points changed", free)
	}
	reject(4, progress.Axes{90}, contract.CodeDiffOp)
	a.quoteUntil = time.Now().UnixMilli()
	reject(4, target, contract.CodeQuote)
	n.onStats(statRequest(a, 3, target))
	leapFrame(t, n, wire.MsgQuote)
	if _, err := db.GiveBound(a.cid, nxstore.ReassignDew, 1); err != nil {
		t.Fatal(err)
	}
	reject(4, target, contract.CodeRevision)
	rows, err := db.Holdings(a.cid)
	if err != nil {
		t.Fatal(err)
	}
	stock := 0
	for _, h := range rows {
		if h.Tpl == nxstore.ReassignDew {
			stock += h.Qty
		}
	}
	if stock != 2 {
		t.Fatal("spent dew on rejected confirmation", stock)
	}
}

func TestReassignmentCharacterRevision(t *testing.T) {
	n, db := axesFixture(t, progress.Axes{40, 20, 30, 0})
	a := n.act
	if _, err := db.GiveBound(a.cid, nxstore.ReassignDew, 1); err != nil {
		t.Fatal(err)
	}
	n.loadPurse(a.cid)
	rev := a.charRev
	check := func(want int64) {
		t.Helper()
		self := leapFrame(t, n, wire.MsgSelf)
		sent, ok := qOf(self, 9)
		stored, err := db.Person(a.cid)
		if err != nil || !ok || sent != want || a.charRev != want || stored.CharRev != want {
			t.Fatal("scene and roster revision", sent, want, a.charRev, stored.CharRev, err)
		}
	}
	first := progress.Axes{30, 20, 40, 0}
	n.onStats(statRequest(a, 3, first))
	leapFrame(t, n, wire.MsgQuote)
	stale := statRequest(a, 4, first)
	// Original PC packets always sent char_rev=1 on normal allocation.
	old := *a
	old.charRev = 1
	n.onStats(statRequest(&old, 2, progress.Axes{55, 20, 30, 0}))
	check(rev)
	n.onStats(stale)
	reason, _ := wire.U16(leapFrame(t, n, wire.MsgReject)[3])
	if reason != contract.CodeRevision {
		t.Fatal("accepted old points after allocating", reason)
	}
	second := progress.Axes{40, 20, 45, 0}
	n.onStats(statRequest(a, 3, second))
	leapFrame(t, n, wire.MsgQuote)
	n.onStats(statRequest(a, 4, second))
	check(rev + 1)
	old.charRev = rev
	n.onStats(statRequest(&old, 3, progress.Axes{55, 20, 30, 0}))
	reason, _ = wire.U16(leapFrame(t, n, wire.MsgReject)[3])
	if reason != contract.CodeRevision {
		t.Fatal("old revision used again", reason)
	}
}
