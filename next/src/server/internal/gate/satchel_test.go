package gate

import (
	"slices"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/satchel"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func TestSatchelPickupSpaceHint(t *testing.T) {
	_, _, players := mazeFixture(t)
	n := players[0]
	full := &nxstore.LockerFullError{Need: 1, Size: satchel.Size{W: 2, H: 4}}
	if shopCode(full) != contract.CodeSpace {
		t.Fatal("changed failure code")
	}
	n.pickupSpaceHint(full)
	n.act.satchel = true
	n.offered &^= contract.BitFieldUI
	n.pickupSpaceHint(full)
	n.offered |= contract.BitFieldUI
	n.pickupSpaceHint(nxstore.ErrOwner)
	n.pickupSpaceHint(nxstore.ErrSpace)
	if len(n.out) != 0 || n.act.nextSpaceHint != 0 {
		t.Fatal("unexpected advice on legacy layout, old client or unrelated error")
	}
	n.pickupSpaceHint(full)
	n.pickupSpaceHint(full)
	m := leapFrame(t, n, wire.MsgText)
	msg, _ := wire.Str(m[6])
	if msg != "暂存已满。行囊留出2×4空位，或先领回1件再拾取。" ||
		len(n.out) != 0 || len(players[1].out) != 0 || n.act.nextSpaceHint != n.s.cap.Tick()+3*contract.TickHz {
		t.Fatal("missing, repeated or public advice", msg)
	}
}

func satchelFieldFixture(t *testing.T) (*nxConn, *nxstore.DB, []*nxConn) {
	t.Helper()
	s, db, others := mazeFixture(t)
	if err := db.PrepareSatchel(s.pack.Items); err != nil {
		t.Fatal(err)
	}
	acc, err := db.Register("tidy", nxstore.HashPass("local"))
	if err != nil {
		t.Fatal(err)
	}
	op := []byte("1234567812345678")
	who, err := db.CreatePerson(acc.AID, op, op, nxstore.Person{Name: "tidy", MapKey: "grassland", Level: 1, Track: 1, Job: 1, Sex: 1, Look: 1, Satchel: true}, 1001001, 1)
	if err != nil {
		t.Fatal(err)
	}
	cid := who.CID
	out, err := s.dir.SelectWithCaps(acc.AID, cid, 0, false, 3, contract.SupportedCaps)
	if err != nil || !out.OK {
		t.Fatal(out, err)
	}
	a := &actor{scene: out.Scene, cid: cid, job: 1, sex: 1, name: "tidy", mapKey: "grassland", zoneKey: "grassland.farm", x: 30, y: 32, hp: 500, maxHP: 500, level: 10, satchel: true}
	n := &nxConn{s: s, act: a, aid: acc.AID, conn: 3, offered: contract.SupportedCaps, out: make(chan []byte, 200)}
	s.conns[n.conn] = n
	return n, db, others
}

func keepMiddlePotions(t *testing.T, n *nxConn, db *nxstore.DB) {
	t.Helper()
	a := n.act
	rows, err := db.Holdings(a.cid)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range rows {
		if h.Container == nxstore.BoxBag && h.Tpl == potHP && h.Slot/satchel.Columns != 2 && h.Slot/satchel.Columns != 5 {
			if _, err := db.Consume(a.cid, h.IID, h.Rev); err != nil {
				t.Fatal(err)
			}
		}
	}
	n.loadPurse(a.cid)
}

func tidyFieldBag(t *testing.T, n *nxConn, db *nxstore.DB) {
	t.Helper()
	a := n.act
	p, err := db.Person(a.cid)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.MoveItem(a.cid, nxstore.ItemMove{Verb: 18, CharRev: p.CharRev, BagRev: a.bagRev, From: nxstore.BoxBag, To: nxstore.BoxBag}); err != nil {
		t.Fatal(err)
	}
	n.loadPurse(a.cid)
}

func TestSatchelForgeSpaceHint(t *testing.T) {
	n, db, others := satchelFieldFixture(t)
	a := n.act
	a.mapKey, a.zoneKey, a.x, a.y = "royalia", "royalia.city", 27, 35
	if _, _, err := db.GrantCoin(a.cid, nxstore.GuardFee); err != nil {
		t.Fatal(err)
	}
	for _, stock := range []struct{ tpl, qty int }{{nxstore.GuardPattern, 3}, {nxstore.RunePowder, 9}, {2100001, satchel.Cells - 2}} {
		tpl := stock.tpl
		for range stock.qty {
			if _, err := db.GiveBound(a.cid, tpl, 0); err != nil {
				t.Fatal(tpl, err)
			}
		}
	}
	n.loadPurse(a.cid)
	blocked := func(want string) {
		t.Helper()
		before, err := db.Holdings(a.cid)
		if err != nil {
			t.Fatal(err)
		}
		n.onPrice(forgeRequest(a, 532, 1, 1))
		code, _ := wire.U16(leapFrame(t, n, wire.MsgReject)[3])
		msg, _ := wire.Str(leapFrame(t, n, wire.MsgText)[6])
		if code != contract.CodeSpace || msg != want || len(n.out) != 0 || len(others[0].out) != 0 || a.quoteGuard != nil {
			t.Fatal("forge preview", code, msg)
		}
		after, err := db.Holdings(a.cid)
		if err != nil || !slices.Equal(before, after) || a.coins != nxstore.GuardFee {
			t.Fatal("preview changed bag or wallet", err)
		}
	}
	blocked("成品需要2×3连续空位。请先腾出位置再询价。")
	keepMiddlePotions(t, n, db)
	blocked("成品需要2×3连续空位。请拖动物品留出空间后再询价。")
	tidyFieldBag(t, n, db)
	n.onPrice(forgeRequest(a, 532, 1, 1))
	leapFrame(t, n, wire.MsgQuote)
	n.onConfirm(forgeAccept(a))
	if a.settledQuote == 0 || a.coins != 0 {
		t.Fatal("missing settlement", a.settledQuote, a.coins)
	}
}

func TestSatchelVaultSpaceHint(t *testing.T) {
	for _, tc := range []struct {
		name           string
		box, tpl, bind int
		size           string
	}{{"personal", nxstore.BoxPersonal, 1064067, 1, "2×3"}, {"shared", nxstore.BoxShared, 1021001, 0, "2×4"}} {
		t.Run(tc.name, func(t *testing.T) {
			n, db, others := satchelFieldFixture(t)
			a := n.act
			a.mapKey, a.zoneKey, a.x, a.y = "royalia", "royalia.city", 69, 40
			if _, err := db.GiveDrop(a.cid, tc.tpl, tc.bind, 2, 3); err != nil {
				t.Fatal(err)
			}
			rows, err := db.Holdings(a.cid)
			if err != nil {
				t.Fatal(err)
			}
			for _, h := range rows {
				if h.Tpl == tc.tpl {
					n.onItem(itemMoveRequest(t, a, h, 8, tc.box, 0))
				}
			}
			vault, err := db.VaultItems(a.cid)
			if err != nil || len(vault) != 1 || vault[0].Container != tc.box {
				t.Fatal("deposit", vault, err)
			}
			for len(n.out) > 0 {
				<-n.out
			}
			for range satchel.Cells {
				if _, err := db.GiveBound(a.cid, 2100001, 0); err != nil {
					t.Fatal(err)
				}
			}
			n.loadPurse(a.cid)
			h := vault[0]
			retry := itemMoveRequest(t, a, h, 9, nxstore.BoxBag, 0)
			stale := h
			stale.Rev--
			n.onItem(itemMoveRequest(t, a, stale, 9, nxstore.BoxBag, 0))
			if code, _ := wire.U16(leapFrame(t, n, wire.MsgReject)[3]); code != contract.CodeRevision || len(n.out) != 0 {
				t.Fatal("stale withdrawal", code)
			}
			blocked := func(want string) {
				t.Helper()
				before, err := db.Holdings(a.cid)
				if err != nil {
					t.Fatal(err)
				}
				a.nextSpaceHint = 0
				n.onItem(retry)
				code, _ := wire.U16(leapFrame(t, n, wire.MsgReject)[3])
				msg, _ := wire.Str(leapFrame(t, n, wire.MsgText)[6])
				n.onItem(retry)
				leapFrame(t, n, wire.MsgReject)
				if code != contract.CodeSpace || msg != "取回需要"+tc.size+"连续空位。"+want || len(n.out) != 0 || len(others[0].out) != 0 {
					t.Fatal(msg, code)
				}
				after, err := db.Holdings(a.cid)
				if err != nil || !slices.Equal(before, after) {
					t.Fatal("failed withdrawal changed items", err)
				}
			}
			blocked("请先腾出位置。")
			keepMiddlePotions(t, n, db)
			blocked("请在行囊拖动物品留出空位后再取回。")
			tidyFieldBag(t, n, db)
			n.onItem(retry)
			got, err := db.CarriedItem(a.cid, h.IID)
			if err != nil || got.Container != nxstore.BoxBag || got.Rev != h.Rev+1 || got.Slot != 20 || got.Bind != h.Bind || got.Plus != h.Plus {
				t.Fatal("withdraw after manual tidy", got, err)
			}
		})
	}
}

func TestSatchelPickupAfterManualTidy(t *testing.T) {
	n, db, others := satchelFieldFixture(t)
	s, a, cid := n.s, n.act, n.act.cid
	for range satchel.Cells {
		if _, err := db.GiveBound(cid, 2100001, 0); err != nil {
			t.Fatal(err)
		}
	}
	for range 48 {
		if _, stored, err := db.PickDrop(cid, nxstore.FieldDrop{Tpl: 1061001, Grade: 1}); err != nil || !stored {
			t.Fatal(stored, err)
		}
	}
	// Keep only the second and fourth rows. Every vertical 1×3 is blocked.
	rows, err := db.Holdings(cid)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range rows {
		if h.Container == nxstore.BoxBag && h.Slot/satchel.Columns%2 == 0 {
			if _, err := db.Consume(cid, h.IID, h.Rev); err != nil {
				t.Fatal(err)
			}
		}
	}
	before, err := db.Holdings(cid)
	if err != nil {
		t.Fatal(err)
	}
	rev, err := db.BagRev(cid)
	if err != nil {
		t.Fatal(err)
	}
	item := s.spawnGround(groundItem{Tpl: 1001001, Grade: 3, Plus: 2, Owner: cid, X: a.x, Y: a.y, MapKey: a.mapKey}, 0)
	pick := pickRequest(t, a, item)
	n.onPick(pick)
	n.onPick(pick)
	leapFrame(t, n, wire.MsgReject)
	msg, _ := wire.Str(leapFrame(t, n, wire.MsgText)[6])
	leapFrame(t, n, wire.MsgReject)
	if msg != "暂存已满。请手动留出1×3空位，再拾取。" || len(n.out) != 0 || len(others[0].out) != 0 {
		t.Fatal("unexpected advice", msg)
	}
	after, err := db.Holdings(cid)
	if err != nil || !slices.Equal(before, after) || len(s.ground) != 1 || s.ground[0] != item {
		t.Fatal("preview changed bag or ground", err)
	}
	person, err := db.Person(cid)
	if err != nil {
		t.Fatal(err)
	}
	if r, err := db.MoveItem(cid, nxstore.ItemMove{Verb: 18, CharRev: person.CharRev, BagRev: rev, From: nxstore.BoxBag, To: nxstore.BoxBag}); err != nil || r != rev+1 {
		t.Fatal(r, err)
	}
	n.onPick(pick)
	got, err := db.Holdings(cid)
	if err != nil || len(got) != len(before)+1 || len(s.ground) != 0 || a.bagRev != rev+2 {
		t.Fatal("retry failed", len(got), a.bagRev, err)
	}
	if _, total, err := db.LockerItems(cid); err != nil || total != 48 {
		t.Fatal(total, err)
	}
	for _, h := range got {
		if h.Container == nxstore.BoxBag && h.Tpl == item.Tpl && h.Slot == 40 && h.Grade == item.Grade && h.Plus == item.Plus {
			return
		}
	}
	t.Fatal("drop lost or changed")
}

func TestSatchelSelfFitsFrame(t *testing.T) {
	n := leapFixture(t)
	a := n.act
	n.offered = contract.SupportedCaps
	a.level, a.satchel, a.lockerTotal = 180, true, 1
	a.runes.first = 2000033
	a.pots.HPUntil, a.pots.MPUntil = int(n.s.cap.Tick())+500, int(n.s.cap.Tick())+500
	body := selfBody(n, a, 0)
	fs, err := wire.Parse(body)
	if err != nil || len(fs) != 64 || len(body) > wire.MaxBody {
		t.Fatalf("full SELF: %d fields %d bytes, %v, %v", len(fs), len(body), err, wire.FieldMap(fs))
	}
	m := wire.FieldMap(fs)
	for tag := byte(1); tag <= 64; tag++ {
		if _, ok := m[tag]; !ok {
			t.Fatal("missing SELF tag", tag)
		}
	}
	if layout, ok := u8(m[64]); !ok || layout != 1 {
		t.Fatal("missing satchel flag")
	}
	t.Logf("full SELF: %d/%d fields, %d/%d bytes", len(fs), wire.MaxField, len(body), wire.MaxBody)
	for _, row := range []struct {
		multi bool
		caps  uint32
		want  bool
	}{
		{false, contract.SupportedCaps, false},
		{true, contract.SupportedCaps &^ contract.BitItems, false},
		{true, contract.SupportedCaps &^ contract.BitSatchel, false},
		{true, contract.RequiredCaps | contract.BitItems | contract.BitSatchel, true},
	} {
		a.satchel, n.offered = row.multi, row.caps
		f, err := wire.Parse(selfBody(n, a, 1))
		if _, got := wire.FieldMap(f)[64]; err != nil || got != row.want {
			t.Fatalf("conditional SELF layout %+v: got=%t err=%v", row, got, err)
		}
	}
}
