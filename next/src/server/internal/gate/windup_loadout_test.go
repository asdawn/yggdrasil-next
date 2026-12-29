package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

// Use the field equipment and inscription operations. Do not edit the
// pending cast after accepting it. The stopped clock advances explicitly.
func TestWindupEquipment(t *testing.T) {
	for _, tc := range []struct {
		name             string
		id               int
		reverse, lowMana bool
	}{
		{"fire loses frost", 201, false, false},
		{"fire gains frost", 201, true, false},
		{"meteor mana short", 203, false, true},
		{"shower loses wind", 302, false, false},
		{"shower gains wind", 302, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db, _ := mazeFixture(t)
			job, sex, start, marked, plain, rune := 2, 1, 1003001, 1003020, 1003080, 2000035
			if tc.id == 302 {
				job, sex, start, marked, plain, rune = 3, 2, 1002001, 1023020, 1023080, 2000031
			}
			acc, err := db.Register("windup", nxstore.HashPass("local"))
			if err != nil {
				t.Fatal(err)
			}
			op := []byte("windup-release01")
			who, err := db.CreatePerson(acc.AID, op, op, nxstore.Person{Name: "Windup", Track: contract.TrackNormal, Job: job, Sex: sex, Level: 1, Look: 1, MapKey: "royalia"}, start, 1)
			if err != nil {
				t.Fatal(err)
			}
			out, err := s.dir.Select(acc.AID, who.CID, 0, false, 7)
			if err != nil || !out.OK {
				t.Fatal(out, err)
			}
			a := &actor{scene: out.Scene, cid: who.CID, job: job, sex: sex, level: 1, mapKey: "royalia", zoneKey: "royalia.city", x: 27, y: 35}
			n := &nxConn{s: s, act: a, conn: 7, aid: acc.AID, offered: contract.SupportedCaps, out: make(chan []byte, 500)}
			tr, err := db.Train(a.cid, progress.Reward{XP: progress.Total(80)})
			if err != nil {
				t.Fatal(err)
			}
			a.setTraining(tr)
			a.hunt.Book2, a.hunt.Book3 = true, true
			if _, _, err = db.GrantCoin(a.cid, 10000); err != nil {
				t.Fatal(err)
			}
			for _, tpl := range []int{marked, plain, rune, rune + 1, nxstore.RunePowder, nxstore.RunePowder} {
				grade := 0
				if tpl == marked || tpl == plain {
					grade = 1
				}
				if _, err = db.GiveDrop(a.cid, tpl, 0, grade, 0); err != nil {
					t.Fatal(err)
				}
			}
			n.loadPurse(a.cid)
			n.writeSnapshot()
			find := func(tpl int) nxstore.Holding {
				t.Helper()
				rows, err := db.Holdings(a.cid)
				if err != nil {
					t.Fatal(err)
				}
				for _, h := range rows {
					if h.Tpl == tpl {
						return h
					}
				}
				t.Fatal("missing", tpl)
				return nxstore.Holding{}
			}
			wear := func(tpl int) {
				t.Helper()
				n.onItem(itemMoveRequest(t, a, find(tpl), 2, nxstore.BoxEquip, 1))
				if a.mainTemplate != tpl {
					t.Fatal("failed hand change", tpl, a.mainTemplate)
				}
			}
			wear(marked)
			for _, part := range []int{rune, rune + 1} {
				n.onItem(itemTargetRequest(t, a, find(part), 11, nxstore.BoxEquip, 1, find(marked)))
			}
			if !a.runes.ordered(rune) {
				t.Fatal("missing inscription", a.runes)
			}
			previous, current := marked, plain
			if tc.reverse {
				previous, current = plain, marked
				wear(previous)
			}
			a.mapKey, a.zoneKey, a.x, a.y = "grassland", "grassland.farm", 24, 32
			a.hp, a.mp = a.maxHP, a.maxMP
			row, _ := night.SkillOf(tc.id)
			if tc.lowMana {
				a.mp = a.skillCost(row)
			}
			s.mobs = []night.MobActor{leapMob(25, 32)}
			sendFieldAction(t, n, 1, uint32(tc.id))
			leapFrame(t, n, wire.MsgCast)
			at := a.castE
			beforeCost, beforeCD, beforeCoeff := a.castCost, a.castCD, a.castCoeff
			wear(current)
			if !a.casting || a.castE != at {
				t.Fatal("replaced cast")
			}
			expected := a.empowered(row)
			cost := a.skillCost(expected)
			if tc.id == 302 && expected.CD == beforeCD || tc.id == 201 && expected.Coeff == beforeCoeff || tc.lowMana && cost <= a.mp {
				t.Fatal("missing change to release conditions", beforeCost, beforeCD, beforeCoeff, cost, expected.CD, expected.Coeff)
			}
			mana, hp := a.mp, s.mobs[0].HP
			attack, _ := a.attack()
			if tc.id == 302 {
				// A repeat click before release must report the new cooldown
				// while leaving the original centre and release tick intact.
				now := at - 1
				fs, err := wire.Parse(n.combatReject(a.seq+1, 302, 1, contract.CodeBusy, now))
				if err != nil {
					t.Fatal(err)
				}
				wait, ok := wire.U16(wire.FieldMap(fs)[13])
				if !ok || int(wait) != 1+expected.CD {
					t.Fatal("stale cast estimate", wait, expected.CD)
				}
			}
			hits, _ := n.stepCastLocked(at)
			t.Logf("press %d cost=%d cd=%d coeff=%d, release %d cost=%d cd=%d coeff=%d, paid=%d cd=%d coeff=%d",
				previous, beforeCost, beforeCD, beforeCoeff, current, cost, expected.CD, expected.Coeff, mana-a.mp, max(0, a.castNext-at), a.castCoeff)
			if tc.lowMana {
				if len(hits) != 1 || hits[0].id != wire.MsgReject || a.casting || a.castNext != 0 || a.busyUntil != 0 ||
					a.mp != mana || len(a.segs) > 0 || a.training != tr || find(previous).Dur != 1000 || find(current).Dur != 1000 {
					t.Fatal("invalid commitment", len(hits), a.mp, a.castNext, a.busyUntil, len(a.segs))
				}
				fs, err := wire.Parse(hits[0].body)
				if err != nil {
					t.Fatal(err)
				}
				f := wire.FieldMap(fs)
				seq, _ := wire.U32(f[1])
				code, _ := wire.U16(f[3])
				if code != contract.CodeUnmet || seq != a.castSeq {
					t.Fatal("rejection", seq, code)
				}
				return
			}
			if a.mp != mana-cost || a.castNext != at+expected.CD || a.castCoeff != expected.Coeff || a.castCost != cost ||
				a.castCD != expected.CD || a.busyUntil != at+row.Rec {
				t.Fatal("retained press-time skill")
			}
			crit := night.Basis(a.cid, 1, at, "crit") < 1000+a.runes.hit
			dmg := night.Strike(attack, expected.Coeff, s.mobs[0].Armor, a.level, night.B, crit, false, false)
			if got := hp - s.mobs[0].HP; got != dmg || find(previous).Dur != 1000 || find(current).Dur != 999 {
				t.Fatal("power or wear", got, dmg, find(previous), find(current))
			}
			if tc.id == 302 {
				if len(a.segs) != 2 {
					t.Fatal("volley", len(a.segs))
				}
				wear(previous)
				for _, seg := range a.segs {
					if seg.power.attack != attack || seg.power.hands[0] != find(current).IID || seg.coeff != expected.Coeff {
						t.Fatal("post-release swap", seg)
					}
					n.stepCastLocked(seg.at)
				}
				if a.castNext != at+expected.CD || len(a.segs) > 0 || find(current).Dur != 999 || find(previous).Dur != 1000 {
					t.Fatal("late segment changed cost, cd or wear")
				}
			}
		})
	}
}
