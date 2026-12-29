package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
)

func TestSpineBowLegacyAndRate(t *testing.T) {
	a := &actor{job: 3, sex: 2, level: 40}
	h := nxstore.Holding{Tpl: 1074040, Container: nxstore.BoxEquip, Slot: 1, Bind: nxstore.BindStarter, Dur: 1000, MaxDur: 1000}
	for _, grade := range []int{0, 1} {
		h.Grade = grade
		h.Plus = 0
		if got := equippedBonus(a, []nxstore.Holding{h}); got != 120 {
			t.Fatal("bound", grade, got)
		}
		h.Plus = 1
		if got := equippedBonus(a, []nxstore.Holding{h}); got != 123 {
			t.Fatal("upgraded", grade, got)
		}
		h.Dur = 0
		if got := equippedBonus(a, []nxstore.Holding{h}); got != 0 {
			t.Fatal("broken", grade, got)
		}
		h.Dur = 1000
	}
	h.Tpl, h.Grade, h.Plus = 1002001, 0, 0
	if equippedBonus(a, []nxstore.Holding{h}) != 0 {
		t.Fatal("starter got field bonus")
	}
	for _, elite := range []bool{false, true} {
		count := 0
		for value := 0; value < night.B; value++ {
			items := regionLoot("frostvalley.foot", 3, 40, 45, elite, func(string) int { return value })
			for _, item := range items {
				if item.Tpl == 1074040 {
					count++
					if item.Grade != 1 || item.Bind != 0 || item.Plus != 0 {
						t.Fatal("drop", item)
					}
				}
			}
		}
		if elite && count != 800 || !elite && count != 0 {
			t.Fatal("drop rate", elite, count)
		}
	}
}

func TestSpineBowAtCounter(t *testing.T) {
	s, db, _ := mazeFixture(t)
	acc, err := db.Register("mountain", nxstore.HashPass("test"))
	if err != nil {
		t.Fatal(err)
	}
	op := make([]byte, 16)
	op[0] = 7
	who, err := db.CreatePerson(acc.AID, op, op, nxstore.Person{Name: "mountain", Track: contract.TrackNormal, Look: 3, Sex: 2, Job: 3, Level: 1, MapKey: "royalia"}, 1002001, 1)
	if err != nil {
		t.Fatal(err)
	}
	cid := who.CID
	if _, err = db.Train(cid, progress.Reward{XP: progress.Total(40)}); err != nil {
		t.Fatal(err)
	}
	if err = db.SavePlace(cid, "royalia", 69, 40, 0, 0); err != nil {
		t.Fatal(err)
	}
	if _, _, err = db.GrantCoin(cid, 2600); err != nil {
		t.Fatal(err)
	}
	out, err := s.dir.Select(acc.AID, cid, 0, false, 3)
	if err != nil || !out.OK {
		t.Fatal("select", err, out)
	}
	n := &nxConn{s: s, aid: acc.AID, conn: 3, offered: contract.SupportedCaps, out: make(chan []byte, 2000)}
	s.conns[3] = n
	n.beginPlay(out)
	n.mu.Lock()
	n.stopTickLocked()
	n.mu.Unlock()
	a := n.act
	if a.level != 40 || a.job != 3 || !a.atVault() {
		t.Fatal("expected level 40 archer at vault", a.x, a.y, a.level)
	}
	// Find an actual field reward. Do not construct a white item by hand.
	var bow night.Grant
	hunter := &actor{cid: cid, job: 3, sex: 2, level: 40, zoneKey: "frostvalley.foot"}
	for tick := 1; tick <= 500 && bow.Tpl == 0; tick++ {
		_, items := fieldRewards(hunter, 45, true, 1, tick)
		for _, g := range items {
			if g.Tpl == 1074040 {
				bow = g
				break
			}
		}
	}
	if bow.Tpl == 0 {
		t.Fatal("missing regional bow")
	}
	if bow.Grade != 1 || bow.Bind != 0 || bow.Plus != 0 {
		t.Error("unexpected drop", bow)
	}
	if _, err = db.GiveDrop(cid, bow.Tpl, bow.Bind, bow.Grade, bow.Plus); err != nil {
		t.Fatal(err)
	}
	for _, tpl := range []int{2000031, 2000032, 2000008, 2000008, nxstore.GemLife} {
		if _, err = db.GiveDrop(cid, tpl, 0, 0, 0); err != nil {
			t.Fatal(err)
		}
	}
	get := func(tpl int) nxstore.Holding {
		t.Helper()
		rows, err := db.Holdings(cid)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range rows {
			if h.Tpl == tpl {
				return h
			}
		}
		t.Fatalf("missing item %d", tpl)
		return nxstore.Holding{}
	}
	first := get(bow.Tpl)
	n.onItem(itemMoveRequest(t, a, first, 2, nxstore.BoxEquip, 2))
	if get(bow.Tpl) != first {
		t.Fatal("rejected equip bound the bow")
	}
	n.onItem(itemMoveRequest(t, a, first, 8, nxstore.BoxShared, 0))
	unbound, err := db.VaultItems(cid)
	if err != nil || len(unbound) != 1 || unbound[0].Container != nxstore.BoxShared || unbound[0].Bind != 0 {
		t.Fatal("unworn bow cannot be shared", err, unbound)
	}
	n.onItem(itemMoveRequest(t, a, unbound[0], 9, nxstore.BoxBag, 0))
	if retrieved := get(bow.Tpl); retrieved.IID != first.IID || retrieved.Bind != 0 {
		t.Fatal("withdrawal changed owner binding", retrieved)
	} else {
		first = retrieved
	}
	n.onItem(itemMoveRequest(t, a, first, 2, nxstore.BoxEquip, 1))
	w := get(bow.Tpl)
	start, ok := a.attack()
	if w.IID != first.IID || w.Bind != nxstore.BindStarter || !ok || a.weaponBonus != 120 || a.mainTemplate != w.Tpl || w.Container != nxstore.BoxEquip {
		t.Error("equip", w, "bonus", a.weaponBonus, "attack", start)
	}
	for i, tpl := range []int{2000031, 2000032} {
		before := w
		q := itemTargetRequest(t, a, get(tpl), 11, nxstore.BoxEquip, 1, w)
		n.onItem(q)
		w = get(bow.Tpl)
		attack, _ := a.attack()
		if w.Rev != before.Rev+1 || a.weaponBonus != 120 || attack != start || w.Rune1 != 2000031 || i == 1 && (w.Rune2 != 2000032 || !a.runes.ordered(2000031)) || a.coins != int64(1300*(1-i)) {
			t.Error("engrave", w, "bonus", a.weaponBonus, "attack", start, "->", attack, "wallet", a.coins)
		}
		n.onItem(q)
		if get(bow.Tpl) != w || a.coins != int64(1300*(1-i)) {
			t.Fatal("replayed etch")
		}
	}
	n.onItem(itemTargetRequest(t, a, get(nxstore.GemLife), 14, nxstore.BoxEquip, 1, w))
	w = get(bow.Tpl)
	attack, _ := a.attack()
	t.Log("drop", bow, "attack", start, "->", attack, "bonus", a.weaponBonus)
	if w.Plus != 1 || a.weaponBonus != 123 || attack != start+3 {
		t.Error("upgrade", w, start, attack, a.weaponBonus)
	}
	n.onItem(itemMoveRequest(t, a, w, 3, nxstore.BoxBag, 0))
	saved := get(bow.Tpl)
	n.onItem(itemMoveRequest(t, a, saved, 8, nxstore.BoxShared, 0))
	if got := get(bow.Tpl); got != saved {
		t.Fatal("bound bow moved into shared page", got)
	}
	n.onItem(itemMoveRequest(t, a, saved, 8, nxstore.BoxPersonal, 0))
	held, err := db.VaultItems(cid)
	if err != nil || len(held) != 1 || held[0].Container != nxstore.BoxPersonal {
		t.Fatal("personal vault", err, held)
	}
	n.onItem(itemMoveRequest(t, a, held[0], 9, nxstore.BoxBag, 0))
	got := get(bow.Tpl)
	saved.Slot, saved.Rev = got.Slot, saved.Rev+2
	if got != saved {
		t.Fatal("changed bow during storage", saved, got)
	}
}
