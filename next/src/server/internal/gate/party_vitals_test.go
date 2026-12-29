package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func TestStationaryPartyVitals(t *testing.T) {
	s, db, players := mazeFixture(t)
	n, viewer := players[0], players[1]
	a, b := n.act, viewer.act
	join := func(who *actor, verb byte, peer int64) {
		t.Helper()
		if _, code := s.parties.act(who.cid, who.name, verb, peer); code != 0 {
			t.Fatal("party", code)
		}
	}
	join(a, 1, 0)
	join(a, 2, b.cid)
	join(b, 3, 0)
	eid := uint32(0)
	for i, m := range s.mobs {
		if !m.Elite && m.Level >= 60 && m.Level <= 80 && night.OpenHunt(m.Zone) && !campAt(parentOf(m.Zone), m.X, m.Y) {
			a.mapKey, a.zoneKey, a.x, a.y = parentOf(m.Zone), m.Zone, m.X, m.Y
			training, err := db.Train(a.cid, progress.Reward{XP: progress.Total(m.Level)})
			if err != nil {
				t.Fatal(err)
			}
			a.setTraining(training)
			eid = uint32(i + 1)
			s.mobs[i].HP = 1
			break
		}
	}
	if eid == 0 {
		t.Fatal("missing passive recovery target")
	}
	for _, id := range []int{2100132, 2100131} {
		if _, err := db.GiveDrop(a.cid, id, 0, 0, 0); err != nil {
			t.Fatal(err)
		}
	}
	a.hp = a.maxHP / 3
	n.noteLocked()
	n.writeSnapshot()
	viewer.noteLocked()
	check := func(t *testing.T, want bool) {
		t.Helper()
		// The fixture clock is stopped. Open the next half-second window.
		b.partyNext = 0
		viewer.syncPartyVitals()
		seen := false
		for len(viewer.out) > 0 {
			f, _, err := wire.Decode(<-viewer.out)
			if err != nil {
				t.Fatal(err)
			}
			if f.ID != wire.MsgMember {
				continue
			}
			fs, err := wire.Parse(f.Body)
			if err != nil {
				t.Fatal(err)
			}
			row := wire.FieldMap(fs)
			if cid, _ := qOf(row, 7); cid != a.cid {
				continue
			}
			seen = true
			hp, _ := wire.U32(row[18])
			maxHP, _ := wire.U32(row[19])
			if int(hp) != a.hp || int(maxHP) != a.maxHP {
				t.Fatalf("party %d/%d, actual %d/%d", hp, maxHP, a.hp, a.maxHP)
			}
		}
		if seen != want {
			t.Fatalf("party update=%t, want %t for %d/%d", seen, want, a.hp, a.maxHP)
		}
	}
	check(t, true)
	check(t, false)
	t.Run("recovery", func(t *testing.T) {
		hp, level := a.hp, a.level
		var action wire.Builder
		action.U32(1, a.scene)
		action.U32(2, a.seq+1)
		action.U32(3, 0)
		action.U8(4, 1)
		action.U8(5, 1)
		action.U8(6, 0)
		action.U32(7, 0)
		action.U8(8, 0)
		action.U32(9, eid)
		action.U16(10, 0)
		action.U16(11, 0)
		body, err := action.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		n.onAction(body)
		if s.mobs[eid-1].HP > 0 || a.level != level || a.hp <= hp {
			t.Fatal("expected recovery without levelling", a.level, a.hp, hp)
		}
		check(t, true)
		check(t, false)
	})
	t.Run("charm", func(t *testing.T) {
		n.noteLocked()
		b.partyView = nil
		check(t, true)
		maxHP := a.maxHP
		items, err := db.Holdings(a.cid)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range items {
			if h.Tpl == 2100131 {
				n.onItem(itemMoveRequest(t, a, h, 1, nxstore.BoxBag, 0))
			}
		}
		if a.maxHP != maxHP+45 {
			t.Fatal("charm did not activate", a.maxHP, maxHP)
		}
		check(t, true)
		check(t, false)
	})
	t.Run("ring", func(t *testing.T) {
		hp, limit := a.hp, a.maxHP
		if _, err := db.GiveDrop(a.cid, 1061060, 0, 2, 0); err != nil {
			t.Fatal(err)
		}
		items, err := db.Holdings(a.cid)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range items {
			if h.Tpl == 1061060 {
				n.onItem(itemMoveRequest(t, a, h, 2, nxstore.BoxEquip, 9))
			}
		}
		if a.maxHP != limit+65 || a.hp != hp {
			t.Fatal("ring should raise capacity only", a.hp, a.maxHP)
		}
		check(t, true)
		check(t, false)
	})
	t.Run("healing_without_training_snapshot", func(t *testing.T) {
		n.offered &^= contract.BitTraining
		hp, batch := a.hp, a.batch
		a.rally(102, 1, 2, strikePower{})
		if !n.trainField(progress.Reward{Practice: true, SkillNo: 2}, nil, nil) || a.hp <= hp || a.batch != batch {
			t.Fatal("expected melee heal with no kill or snapshot", a.hp, hp, a.batch, batch)
		}
		check(t, true)
		check(t, false)
	})
}
