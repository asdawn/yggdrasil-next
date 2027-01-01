package nxstore

import (
	"errors"
	"path/filepath"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/repo"
)

func TestStackCapacityCatalog(t *testing.T) {
	pack, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range pack.Items {
		if got := stackCapacity(item.ID); got != item.Stack {
			t.Fatalf("%s stacks to %d, catalogue %d", item.Key, got, item.Stack)
		}
	}
	for id := 2100101; id <= 2100136; id++ {
		if got := stackCapacity(id); id <= 2100130 && got != 999 || id > 2100130 && got != 1 {
			t.Fatal("elven shard or charm", id, got)
		}
	}
}

func vaultFixture(t *testing.T, root string) (*DB, int64, int64, int64, int64, int64) {
	t.Helper()
	if err := Init(root, "next"); err != nil {
		t.Fatal(err)
	}
	db, err := Open(root, "next")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	register := func(name string) int64 {
		acc, err := db.Register(name, HashPass("pass"))
		if err != nil {
			t.Fatal(err)
		}
		return acc.AID
	}
	person := func(aid int64, name string) int64 {
		op := make([]byte, 16)
		copy(op, name)
		r, err := db.CreatePerson(aid, op, op, Person{Name: name, Track: contract.TrackNormal, Job: 1, Look: 1, Sex: 1, Level: 1, MapKey: "royalia"}, 1001001, 1)
		if err != nil {
			t.Fatal(err)
		}
		return r.CID
	}
	aid, other := register("east"), register("west")
	a, b, c := person(aid, "keeper"), person(aid, "sibling"), person(other, "visitor")
	return db, aid, other, a, b, c
}

func TestVaultPages(t *testing.T) {
	root := t.TempDir()
	db, aid, other, a, b, c := vaultFixture(t, root)
	vault := func(cid int64, want int) []Holding {
		items, err := db.VaultItems(cid)
		if err != nil || len(items) != want {
			t.Fatalf("vault cid %d got %v, wanted %d, err %v", cid, items, want, err)
		}
		return items
	}
	give := func(tpl, bind int) Holding {
		if _, err := db.GiveBound(a, tpl, bind); err != nil {
			t.Fatal(err)
		}
		rows, err := db.Holdings(a)
		if err != nil {
			t.Fatal(err)
		}
		return rows[len(rows)-1]
	}
	move := func(account, cid int64, h Holding, dst int, want error) {
		t.Helper()
		_, err := db.MoveVault(account, cid, VaultMove{int64(h.Container), int64(dst), h.Slot, h.IID, h.Rev})
		if !errors.Is(err, want) {
			t.Fatalf("move %+v to %d got %v want %v", h, dst, err, want)
		}
	}
	move(aid, a, give(1001001, 1), BoxPersonal, ErrBound)
	move(aid, a, give(2200012, 1), BoxShared, ErrBound)
	if _, err := db.GiveBound(a, 1090002, 0); err != ErrRange {
		t.Fatal("invalid novice grade", err)
	}
	bound := give(goldBoot, BindStarter)
	move(aid, a, bound, BoxShared, ErrBound)
	move(aid, a, bound, BoxPersonal, nil)
	private := vault(a, 1)[0]
	move(aid, b, private, BoxBag, ErrOwner)
	vault(b, 0)
	free := give(1042001, 0)
	move(other, c, free, BoxShared, ErrMissing)
	move(aid, b, free, BoxShared, ErrOwner)
	fail := errors.New("rollback")
	db.Hook = func() error { return fail }
	move(aid, a, free, BoxShared, fail)
	db.Hook = nil
	vault(a, 1)
	move(aid, a, free, BoxShared, nil)
	move(aid, a, free, BoxShared, ErrMissing)
	vault(c, 0)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(root, "next")
	if err != nil {
		t.Fatal(err)
	}
	db = reopened
	defer db.Close()
	vault(a, 2)
	vault(c, 0)
	shared := vault(b, 1)[0]
	if shared.IID != free.IID || shared.Rev != free.Rev+1 || shared.Qty != free.Qty || shared.Dur != free.Dur {
		t.Fatal(shared)
	}
	move(other, c, shared, BoxBag, ErrMissing)
	stale := shared
	stale.Rev--
	move(aid, b, stale, BoxBag, ErrRevision)
	move(aid, b, shared, BoxBag, nil)
	move(aid, a, shared, BoxBag, ErrMissing)
	vault(b, 0)
	for i := 1; i < VaultSlots; i++ {
		move(aid, a, give(1001002, 0), BoxPersonal, nil)
	}
	overflow := give(1001002, 0)
	move(aid, a, overflow, BoxPersonal, ErrSpace)
	vault(a, VaultSlots)
	for i := 3; i < VaultSlots; i++ {
		give(2100001, 0)
	}
	move(aid, a, private, BoxBag, ErrSpace)
	vault(a, VaultSlots)
}

func TestVaultWholeStackTransfers(t *testing.T) {
	db, aid, other, a, b, c := vaultFixture(t, t.TempDir())
	const hp = 2100001
	buy := func(cid int64, qty int) Holding {
		t.Helper()
		_, rev, err := db.GrantCoin(cid, int64(qty*100))
		if err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := db.Buy(cid, rev, int64(qty*100), hp, qty); err != nil {
			t.Fatal(err)
		}
		items, err := db.Holdings(cid)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range items {
			if h.Tpl == hp && h.Bind == 0 && h.Qty == qty {
				return h
			}
		}
		t.Fatal("missing purchase", items)
		return Holding{}
	}
	move := func(account, cid int64, h Holding, to int, want error) {
		t.Helper()
		_, err := db.MoveVault(account, cid, VaultMove{int64(h.Container), int64(to), h.Slot, h.IID, h.Rev})
		if !errors.Is(err, want) {
			t.Fatal("transfer", h, to, err, want)
		}
	}
	page := func(cid int64, count int) []Holding {
		t.Helper()
		rows, err := db.VaultItems(cid)
		if err != nil || len(rows) != count {
			t.Fatal("vault", cid, rows, err)
		}
		return rows
	}
	move(aid, a, buy(a, 98), BoxShared, nil)
	old := page(a, 1)[0]
	move(other, c, buy(c, 1), BoxShared, nil)
	src := buy(b, 1)
	before, err := db.BagRev(b)
	if err != nil {
		t.Fatal(err)
	}
	fail := errors.New("commit failed")
	db.Hook = func() error { return fail }
	move(aid, b, src, BoxShared, fail)
	db.Hook = nil
	if rev, err := db.BagRev(b); err != nil || rev != before || page(b, 1)[0] != old {
		t.Fatal("partial vault commit")
	}
	move(aid, b, src, BoxShared, nil)
	move(aid, b, src, BoxShared, ErrMissing)
	full := page(a, 1)[0]
	if full.IID != old.IID || full.Qty != 99 || full.Rev != old.Rev+1 || page(c, 1)[0].Qty != 1 {
		t.Fatal("wrong shared merge", full)
	}
	move(aid, a, old, BoxBag, ErrRevision)
	move(aid, a, buy(a, 1), BoxShared, nil)
	one := page(b, 2)[1]
	if one.Qty != 1 || one.IID == full.IID {
		t.Fatal("overflow", one)
	}
	if _, err := db.GiveDrop(b, hp, BindStarter, 0, 0); err != nil {
		t.Fatal(err)
	}
	target := buy(b, 98)
	for i := 2; i < VaultSlots; i++ {
		if _, err := db.GiveDrop(b, 1001002, 0, 1, 0); err != nil {
			t.Fatal(err)
		}
	}
	move(aid, b, full, BoxBag, ErrSpace)
	move(aid, b, one, BoxBag, nil)
	rows, err := db.Holdings(b)
	if err != nil || len(rows) != VaultSlots+1 || page(b, 1)[0] != full {
		t.Fatal("full bag", err)
	}
	seen := 0
	for _, h := range rows {
		if h.Tpl != hp {
			continue
		}
		seen++
		if h.Bind != 0 && h.Qty != 1 || h.Bind == 0 && (h.Qty != 99 || h.IID != target.IID || h.Rev != target.Rev+1) {
			t.Fatal("mixed binding or wrong target", h)
		}
	}
	if seen != 2 {
		t.Fatal("missing potion stacks", seen)
	}
}

func TestPersonalVaultSpecialItems(t *testing.T) {
	db, aid, _, a, b, _ := vaultFixture(t, t.TempDir())
	deposit := func(extra string) {
		t.Helper()
		if _, err := db.GiveDrop(a, 2000004, 0, 0, 0); err != nil {
			t.Fatal(err)
		}
		rows, err := db.Holdings(a)
		if err != nil || len(rows) != 2 {
			t.Fatal("material", rows, err)
		}
		h := rows[1]
		if extra != "" {
			if _, err := db.sql.Exec("UPDATE holding SET "+extra+" WHERE iid=?", h.IID); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := db.MoveVault(aid, a, VaultMove{BoxBag, BoxPersonal, h.Slot, h.IID, h.Rev}); err != nil {
			t.Fatal(err)
		}
	}
	deposit("grade=1")
	deposit("")
	for _, field := range []string{"plus=1", "rune1=1", "rune2=1", "dur=1", "max_dur=1", "dig_map='cave'", "dig_x=4", "dig_y=3"} {
		deposit(field)
	}
	deposit("")
	rows, err := db.VaultItems(a)
	if err != nil || len(rows) != 10 || rows[0].Grade != 1 || rows[0].Qty != 1 || rows[1].Qty != 2 {
		t.Fatal("merged special materials", rows, err)
	}
	if foreign, err := db.VaultItems(b); err != nil || len(foreign) != 0 {
		t.Fatal("private page leaked", foreign, err)
	}
}

func TestFieldPotionStacks(t *testing.T) {
	root := t.TempDir()
	if err := Init(root, "next"); err != nil {
		t.Fatal(err)
	}
	db, err := Open(root, "next")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	acc, err := db.Register("potion", HashPass("test"))
	if err != nil {
		t.Fatal(err)
	}
	op := make([]byte, 16)
	op[0] = 1
	p, err := db.CreatePerson(acc.AID, op, op, Person{Name: "药师", Track: contract.TrackNormal, Job: 1, Look: 1, Sex: 1, Level: 1, MapKey: "royalia"}, 1001001, 1)
	if err != nil {
		t.Fatal(err)
	}
	put := func(tpl, bind int) {
		t.Helper()
		if _, err := db.GiveDrop(p.CID, tpl, bind, 0, 0); err != nil {
			t.Fatal(err)
		}
	}
	put(2100001, 0)
	put(2100001, BindStarter)
	put(2100011, BindStarter)
	put(2100002, BindStarter)
	for i := 0; i < 99; i++ {
		put(2100001, BindStarter)
	}
	scan := func() []Holding {
		rows, err := db.Holdings(p.CID)
		if err != nil {
			t.Fatal(err)
		}
		var result []Holding
		for _, r := range rows {
			if r.Container == BoxBag {
				result = append(result, r)
			}
		}
		return result
	}
	rows := scan()
	if len(rows) != 5 || rows[0].Bind != 0 || rows[0].Qty != 1 || rows[1].Qty != 99 || rows[4].Qty != 1 {
		t.Fatal(rows)
	}
	for i := len(rows); i < VaultSlots; i++ {
		put(1001005, 0)
	}
	put(2100001, BindStarter)
	if _, err := db.Consume(p.CID, rows[4].IID, rows[4].Rev); !errors.Is(err, ErrRevision) {
		t.Fatal("stale stack revision", err)
	}
	last := scan()[4]
	if last.Qty != 2 || last.IID != rows[4].IID {
		t.Fatal(last)
	}
	if _, err := db.Consume(p.CID, last.IID, last.Rev); err != nil || scan()[4].Qty != 1 {
		t.Fatal("consume", err)
	}
}
