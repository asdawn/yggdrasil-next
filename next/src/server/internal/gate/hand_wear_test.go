package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func heroFieldFixture(t *testing.T) (*nxConn, *nxConn) {
	t.Helper()
	return heroFieldBagFixture(t, false)
}

func heroFieldBagFixture(t *testing.T, sized bool) (*nxConn, *nxConn) {
	t.Helper()
	s, db, players := mazeFixture(t)
	if sized {
		if err := db.PrepareSatchel(s.pack.Items); err != nil {
			t.Fatal(err)
		}
	}
	acc, err := db.Register("hero_training", nxstore.HashPass("local"))
	if err != nil {
		t.Fatal(err)
	}
	op := []byte("hero-training-01")
	who, err := db.CreatePerson(acc.AID, op, op, nxstore.Person{Name: "Hero", Track: contract.TrackHero, Job: contract.HeroJob, Look: 16, Sex: 2, Level: 1, MapKey: "grassland", Satchel: sized}, 1090001, 1)
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.dir.SelectWithCaps(acc.AID, who.CID, 0, false, 7, contract.SupportedCaps)
	if err != nil || !out.OK {
		t.Fatal(out, err)
	}
	a := &actor{satchel: sized, scene: out.Scene, cid: who.CID, job: contract.HeroJob, sex: 2, level: 1, mapKey: "grassland", zoneKey: "grassland.farm", x: 24, y: 32}
	n := &nxConn{s: s, act: a, conn: 7, aid: acc.AID, offered: contract.SupportedCaps, out: make(chan []byte, 200)}
	n.loadPurse(a.cid)
	n.writeSnapshot()
	a.hp, a.mp = a.maxHP, a.maxMP
	return n, players[0]
}

func TestHeroPresetTrainsOncePerCast(t *testing.T) {
	n, _ := heroFieldFixture(t)
	s, a := n.s, n.act
	rev := a.bagRev
	s.mobs = []night.MobActor{leapMob(25, 32)}
	s.mobs[0].Level = 1
	sendFieldAction(t, n, 1, 9001)
	leapFrame(t, n, wire.MsgCast)
	a.castE = 0
	n.step()
	if len(a.segs) != 1 || a.training.Gear != 2 {
		t.Fatal("first strike", a.training)
	}
	a.segs[0].at = 0
	n.step()
	if a.training != (progress.Training{Level: 1, Job: 2, Gear: 2, Skills: [6]int{2}}) || rev != a.bagRev {
		t.Fatal("second strike or preset wear", a.training, rev, a.bagRev)
	}
	s.mobs[0].HP, a.busyUntil = 1, 0
	sendFieldAction(t, n, 1, 0)
	if a.training != (progress.Training{Level: 2, XP: 110, Job: 4, Gear: 4, Skills: [6]int{2}}) {
		t.Fatal("hero basic kill", a.training)
	}
}

func TestLastPointOfHandWear(t *testing.T) {
	for _, format := range []string{"with training", "without training"} {
		t.Run(format, func(t *testing.T) {
			s, db, p := mazeFixture(t)
			n, viewer := p[0], p[1]
			a := n.act
			if format == "without training" {
				n.offered &^= contract.BitTraining
			}
			tr, err := db.Train(a.cid, progress.Reward{XP: progress.Total(40)})
			if err != nil {
				t.Fatal(err)
			}
			a.setTraining(tr)
			a.x, a.y = 24, 32
			// A greatsword extends a normal hit to two cells. Breaking it
			// must remove both the bonus and the extended reach on the next hit.
			if _, err = db.GiveDrop(a.cid, 1021030, 0, 4, 5); err != nil {
				t.Fatal(err)
			}
			if _, err = db.Relocate(a.cid, 2, nxstore.BoxBag, 0, nxstore.BoxEquip, 1); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 49; i++ {
				if _, err = db.SaveImpact(a.cid, nxstore.FieldImpact{MapKey: a.mapKey, X: a.x, Y: a.y, HP: 500, CampPenalty: true}); err != nil {
					t.Fatal(err)
				}
			}
			for i := 0; i < 19; i++ {
				if _, err = db.Train(a.cid, progress.Reward{Practice: true}); err != nil {
					t.Fatal(err)
				}
			}
			n.loadPurse(a.cid)
			n.writeSnapshot()
			s.fan(n)
			leapFrame(t, viewer, wire.MsgEntity)
			s.mobs = []night.MobActor{leapMob(26, 32)}
			if a.mainTemplate != 1021030 || a.weaponBonus <= 0 || !s.canHit(a, &s.mobs[0], 0) {
				t.Fatal("initial reach", a.mainTemplate, a.weaponBonus)
			}
			rev := a.bagRev
			before, err := db.Training(a.cid)
			if err != nil {
				t.Fatal(err)
			}
			sendFieldAction(t, n, 1, 0)
			leapFrame(t, n, wire.MsgHit)
			first := s.mobs[0].HP
			rows, err := db.Holdings(a.cid)
			if err != nil {
				t.Fatal(err)
			}
			for _, h := range rows {
				if h.Tpl == 1021030 && h.Dur != 0 {
					t.Fatal("not worn", h.Dur)
				}
			}
			if first <= 0 || first >= s.mobs[0].Max || a.bagRev != rev+1 {
				t.Fatal("expected one nonlethal weapon hit", first, a.bagRev, rev)
			}
			if a.training.Gear != before.Gear+1 || a.training.Job != before.Job+1 {
				t.Fatal("last point should train both job and weapon", before, a.training)
			}
			if a.mainTemplate != 0 || a.weaponBonus != 0 || s.canHit(a, &s.mobs[0], 0) {
				t.Errorf("broken main hand retained: template=%d attackBonus=%d reach2=%v", a.mainTemplate, a.weaponBonus, s.canHit(a, &s.mobs[0], 0))
			}
			n.step()
			if len(viewer.out) != 1 {
				t.Errorf("remote weapon did not update: %d rows", len(viewer.out))
			} else {
				row := leapFrame(t, viewer, wire.MsgEntity)
				if row[27].Val != nil || row[28].Val != nil {
					t.Fatal("broken weapon still lit")
				}
			}
			a.swing = night.Swing{}
			sendFieldAction(t, n, 1, 0)
			if second := s.mobs[0].HP; second != first {
				t.Errorf("broken sword reached two cells: %d -> %d", first, second)
			}
			// Reset only the test clock's swing gate. At one cell the
			// actor still has an unarmed attack, with no second wear.
			a.swing = night.Swing{}
			s.mobs[0].X = a.x + 1
			sendFieldAction(t, n, 1, 0)
			if unarmed := first - s.mobs[0].HP; unarmed <= 0 || unarmed >= s.mobs[0].Max-first || a.bagRev != rev+1 {
				t.Fatal("unarmed follow-up", unarmed, a.bagRev, rev)
			}
			if a.training.Gear != before.Gear+1 || a.training.Job != before.Job+2 {
				t.Fatal("unarmed follow-up should only train job", before, a.training)
			}
			if rev, err := db.BagRev(a.cid); err != nil || a.bagRev != rev {
				t.Fatal("wear revision mismatch", rev, a.bagRev, err)
			}
		})
	}
}
