package gate

import (
	"errors"
	"path/filepath"
	"testing"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/repo"
)

func TestFieldWeaponSalvage(t *testing.T) {
	for job, families := range map[int][]int{
		1: {1, 1, 21, 1, 21},
		2: {3, 3, 3, 3, 3},
		3: {2, 2, 22, 23, 2},
		4: {4, 4, 4, 4, 4},
		5: {5, 5, 5, 5, 5},
	} {
		a := actor{job: job, level: 40, cid: 71051, sex: 1}
		if job == 3 || job == 4 {
			a.sex = 2
		}
		for kill := 1; kill <= 40; kill++ {
			a.recordBeast()
			_, grants := fieldRewards(&a, 40, false, uint32(kill), 50*kill)
			weapons := 0
			for _, g := range grants {
				if _, _, ok := weaponInfo(g.Tpl); !ok {
					continue
				}
				weapons++
				h := nxstore.Holding{Tpl: g.Tpl, Qty: 1, Grade: g.Grade, Plus: g.Plus, Bind: g.Bind}
				if got := nxstore.SalvagePowder(h); got <= 0 || got != h.Grade+h.Plus/3 {
					t.Fatalf("job %d kill %d drop %+v yielded %d", job, kill, g, got)
				}
				if (kill == 1 || kill%10 == 0) && g.Tpl != night.Gear(families[kill/10], 40) {
					t.Fatalf("job %d kill %d unexpected weapon %d", job, kill, g.Tpl)
				}
			}
			if (kill == 1 || kill%10 == 0) && weapons != 1 {
				t.Fatalf("job %d kill %d issued %d weapons", job, kill, weapons)
			}
		}
	}
}

func TestEngraveAndReload(t *testing.T) {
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
	acc, err := db.Register("engraver", nxstore.HashPass("test"))
	if err != nil {
		t.Fatal(err)
	}
	op := make([]byte, 16)
	op[0] = 79
	p, err := db.CreatePerson(acc.AID, op, op, nxstore.Person{Name: "试刻", Track: 1, Look: 1, Sex: 1, Job: 1, Level: 1, MapKey: "royalia"}, 1001001, 1)
	if err != nil {
		t.Fatal(err)
	}
	id := p.CID
	get := func(tpl int) nxstore.Holding {
		rows, e := db.Holdings(id)
		if e != nil {
			t.Fatal(e)
		}
		for _, h := range rows {
			if h.Tpl == tpl {
				return h
			}
		}
		return nxstore.Holding{}
	}
	give := func(tpl int) {
		if _, e := db.GiveDrop(id, tpl, 0, 0, 0); e != nil {
			t.Fatal(e)
		}
	}
	money := func() int64 {
		coin, _, e := db.Wallet(id)
		if e != nil {
			t.Fatal(e)
		}
		return coin
	}
	quote := func(src int) nxstore.Etch {
		h, s := get(1001001), get(src)
		return nxstore.Etch{Source: s.IID, SourceRev: s.Rev, Slot: s.Slot, Weapon: h.IID, WeaponRev: h.Rev, Clear: src == 2000008}
	}
	insert := func(q nxstore.Etch) error { _, e := db.Engrave(id, q, pack.Runes); return e }
	give(2000033)
	if _, _, e := db.GrantCoin(id, 3000); e != nil {
		t.Fatal(e)
	}
	original := money()
	first := quote(2000033)
	if insert(first) == nil || money() != original || get(2000033).Qty != 1 {
		t.Fatal("missing powder did not roll back")
	}
	for i := 0; i < 3; i++ {
		give(2000008)
	}
	if get(2000008).Qty != 3 {
		t.Fatal("powder did not stack")
	}
	if e := insert(first); e != nil {
		t.Fatal(e)
	}
	if insert(first) == nil || money() != original-520 || get(2000008).Qty != 2 {
		t.Fatal("replayed first socket")
	}
	give(2000031)
	if !errors.Is(insert(quote(2000031)), nxstore.ErrUnmet) || get(2000031).Qty != 1 {
		t.Fatal("wrong family")
	}
	give(2000034)
	q := quote(2000034)
	db.Hook = func() error { return errors.New("interrupted") }
	if insert(q) == nil {
		t.Fatal("commit hook ignored")
	}
	db.Hook = nil
	if money() != original-520 || get(2000008).Qty != 2 || get(2000034).Qty != 1 {
		t.Fatal("partial payment")
	}
	if e := insert(q); e != nil {
		t.Fatal(e)
	}
	if _, e := db.GiveDrop(id, 1001008, 0, 6, 15); e != nil {
		t.Fatal(e)
	}
	db.Close()
	db = open()
	h, drop := get(1001001), get(1001008)
	if h.Rune1 != 2000033 || h.Rune2 != 2000034 || h.Bind != 1 || drop.Grade != 6 || drop.Plus != 15 {
		t.Fatalf("persistence %+v + %+v", h, drop)
	}
	if e := insert(quote(2000008)); e != nil {
		t.Fatal(e)
	}
	h = get(1001001)
	if h.Rune1 != 0 || h.Rune2 != 0 || h.Bind != 1 || money() != original-1540 || get(2000008).Qty != 0 || get(2000033).Qty != 0 {
		t.Fatal("clear", h)
	}
	// A field weapon can retire to this character's vault even after it
	// binds. No route through shared storage can release that binding.
	if _, e := db.GiveDrop(id, 1001002, 0, 1, 3); e != nil {
		t.Fatal(e)
	}
	sword := get(1001002)
	if _, e := db.Relocate(id, 2, 1, sword.Slot, 2, 1); e != nil {
		t.Fatal(e)
	}
	give(2000008)
	sword = get(1001002)
	newMark := quote(2000031)
	newMark.Weapon, newMark.WeaponRev = sword.IID, sword.Rev
	if e := insert(newMark); e != nil {
		t.Fatal(e)
	}
	if _, e := db.Relocate(id, 3, 2, 1, 1, 0); e != nil {
		t.Fatal(e)
	}
	sword = get(1001002)
	move := nxstore.VaultMove{IID: sword.IID, Revision: sword.Rev, From: 1, Slot: sword.Slot, To: nxstore.BoxShared}
	if _, e := db.MoveVault(acc.AID, id, move); !errors.Is(e, nxstore.ErrBound) {
		t.Fatal("shared deposit", e)
	}
	move.To = nxstore.BoxPersonal
	if _, e := db.MoveVault(acc.AID, id, move); e != nil {
		t.Fatal("private deposit", e)
	}
	rows, e := db.VaultItems(id)
	if e != nil || len(rows) != 1 || rows[0].IID != sword.IID || rows[0].Rune1 != 2000031 || rows[0].Plus != 3 || rows[0].Bind != 1 {
		t.Fatal("vault", rows, e)
	}
	move.From, move.To, move.Slot, move.Revision = move.To, 1, rows[0].Slot, rows[0].Rev
	if _, e := db.MoveVault(acc.AID, id, move); e != nil || get(1001002).Rune1 != 2000031 {
		t.Fatal("withdraw", e)
	}
}

func TestRuneMechanics(t *testing.T) {
	p, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	a := actor{level: 50, job: 1, sex: 1}
	equip := func(r1, r2 int) {
		a.loadEquipment([]nxstore.Holding{{Container: 2, Tpl: 1001010, Slot: 1, MaxDur: 100, Dur: 50, Rune1: r1, Rune2: r2}}, p.Runes)
	}
	normal, _ := night.SkillOf(101)
	unruned := a.empowered(normal)
	equip(2000031, 2000032)
	fast := a.empowered(normal)
	if fast.CD >= normal.CD || a.runes.luck != 80 || a.runes.hit != 100 {
		t.Fatal("air", a.runes)
	}
	equip(2000032, 2000031)
	if a.empowered(normal).CD <= fast.CD || a.runes.luck != 80 {
		t.Fatal("reverse")
	}
	equip(2000033, 2000034)
	if a.runicHit(100, 0) != 88 || a.runicHit(100, 59) != 88 || a.runicHit(100, 60) != 100 || a.runicHit(100, 160) != 88 {
		t.Fatal("ward duration")
	}
	a.hp = 1
	a.runicKill()
	if a.hp != 1+2*(a.maxHP/100) {
		t.Fatal("healing", a.hp)
	}
	equip(2000035, 2000036)
	cost := a.skillCost(normal)
	if a.empowered(normal).Coeff != unruned.Coeff*108/100 || a.runicHit(100, 0) != 99 || a.runes.mana != 12 {
		t.Fatal("frost", a.runes)
	}
	equip(2000036, 2000035)
	if cost >= a.skillCost(normal) {
		t.Fatal("ordered mana discount", cost)
	}
	equip(0, 0)
	if a.runes != (inscription{}) || a.empowered(normal).Coeff != unruned.Coeff {
		t.Fatal("stale effects")
	}
	for j, first := range map[int]int{1: 33, 2: 35, 3: 31, 90: 33} {
		a.job = j
		for i, k := range []int{4, 9} {
			a.hunt.Beasts = k
			_, loot := fieldRewards(&a, 50, false, 1, 1)
			if loot[len(loot)-2].Tpl != 2000000+first+i || loot[len(loot)-1].Tpl != 2000008 {
				t.Fatal(j, k, loot)
			}
		}
	}
}
