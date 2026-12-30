package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func TestEquipCatalog(t *testing.T) {
	for _, id := range []int{1065001, 1075001, 1061000, 1011201, 1099999} {
		for slot := 1; slot <= 11; slot++ {
			if canEquip(id, 1, 200, slot) {
				t.Fatalf("unknown template %d in slot %d", id, slot)
			}
		}
	}
	for _, it := range atlasPack(t).Items {
		required := it.Job
		switch it.ID / 1000 {
		case 1006, 1016:
			// Reserved school in 物品表.md. Its old TOML records use mage.
			required = 6
		case 1090:
			// The hero preset is issued as a unit and cannot be transferred.
			required = 90
		}
		for job := 1; job <= 6; job++ {
			for slot := 1; slot <= 11; slot++ {
				want := it.Kind == 1 && (slot == it.Slot || slot == it.AltSlot) && (required == 0 || job == required)
				if got := canEquip(it.ID, job, 200, slot); got != want {
					t.Fatalf("%s job %d slot %d equip=%t, want %t", it.Key, job, slot, got, want)
				}
				if want && (!canEquip(it.ID, job, it.ReqLv, slot) || canEquip(it.ID, job, it.ReqLv-1, slot)) {
					t.Fatalf("%s job %d slot %d level threshold %d", it.Key, job, slot, it.ReqLv)
				}
			}
		}
	}
}

func TestEquipFromBag(t *testing.T) {
	_, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	issue := func(tpl int) nxstore.Holding {
		t.Helper()
		if _, err := db.GiveDrop(a.cid, tpl, 0, 0, 0); err != nil {
			t.Fatal(err)
		}
		items, err := db.Holdings(a.cid)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range items {
			if h.Container == nxstore.BoxBag && h.Tpl == tpl {
				return h
			}
		}
		t.Fatalf("missing item %d", tpl)
		return nxstore.Holding{}
	}
	wear := func(h nxstore.Holding, target int, want bool) {
		t.Helper()
		rev := a.bagRev
		n.onItem(itemMoveRequest(t, a, h, 2, nxstore.BoxEquip, target))
		got, ok := n.holding(h.IID)
		if !ok || want && (got.Container != nxstore.BoxEquip || got.Slot != target || got.Rev != h.Rev+1) ||
			!want && (got != h || rev != a.bagRev) {
			t.Fatalf("equip %d -> %d, want %t, got %+v", h.Tpl, target, want, got)
		}
		var code uint16
		for len(n.out) > 0 {
			f, _, err := wire.Decode(<-n.out)
			if err != nil {
				t.Fatal(err)
			}
			if f.ID == wire.MsgReject {
				fs, err := wire.Parse(f.Body)
				if err != nil {
					t.Fatal(err)
				}
				code, _ = wire.U16(wire.FieldMap(fs)[3])
			}
		}
		if want && code != 0 || !want && code != contract.CodeUnmet {
			t.Fatalf("equip %d -> %d, reject %d", h.Tpl, target, code)
		}
	}
	wear(issue(2100001), 2, false)
	wear(issue(2000003), 8, false)
	wear(issue(2200012), 10, false)
	wear(issue(1012010), 2, false)
	shield := issue(1011011)
	wear(shield, 2, false)
	a.level++
	wear(shield, 2, true)
	wear(issue(1061001), 8, true)
	ring := issue(1061002)
	wear(ring, 10, false)
	wear(ring, 9, true)
	bow := issue(1002011)
	wear(bow, 1, false)
	a.training.Noa = progress.Jobless
	wear(bow, 1, true)
	cur, ok := n.holding(shield.IID)
	if !ok || cur.Container != nxstore.BoxBag || cur.Rev != shield.Rev+2 {
		t.Fatal("foreign bow should stow the old shield", cur)
	}
	wear(cur, 2, false)
	wear(issue(1012011), 2, false)
}

func TestHeroBoundOutfit(t *testing.T) {
	_, db, players := mazeFixture(t)
	op := make([]byte, 16)
	op[0] = 16
	hero, err := db.CreatePerson(players[0].aid, op, op, nxstore.Person{Name: "hero", Track: contract.TrackHero,
		Look: 16, Job: 90, Sex: 2, Level: 1, MapKey: "royalia"}, 1090001, 1)
	if err != nil {
		t.Fatal(err)
	}
	items, err := db.Holdings(hero.CID)
	if err != nil || len(items) != 3 {
		t.Fatal(items, err)
	}
	for _, h := range items {
		if h.Container != nxstore.BoxEquip || h.Bind != nxstore.BindStarter ||
			h.Tpl != map[int]int{1: 1090001, 4: 1090002, 11: 1090003}[h.Slot] {
			t.Fatal("hero outfit", h)
		}
		if _, err := db.MoveItem(hero.CID, nxstore.ItemMove{Verb: 3, From: nxstore.BoxEquip, Slot: h.Slot,
			To: nxstore.BoxBag, IID: h.IID, Revision: h.Rev}); err != nil {
			t.Fatal("hero can put gear away", h.Tpl, err)
		}
		bag, err := db.Holdings(hero.CID)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, row := range bag {
			if row.IID != h.IID {
				continue
			}
			found = true
			if row.Container != nxstore.BoxBag || row.Bind != nxstore.BindStarter {
				t.Fatal(row)
			}
			if _, err := db.MoveItem(hero.CID, nxstore.ItemMove{Verb: 2, From: nxstore.BoxBag, Slot: row.Slot, To: nxstore.BoxEquip, Target: h.Slot, IID: row.IID, Revision: row.Rev, Wearer: &nxstore.Wearer{Job: 90, Level: 1}}); err != nil {
				t.Fatal(err)
			}
		}
		if !found {
			t.Fatal("lost starter gear")
		}
	}
}
