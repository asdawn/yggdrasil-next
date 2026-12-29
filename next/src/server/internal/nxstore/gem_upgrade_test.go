package nxstore

import (
	"errors"
	"testing"
)

func TestGemAtomicUpgrade(t *testing.T) {
	root := t.TempDir()
	if err := Init(root, "next"); err != nil {
		t.Fatal(err)
	}
	open := func() *DB {
		db, err := Open(root, "next")
		if err != nil {
			t.Fatal(err)
		}
		return db
	}
	db := open()
	defer func() { db.Close() }()
	acc, err := db.Register("gemsmith", HashPass("test"))
	if err != nil {
		t.Fatal(err)
	}
	op := make([]byte, 16)
	op[0] = 71
	p, err := db.CreatePerson(acc.AID, op, op, Person{Name: "试石", Track: 1, Look: 1, Sex: 1, Job: 1, Level: 1, MapKey: "royalia"}, 1001001, 1)
	if err != nil {
		t.Fatal(err)
	}
	cid := p.CID
	give := func(tpl, bind, grade, plus int) {
		if _, err := db.GiveDrop(cid, tpl, bind, grade, plus); err != nil {
			t.Fatal(err)
		}
	}
	get := func(tpl int) Holding {
		rows, err := db.Holdings(cid)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			if row.Tpl == tpl {
				return row
			}
		}
		return Holding{}
	}
	quote := func(src, target int) GemUpgrade {
		g, h := get(src), get(target)
		return GemUpgrade{Source: g.IID, SourceRev: g.Rev, Slot: g.Slot, Target: h.IID, TargetRev: h.Rev, Box: int64(h.Container), TargetSlot: h.Slot}
	}
	const sword, armour = 1001001, 1042001
	for i := 0; i < 7; i++ {
		give(GemLife, 0, 0, 0)
		give(GemHarmony, BindStarter, 0, 0)
	}
	for i := 0; i < 3; i++ {
		give(GemSoul, 0, 0, 0)
	}
	give(armour, 0, 7, 9)
	give(2000008, 0, 0, 0)
	give(1071001, 0, 0, 0)
	if _, err = db.sql.Exec("UPDATE holding SET dur=977,rune1=2000033,rune2=2000034 WHERE cid=? AND tpl=?", cid, sword); err != nil {
		t.Fatal(err)
	}
	before := get(sword)
	g := get(GemLife)
	if g.Qty != 7 {
		t.Fatal("unmerged gems", g)
	}
	valid := quote(GemLife, sword)
	badBox, badSlot, badRev := valid, valid, valid
	badBox.Box = BoxLocker
	badSlot.Slot++
	badRev.TargetRev++
	for _, bad := range []GemUpgrade{badBox, badSlot, badRev, quote(GemSoul, sword), quote(2000008, sword), quote(GemLife, 1071001), quote(GemLife, armour)} {
		if _, err := db.ApplyGem(cid, bad); err == nil {
			t.Fatal("invalid gem or target accepted", bad)
		}
	}
	if _, err := db.ApplyGem(cid+1, valid); err == nil {
		t.Fatal("wrong owner accepted")
	}
	fail := errors.New("cancel gem commit")
	db.Hook = func() error { return fail }
	if _, err := db.ApplyGem(cid, valid); !errors.Is(err, fail) {
		t.Fatal("expected commit failure", err)
	}
	db.Hook = nil
	if get(sword) != before || get(GemLife) != g {
		t.Fatal("rejection or rollback changed inventory")
	}
	for plus := 1; plus <= 15; plus++ {
		gem := GemLife
		if plus > 9 {
			gem = GemHarmony
		} else if plus > 6 {
			gem = GemSoul
		}
		cmd := quote(gem, sword)
		count := get(gem).Qty
		if _, err = db.ApplyGem(cid, cmd); err != nil {
			t.Fatal(plus, err)
		}
		if _, err = db.ApplyGem(cid, cmd); err == nil {
			t.Fatal("duplicate accepted")
		}
		if got := get(sword); got.Plus != plus || got.Rev != before.Rev+int64(plus) || get(gem).Qty != count-1 {
			t.Fatal("wrong level, rev or consumption", got)
		}
	}
	if _, err = db.ApplyGem(cid, quote(GemHarmony, sword)); err == nil || get(GemHarmony).Qty != 1 {
		t.Fatal("+16 must not consume a gem")
	}
	if _, err = db.sql.Exec("UPDATE holding SET dur=0 WHERE cid=? AND tpl=?", cid, armour); err != nil {
		t.Fatal(err)
	}
	if _, err = db.ApplyGem(cid, quote(GemHarmony, armour)); err == nil {
		t.Fatal("broken armour enhanced")
	}
	if _, err = db.sql.Exec("UPDATE holding SET dur=925 WHERE cid=? AND tpl=?", cid, armour); err != nil {
		t.Fatal(err)
	}
	if _, err = db.ApplyGem(cid, quote(GemHarmony, armour)); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db = open()
	if h := get(sword); h.IID != before.IID || h.Plus != 15 || h.Dur != before.Dur || h.Rune1 != before.Rune1 || h.Rune2 != before.Rune2 || h.Bind != before.Bind {
		t.Fatal("lost sword fields on reload", h)
	}
	if h := get(armour); h.Container != BoxBag || h.Plus != 10 || h.Grade != 7 || h.Bind != BindStarter || h.Dur != 925 || get(GemHarmony).Qty != 0 {
		t.Fatal("bag armour not upgraded or bound", h)
	}
}
