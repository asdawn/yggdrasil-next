package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func TestTowerShardCheckpoints(t *testing.T) {
	_, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.mapKey = "tower"
	a.changeFloor(0)
	climb := func(verb byte) {
		t.Helper()
		if code := n.towerAction(verb); code != 0 {
			t.Fatal("tower", verb, code)
		}
	}
	count := func() int {
		t.Helper()
		rows, err := db.Holdings(a.cid)
		if err != nil {
			t.Fatal(err)
		}
		have := 0
		for _, h := range rows {
			if h.Tpl != 2000003 {
				continue
			}
			if h.Bind != nxstore.BindStarter || h.Container != nxstore.BoxBag || h.Grade != 0 || h.Plus != 0 {
				t.Fatal("bad shard", h)
			}
			have += h.Qty
		}
		return have
	}
	climb(10)
	for floor := 1; floor <= 9; floor++ {
		r := a.climb
		if r == nil || r.number != floor {
			t.Fatal("floor", floor)
		}
		// Only skip combat. Use the server exits, receipt and checkpoint code.
		r.ready, r.age, r.seal = true, 100000, len(r.floor().Points)
		point := r.goal()
		a.x, a.y = point[0], point[1]
		climb(10)
		if count() != floor/3 {
			t.Fatal("wrong grant stage", floor, count())
		}
		if floor%3 != 0 {
			continue
		}
		climb(11)
		a.advances = 0
		n.loadTrail()
		if a.checkpoint() != floor+1 {
			t.Fatal("lost persisted checkpoint", floor, a.checkpoint())
		}
		climb(12)
		if a.climb == nil || a.climb.number != floor+1 || count() != floor/3 {
			t.Fatal("duplicate granted on resume", floor, count())
		}
	}
	climb(11)
	a.mapKey, a.zoneKey, a.x, a.y = "royalia", "royalia.city", 27, 35
	n.loadPurse(a.cid)
	if a.coins != 0 {
		t.Fatal("unexpected funding")
	}
	for len(n.out) > 0 {
		<-n.out
	}
	n.onPrice(forgeRequest(a, 501, 1, 1))
	if len(n.out) != 2 {
		t.Fatal("expected one quote and one cost", len(n.out))
	}
	quote := leapFrame(t, n, wire.MsgQuote)
	kind, _ := u8(quote[11])
	object, _ := qOf(quote, 12)
	gen, _ := qOf(quote, 14)
	fee, _ := qOf(quote, 19)
	tpl, _ := wire.U32(quote[32])
	bind, _ := u8(quote[33])
	grade, ok := u8(quote[34])
	if kind != 5 || object != 501 || gen != 1 || fee != 0 || tpl != 2000004 || bind != 1 || !ok || grade != 0 {
		t.Fatal("wrong result quote", kind, object, gen, fee, tpl, bind, ok, grade)
	}
	cost := leapFrame(t, n, wire.MsgCost)
	ref, _ := qOf(cost, 7)
	pos, _ := wire.U16(cost[9])
	mat, _ := wire.U32(cost[10])
	need, _ := wire.U32(cost[11])
	have, _ := wire.U32(cost[12])
	restriction, _ := u8(cost[13])
	if ref != a.quote || pos != 1 || mat != 2000003 || need != 3 || have != 3 || restriction != 1 {
		t.Fatal("material", ref, pos, mat, need, have, restriction)
	}
	prevWallet, prevBag := a.walletRev, a.bagRev
	cmd := forgeAccept(a)
	n.onConfirm(cmd)
	done, _ := qOf(leapFrame(t, n, wire.MsgSelf), 47)
	if done != a.quote || count() != 0 || a.walletRev != prevWallet || a.coins != 0 || a.bagRev != prevBag+1 {
		t.Fatal("settlement", done, count(), a.coins, prevBag, a.bagRev)
	}
	n.onConfirm(cmd)
	code, _ := wire.U16(leapFrame(t, n, wire.MsgReject)[3])
	if code != contract.CodeQuote {
		t.Fatal("duplicate", code)
	}
	rows, err := db.Holdings(a.cid)
	if err != nil {
		t.Fatal(err)
	}
	got := 0
	for _, h := range rows {
		if h.Tpl == nxstore.GemHarmony && h.Bind == 1 && h.Grade == 0 && h.Plus == 0 {
			got += h.Qty
		}
	}
	if got != 1 {
		t.Fatal("output count", got)
	}
}

func heroSmithFixture(t *testing.T) (*nxConn, *nxstore.DB) {
	t.Helper()
	s, db, _ := mazeFixture(t)
	account, err := db.Register("hero_smith", nxstore.HashPass("local"))
	if err != nil {
		t.Fatal(err)
	}
	op := []byte("herosmith5000001")
	who, err := db.CreatePerson(account.AID, op, op, nxstore.Person{Name: "Hero", Track: contract.TrackHero, Job: contract.HeroJob, Look: 16, Sex: 2, Level: 1, MapKey: "royalia"}, 1090001, 1)
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.dir.Select(account.AID, who.CID, 0, false, 7)
	if err != nil || !out.OK {
		t.Fatal(err)
	}
	a := &actor{scene: out.Scene, job: contract.HeroJob, cid: who.CID, sex: 2, name: "Hero", mapKey: "royalia", zoneKey: "royalia.city", level: 1, x: 27, y: 35, hp: 100, maxHP: 100}
	n := &nxConn{act: a, aid: account.AID, conn: 7, s: s, offered: contract.SupportedCaps, out: make(chan []byte, 200)}
	return n, db
}

func TestHarmonyHeroAndClientCapabilities(t *testing.T) {
	n, db := heroSmithFixture(t)
	a := n.act
	for i := 0; i < 3; i++ {
		if _, err := db.GiveBound(a.cid, nxstore.HarmonyShard, nxstore.BindStarter); err != nil {
			t.Fatal(err)
		}
	}
	n.loadPurse(a.cid)
	check := func(code int) {
		t.Helper()
		got, _ := wire.U16(leapFrame(t, n, wire.MsgReject)[3])
		if int(got) != code || a.settledQuote != 0 {
			t.Fatal("rejected", got, code)
		}
	}
	n.offered &^= contract.BitFieldUI
	n.onPrice(forgeRequest(a, 501, 1, 1))
	check(contract.CodeClosed)
	n.offered = contract.SupportedCaps
	n.onPrice(forgeRequest(a, 501, 1, 2))
	check(contract.CodeRange)
	n.onPrice(forgeRequest(a, 501, 2, 1))
	check(contract.CodeFormat)
	n.onPrice(forgeRequest(a, 532, 1, 1))
	check(contract.CodeClosed)
	n.onPrice(forgeRequest(a, 501, 1, 1))
	leapFrame(t, n, wire.MsgQuote)
	leapFrame(t, n, wire.MsgCost)
	a.mapKey = "sylvan"
	n.onConfirm(forgeAccept(a))
	check(contract.CodeClosed)
	a.mapKey = "royalia"
	n.onPrice(forgeRequest(a, 501, 1, 1))
	leapFrame(t, n, wire.MsgQuote)
	leapFrame(t, n, wire.MsgCost)
	n.onConfirm(forgeAccept(a))
	done, _ := qOf(leapFrame(t, n, wire.MsgSelf), 47)
	if done == 0 || done != a.quote || a.coins != 0 {
		t.Fatal("hero confirmation", done, a.quote, a.coins)
	}
}
