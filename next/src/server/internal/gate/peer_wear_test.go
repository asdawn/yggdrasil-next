package gate

import (
	"testing"

	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func mendPeerRequest(a *actor, h nxstore.Holding) []byte {
	var b wire.Builder
	b.U32(1, 92)
	b.U32(2, a.scene)
	b.U8(3, 3)
	b.U32(4, smithNPC)
	b.Q(5, h.IID)
	b.Q(7, h.Rev)
	b.U32(9, 1)
	b.U32(10, 0)
	b.Q(11, 0)
	b.Q(13, 0)
	body, _ := b.Bytes()
	return body
}

func TestPeerTowerReturn(t *testing.T) {
	s, _, players := mazeFixture(t)
	n, viewer := players[0], players[1]
	a := n.act
	a.mapKey, viewer.act.mapKey = "tower", "tower"
	a.changeFloor(0)
	n.noteLocked()
	n.writeSnapshot()
	s.fan(n)
	leapFrame(t, viewer, wire.MsgEntity)
	if code := n.towerAction(10); code != 0 {
		t.Fatal("tower entry", code)
	}
	s.fan(n)
	gone := leapFrame(t, viewer, wire.MsgEntity)
	if kind, _ := u8(gone[8]); kind != 0 || gone[11].Val != nil {
		t.Fatal("tower floor visible to camp")
	}
	n.step()
	n.hurt(1)
	n.step()
	if len(viewer.out) != 0 {
		t.Fatal("private tick broadcast to camp")
	}
	n.hurt(a.maxHP * 10)
	n.step()
	if a.climb != nil || len(viewer.out) != 1 {
		t.Fatal("missing tower return", len(viewer.out))
	}
	row := leapFrame(t, viewer, wire.MsgEntity)
	x, _ := wire.U16(row[11])
	y, _ := wire.U16(row[12])
	if kind, _ := u8(row[8]); kind != 1 || x != 48*4+2 || y != 32*4+2 {
		t.Fatal("wrong camp position", x, y)
	}
}

func TestPeerStationaryWearAndMend(t *testing.T) {
	s, db, players := mazeFixture(t)
	n, viewer := players[0], players[1]
	a := n.act
	tr, err := db.Train(a.cid, progress.Reward{XP: progress.Total(40)})
	if err != nil {
		t.Fatal(err)
	}
	a.setTraining(tr)
	a.x, a.y = 24, 32
	if _, _, err = db.GrantCoin(a.cid, 200000); err != nil {
		t.Fatal(err)
	}
	for i, tpl := range []int{1001030, 1042030} {
		if _, err = db.GiveDrop(a.cid, tpl, 0, 4, 5+i); err != nil {
			t.Fatal(err)
		}
		if _, err = db.Relocate(a.cid, 2, nxstore.BoxBag, i, nxstore.BoxEquip, 1+3*i); err != nil {
			t.Fatal(err)
		}
	}
	// Lose 47 x 2% on equipped gear and one more point per hit on the
	// only armour slot. Next return breaks the chest, then the sword.
	for i := 0; i < 47; i++ {
		if _, err = db.SaveImpact(a.cid, nxstore.FieldImpact{MapKey: a.mapKey, X: a.x, Y: a.y, HP: 500, CampPenalty: true}); err != nil {
			t.Fatal(err)
		}
	}
	n.loadPurse(a.cid)
	n.writeSnapshot()
	s.fan(n)
	receive := func(where string, grade, hand, chest byte) {
		t.Helper()
		if len(viewer.out) != 1 {
			t.Errorf("%s: expected one peer row, got %d", where, len(viewer.out))
			if len(viewer.out) == 0 {
				return
			}
		}
		f := leapFrame(t, viewer, wire.MsgEntity)
		x, _ := wire.U16(f[11])
		y, _ := wire.U16(f[12])
		g, _ := u8(f[27])
		p, _ := u8(f[28])
		c, _ := u8(f[30])
		if int(x) != a.x*4+2 || int(y) != a.y*4+2 || g != grade || p != hand || c != chest {
			t.Errorf("%s: expected (%d,%d) %d/%d/%d got (%d,%d) %d/%d/%d", where, a.x, a.y, grade, hand, chest, x, y, g, p, c)
		}
		n.step()
		if len(viewer.out) != 0 {
			t.Fatal("redundant idle broadcast", where)
		}
	}
	receive("equipped", 4, 5, 6)
	a.stepTicks, a.stepOffset = 4, 160
	strike := func() int {
		t.Helper()
		s.mobs = []night.MobActor{leapMob(a.x+1, a.y)}
		h := s.strikeOne(a, night.B, 0, false, 1)
		if h.dmg <= 0 {
			t.Fatal("no direct strike")
		}
		return h.dmg
	}
	// Compare an identical physical hit with and without the chest.
	incoming := func() int { return night.Strike(400, night.B, a.arm, a.level, night.B, false, false, false) }
	normal, armoured := strike(), incoming()
	n.hurt(1)
	n.step()
	if len(viewer.out) != 0 {
		t.Fatal("ordinary damage fanned out to strangers")
	}
	n.hurt(a.maxHP * 10)
	if a.x != 8 || a.y != 32 || a.gearArmour != 0 || a.mainTemplate == 0 || a.stepTicks != 0 || a.stepOffset != 0 {
		t.Fatal("first return", a.x, a.y, a.gearArmour, a.mainTemplate)
	}
	unarmoured := incoming()
	if unarmoured <= armoured {
		t.Fatal("broken chest still protects", unarmoured, armoured)
	}
	n.step()
	receive("return and broken chest", 4, 5, 0)
	for i := 0; i < 2; i++ {
		a.x, a.y = 24, 32
		n.noteLocked()
		s.fan(n)
		receive("back in field", 4, 5, 0)
		n.hurt(a.maxHP * 10)
		n.step()
		if i == 0 {
			receive("return only", 4, 5, 0)
		} else {
			receive("broken sword", 0, 0, 0)
		}
	}
	a.x, a.y = 24, 32
	broken := strike()
	if broken >= normal || a.mainTemplate != 0 || a.weaponBonus != 0 {
		t.Fatal("broken sword still active", normal, broken, a.weaponBonus)
	}
	a.mapKey, a.zoneKey, a.x, a.y = "royalia", "royalia.city", 27, 35
	viewer.act.mapKey = a.mapKey
	n.noteLocked()
	s.fan(n)
	receive("at smith", 0, 0, 0)
	repair := func(slot int) {
		t.Helper()
		rows, err := db.Holdings(a.cid)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range rows {
			if h.Container != nxstore.BoxEquip || h.Slot != slot {
				continue
			}
			if h.Dur != 0 {
				t.Fatal("not broken", h)
			}
			n.onPrice(mendPeerRequest(a, h))
			leapFrame(t, n, wire.MsgQuote)
			cost, ok := repairFee(h)
			before := a.coins
			if !ok || cost <= 0 || cost != a.quoteTotal {
				t.Fatal("price", a.quoteTotal, cost)
			}
			n.onConfirm(forgeAccept(a))
			if a.coins != before-cost {
				t.Fatal("payment", a.coins, before, cost)
			}
			n.step()
			return
		}
		t.Fatal("missing gear", slot)
	}
	repair(1)
	receive("sword repaired", 4, 5, 0)
	repair(4)
	receive("chest repaired", 4, 5, 6)
	a.mapKey, a.zoneKey, a.x, a.y = "grassland", "grassland.farm", 24, 32
	if now := strike(); now != normal || incoming() != armoured {
		t.Fatal("repair did not restore combat stats", normal, now, armoured, incoming())
	}
	t.Logf("Lv40 vs identical target: hit %d -> %d -> %d; incoming %d -> %d -> %d; coins %d", normal, broken, normal, armoured, unarmoured, armoured, a.coins)
}
