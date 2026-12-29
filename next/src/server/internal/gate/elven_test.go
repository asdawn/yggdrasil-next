package gate

import (
	"errors"
	"path/filepath"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/directory"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/repo"
	"reliquia/server/internal/sim"
	"reliquia/server/internal/wire"
)

// One character can obtain every initial letter without trading or the
// class-specific introductory grants.
func TestElvenFieldOrigins(t *testing.T) {
	a := actor{cid: 19, level: 50, job: 1, sex: 1, mapKey: "grassland"}
	a.hunt.Beasts = 20
	for _, elite := range []bool{false, true} {
		found := map[int]bool{}
		for i := 1; i <= 16384 && len(found) < 6; i++ {
			_, grants := fieldRewards(&a, 50, elite, uint32(i), i*11)
			for _, g := range grants {
				if g.Tpl >= 2000031 && g.Tpl <= 2000036 {
					found[g.Tpl] = true
				}
			}
		}
		if len(found) != 6 {
			t.Fatal("unreachable initial rune", elite, found)
		}
	}
}

func TestElvenCraftAndReload(t *testing.T) {
	pack, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := nxstore.Init(root, "next"); err != nil {
		t.Fatal(err)
	}
	open := func() *nxstore.DB {
		db, e := nxstore.Open(root, "next")
		if e != nil {
			t.Fatal(e)
		}
		return db
	}
	db := open()
	defer func() { db.Close() }()
	acc, err := db.Register("elven", nxstore.HashPass("test"))
	if err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, 16)
	nonce[0] = 19
	p, err := db.CreatePerson(acc.AID, nonce, nonce, nxstore.Person{Name: "符匠", Track: 1, Look: 1, Sex: 1, Job: 1, Level: 1, MapKey: "sylvan"}, 1001001, 1)
	if err != nil {
		t.Fatal(err)
	}
	cid := p.CID
	stock := func() []nxstore.Holding {
		rows, err := db.Holdings(cid)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	get := func(tpl int) nxstore.Holding {
		for _, h := range stock() {
			if h.Tpl == tpl {
				return h
			}
		}
		return nxstore.Holding{}
	}
	give := func(tpl int) {
		if _, e := db.GiveDrop(cid, tpl, 0, 0, 0); e != nil {
			t.Fatal(e)
		}
	}
	money := func() int64 {
		c, _, e := db.Wallet(cid)
		if e != nil {
			t.Fatal(e)
		}
		return c
	}
	order := func(output int, fee int64, letters ...int) nxstore.ElvenOrder {
		firstTpl := 2000030 + letters[0]
		if letters[0] > 6 {
			firstTpl = 2100101 + letters[0] - 7
		}
		first := get(firstTpl)
		var code int64
		for _, n := range letters {
			code = code<<6 | int64(n)
		}
		return nxstore.ElvenOrder{Slot: first.Slot, Source: first.IID, SourceRev: first.Rev, Output: output, Fee: fee, Pattern: code}
	}
	give(2000031)
	give(2000031)
	if _, e := db.ElvenCraft(cid, order(2100101, 250, 1, 1, 1)); !errors.Is(e, nxstore.ErrUnmet) || get(2000031).Qty != 2 {
		t.Fatal("insufficient materials", e)
	}
	give(2000031)
	give(2000031)
	if _, e := db.ElvenCraft(cid, order(2100101, 250, 1, 1, 1)); !errors.Is(e, nxstore.ErrBalance) || get(2000031).Qty != 4 {
		t.Fatal("insufficient funds should preserve all three materials", e)
	}
	if _, _, e := db.GrantCoin(cid, 5000); e != nil {
		t.Fatal(e)
	}
	before := money()
	q := order(2100101, 250, 1, 1, 1)
	db.Hook = func() error { return errors.New("interrupted") }
	if _, e := db.ElvenCraft(cid, q); e == nil || get(2000031).Qty != 4 || money() != before {
		t.Fatal("partial transaction")
	}
	db.Hook = nil
	if _, e := db.ElvenCraft(cid, q); e != nil {
		t.Fatal(e)
	}
	if _, e := db.ElvenCraft(cid, q); !errors.Is(e, nxstore.ErrRevision) || money() != before-250 || get(2000031).Qty != 1 || get(2100101).Qty != 1 {
		t.Fatal("replay", e)
	}
	give(2000008)
	w, s := get(1001001), get(2100101)
	if _, e := db.Engrave(cid, nxstore.Etch{Source: s.IID, SourceRev: s.Rev, Slot: s.Slot, Weapon: w.IID, WeaponRev: w.Rev}, pack.Runes); e != nil {
		t.Fatal(e)
	}
	for i := 2; i <= 6; i++ {
		give(2000030 + i)
	}
	for _, bad := range []nxstore.ElvenOrder{
		order(2100131, 1000, 1, 2, 3, 4, 5, 6),
		order(2100131, 1, 1, 3, 5, 2, 6, 4),
		order(2100132, 1000, 1, 3, 5, 2, 6, 4),
	} {
		if _, e := db.ElvenCraft(cid, bad); !errors.Is(e, nxstore.ErrUnmet) || get(2000031).Qty != 1 || money() != before-770 {
			t.Fatal("invalid order", e)
		}
	}
	// Deliver the exact ITEM envelope sent by the client. Moving away,
	// visiting another capital or leaving the base layer must all fail.
	q = order(2100131, 1000, 1, 3, 5, 2, 6, 4)
	var b wire.Builder
	b.U32(1, 11)
	_ = b.Str(2, "item")
	b.Q(3, 1)
	b.Q(5, 1)
	b.U8(7, 15)
	b.Q(8, q.Source)
	b.Q(10, q.SourceRev)
	b.U32(12, 1)
	b.Q(13, 1)
	b.U32(15, uint32(q.Slot))
	b.Q(16, q.Pattern)
	b.U8(18, 0)
	b.Q(19, 1)
	b.U32(21, uint32(q.Output))
	b.Q(22, q.Fee)
	body, e := b.Bytes()
	if e != nil {
		t.Fatal(e)
	}
	a := &actor{cid: cid, scene: 11, hp: 100, level: 1, job: 1, sex: 1, x: 28, y: 35, mapKey: "royalia"}
	n := &nxConn{act: a, s: &NxServer{pack: pack, dir: directory.New(db), cap: &sim.Capital{}}, offered: contract.BitItems, out: make(chan []byte, 100)}
	n.aid, n.conn = acc.AID, 1
	out, err := n.s.dir.Select(n.aid, cid, 0, false, n.conn)
	if err != nil || !out.OK {
		t.Fatal("select", out, err)
	}
	n.onItem(body)
	a.mapKey = "sylvan"
	a.x = 30
	n.onItem(body)
	a.x = 28
	a.layer = 1
	n.onItem(body)
	if money() != before-770 || get(2100131).Qty != 0 {
		t.Fatal("crafted away from smith")
	}
	a.layer = 0
	checkMaterialPreview(t, n, db, body, get(2000031).Qty)
	n.onItem(body)
	if get(2100131).Qty != 1 || a.runes.life != 45 || a.coins != before-1770 || a.runes.haste != 175 {
		t.Fatalf("missing live craft snapshot: %+v", a.runes)
	}
	db.Close()
	db = open()
	var r inscription
	r = readRunes(get(1001001), pack.Runes)
	r.applyCharm(stock())
	if r.life != 45 || r.haste != 175 || money() != before-1770 || get(2000036).Qty != 0 {
		t.Fatal("reloaded", r)
	}
	charm := get(2100131)
	if _, e := db.MoveVault(acc.AID, cid, nxstore.VaultMove{From: nxstore.BoxBag, To: nxstore.BoxPersonal, Slot: charm.Slot, IID: charm.IID, Revision: charm.Rev}); e != nil {
		t.Fatal(e)
	}
	r = inscription{}
	r.applyCharm(stock())
	if r.life != 0 {
		t.Fatal("stored charm applied")
	}
	// Exhaust the entire upgrade chain from basic field drops. The
	// sixth charm must be reachable with exactly 11 of each initial rune.
	if _, _, e := db.GrantCoin(cid, 28500); e != nil {
		t.Fatal(e)
	}
	for col := 0; col < 6; col++ {
		for copies := 0; copies < 11; copies++ {
			give(2000031 + col)
		}
	}
	for tier := 1; tier <= 5; tier++ {
		for col := 0; col < 6; col++ {
			letters := []int{(tier-1)*6 + col + 1, col + 1, (col+1)%6 + 1}
			if tier == 1 {
				letters[2] = col + 1
			}
			q := order(2100101+6*(tier-1)+col, int64(250*tier), letters...)
			if _, e := db.ElvenCraft(cid, q); e != nil {
				t.Fatal("upgrade", tier, col, e)
			}
		}
	}
	if _, e := db.ElvenCraft(cid, order(2100136, 6000, 31, 33, 35, 32, 36, 34)); e != nil || get(2100136).Qty != 1 || money() != before-1770 {
		t.Fatal("unreachable final charm", e)
	}
	for _, h := range stock() {
		if h.Tpl >= 2000031 && h.Tpl <= 2000036 || h.Tpl >= 2100101 && h.Tpl < 2100131 {
			t.Fatal("unused ingredient", h)
		}
	}
	for i := 0; i < 4; i++ {
		give(2000032)
	}
	for i := 0; i < 49; i++ {
		if _, e := db.GiveDrop(cid, 1001004, 0, 0, 0); errors.Is(e, nxstore.ErrSpace) {
			break
		} else if e != nil {
			t.Fatal(e)
		}
	}
	if _, e := db.ElvenCraft(cid, order(2100102, 250, 2, 2, 2)); !errors.Is(e, nxstore.ErrSpace) || money() != before-1770 || get(2000032).Qty != 4 {
		t.Fatal("full bag failed to roll back", e)
	}
}

func TestElvenCharmPriority(t *testing.T) {
	a := actor{runes: inscription{skill: 1}}
	a.runes.applyCharm([]nxstore.Holding{
		{Container: nxstore.BoxBag, Slot: 6, Tpl: 2100131, Qty: 1},
		{Container: nxstore.BoxPersonal, Slot: 0, Tpl: 2100134, Qty: 1},
		{Container: nxstore.BoxBag, Slot: 2, Tpl: 2100135, Qty: 1},
	})
	if a.runes.life != 0 || a.runes.resist != 0 || a.runes.skill != 2 || a.empowered(night.Skill{No: 1, Coeff: 100}).Coeff != 116 {
		t.Fatal(a.runes)
	}
}
