package nxstore

import (
	"errors"
	"testing"
)

func TestSalvageEligibility(t *testing.T) {
	for _, tpl := range []int{1001000, 1001201, 1006001, 1020001, 1021000, 1023201, 1024001, 1036001, 1046001, 1056001, 1071001, 1073022, 1074040, 1090001, 2000008, 2100001} {
		if SalvagePowder(Holding{Tpl: tpl, Grade: 1, Qty: 1}) != 0 {
			t.Fatal("not rolled field gear", tpl)
		}
	}
	for _, h := range []Holding{
		{Tpl: 1001001, Bind: 1, Qty: 1}, {Tpl: 1001001, Grade: 1, Qty: 2},
		{Tpl: 1001001, Grade: 1, Qty: 1, Bind: 3}, {Tpl: 1001001, Grade: 8, Qty: 1}, {Tpl: 1001001, Grade: 1, Plus: 16, Qty: 1},
	} {
		if SalvagePowder(h) != 0 {
			t.Fatal("invalid instance", h)
		}
	}
	for _, tpl := range []int{1001001, 1002100, 1003200, 1004001, 1005200, 1021001, 1022100, 1023200, 1031031, 1045075, 1055200} {
		if SalvagePowder(Holding{Tpl: tpl, Qty: 1, Bind: BindStarter}) != 0 {
			t.Fatal("ungraded gift", tpl)
		}
		for g := 1; g <= 7; g++ {
			for p := 0; p <= 15; p++ {
				h := Holding{Tpl: tpl, Grade: g, Plus: p, Qty: 1}
				if SalvagePowder(h) != g+p/3 {
					t.Fatal("yield", h)
				}
			}
		}
	}
}

func TestSalvageAtomic(t *testing.T) {
	root := t.TempDir()
	if err := Init(root, "next"); err != nil {
		t.Fatal(err)
	}
	db, err := Open(root, "next")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { db.Close() }()
	acc, err := db.Register("recycler", HashPass("test"))
	if err != nil {
		t.Fatal(err)
	}
	op := make([]byte, 16)
	op[0] = 57
	p, err := db.CreatePerson(acc.AID, op, op, Person{Name: "回收", Track: 1, Look: 1, Sex: 1, Job: 1, Level: 11, MapKey: "royalia"}, 1001001, 1)
	if err != nil {
		t.Fatal(err)
	}
	cid := p.CID
	for _, bind := range []int{0, 1} {
		if _, err = db.GiveBound(cid, 2000008, bind); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = db.GiveDrop(cid, 1001008, 1, 1, 9); err != nil {
		t.Fatal(err)
	}
	if _, err = db.sql.Exec("UPDATE holding SET qty=998 WHERE cid=? AND tpl=2000008 AND bind=1", cid); err != nil {
		t.Fatal(err)
	}
	if _, err = db.sql.Exec("UPDATE holding SET dur=0,rune1=2000033,rune2=2000034 WHERE cid=? AND tpl=1001008", cid); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 45; i++ {
		if _, err = db.GiveDrop(cid, 1042011, 0, 4, 7); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := db.Holdings(cid)
	if err != nil {
		t.Fatal(err)
	}
	var q SalvageQuote
	for _, h := range rows {
		if h.Tpl == 1001008 {
			q = SalvageQuote{IID: h.IID, Revision: h.Rev, Slot: h.Slot, Bind: h.Bind, Powder: 4}
		}
	}
	rev, err := db.BagRev(cid)
	if err != nil || q.IID == 0 {
		t.Fatal(err, q)
	}
	assert := func(done bool) {
		t.Helper()
		rows, err := db.Holdings(cid)
		if err != nil {
			t.Fatal(err)
		}
		old, plain, bound, logged, bag := 0, 0, 0, 0, 0
		for _, h := range rows {
			if h.Container == BoxBag {
				bag++
			}
			if h.IID == q.IID {
				old++
			}
			if h.Tpl == 2000008 {
				if h.Qty > 999 || h.MaxDur != 0 {
					t.Fatal(h)
				}
				if h.Bind == 1 {
					bound += h.Qty
				} else {
					plain += h.Qty
				}
			}
		}
		if err = db.sql.QueryRow("SELECT COUNT(*) FROM salvage_log WHERE iid=? AND rune2=2000034 AND powder=4 AND bind=1", q.IID).Scan(&logged); err != nil {
			t.Fatal(err)
		}
		d := 0
		if done {
			d = 1
		}
		actual, err := db.BagRev(cid)
		if err != nil || old != 1-d || plain != 1 || bound != 998+d*4 || logged != d || bag != 48 || actual != rev+int64(d) {
			t.Fatalf("done %v old %d plain %d bound %d log %d bag %d revision %d err %v", done, old, plain, bound, logged, bag, actual, err)
		}
	}
	for i := 0; i < 5; i++ {
		bad, who := q, cid
		switch i {
		case 0:
			bad.Revision++
		case 1:
			bad.Powder++
		case 2:
			bad.Slot++
		case 3:
			bad.Bind = 0
		case 4:
			who++
		}
		if _, err = db.Salvage(who, bad); err == nil {
			t.Fatal("accepted stale or invalid preview", i)
		}
	}
	failure := errors.New("rollback")
	db.Hook = func() error { return failure }
	if _, err = db.Salvage(cid, q); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	db.Hook = nil
	assert(false)
	if _, err = db.Salvage(cid, q); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Salvage(cid, q); err == nil {
		t.Fatal("replayed")
	}
	assert(true)
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(root, "next")
	if err != nil {
		t.Fatal(err)
	}
	assert(true)
}
