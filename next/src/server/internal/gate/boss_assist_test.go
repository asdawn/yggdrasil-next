package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/wire"
)

func sendFieldAction(t *testing.T, n *nxConn, eid, skill uint32) {
	t.Helper()
	a := n.act
	var b wire.Builder
	b.U32(1, a.scene)
	b.U32(2, a.seq+1)
	b.U32(3, 0)
	b.U8(4, 1)
	b.U8(5, 1)
	b.U8(6, 0)
	b.U32(7, skill)
	b.U8(8, 0)
	b.U32(9, eid)
	b.U16(10, 0)
	b.U16(11, 0)
	body, err := b.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	n.onAction(body)
}

func attackBoss(t *testing.T, n *nxConn, eid, skill uint32) {
	t.Helper()
	sendFieldAction(t, n, eid, skill)
	a := n.act
	if skill != 0 {
		if !a.casting {
			t.Fatal("skill rejected")
		}
		a.castE = int(n.s.cap.Tick()) // stopped fixture clock
		n.step()
	}
}

func TestBossAssist(t *testing.T) {
	s, db, players := mazeFixture(t)
	killer, helper := players[0], players[1]
	a, b := killer.act, helper.act
	for _, n := range players {
		tr, err := db.Train(n.act.cid, progress.Reward{XP: progress.Total(180)})
		if err != nil {
			t.Fatal(err)
		}
		n.act.setTraining(tr)
		n.act.hunt.Beasts, n.act.hunt.Fangs = 17, 9
		n.act.hunt.Book2, n.act.hunt.Choice = true, "move"
		n.act.advances = 16 | 256
		n.saveTrail()
	}
	want, kills := 0, 0
	for i := range s.mobs {
		m := &s.mobs[i]
		if !m.WorldBoss || bossSeal(m.Zone) == 0 {
			continue
		}
		t.Run(m.Zone, func(t *testing.T) {
			for _, n := range players {
				p := n.act
				p.mapKey, p.zoneKey, p.x, p.y = parentOf(m.Zone), m.Zone, m.X, m.Y
				p.swing, p.busyUntil, p.castNext = night.Swing{}, 0, 0
				n.noteLocked()
			}
			eid := uint32(i + 1)
			m.HP = 100000
			attackBoss(t, helper, eid, 0)
			if m.HP == 100000 || m.HP <= 0 {
				t.Fatal("missing assist", m.HP)
			}
			for len(helper.out) != 0 {
				<-helper.out
			}
			m.HP = 1
			before := len(s.ground)
			attackBoss(t, killer, eid, uint32(kills%2)*101)
			kills++
			want |= bossSeal(m.Zone)
			if m.HP != 0 || int(a.honours()) != want || int(b.honours()) != want {
				t.Fatal("missing proof", m.HP, a.honours(), b.honours(), want)
			}
			var seals, plans int
			for _, g := range s.ground[before:] {
				if g.Tpl == 2000004 {
					seals++
				}
				if g.Tpl == 2000011 {
					plans++
				}
				// Only milestone gear and the killer's own coin pile
				// follow the finishing blow. One public boss has one loot set.
				owner := b.cid
				if g.Coin > 0 || (a.hunt.Beasts == 20 && g.Tpl >= 1001001 && g.Tpl < 1090000) {
					owner = a.cid
				}
				if g.Owner != owner {
					t.Fatal("wrong drop owner", g, owner)
				}
			}
			if seals != 1 || (m.Zone == "wasteland.throne" && plans != 1) || (m.Zone != "wasteland.throne" && plans != 0) {
				t.Fatal("expected one set of boss loot", seals, plans)
			}
			sent := false
			for len(helper.out) > 0 {
				f, _, err := wire.Decode(<-helper.out)
				if err != nil {
					t.Fatal(err)
				}
				if f.ID == wire.MsgSelf {
					fs, _ := wire.Parse(f.Body)
					mark, ok := u8(wire.FieldMap(fs)[59])
					sent = ok && int(mark) == want
				}
			}
			if !sent {
				t.Fatal("missing updated helper snapshot")
			}
			b.advances = 0
			helper.loadTrail()
			if int(b.honours()) != want || b.knows(106) != (want&4 != 0) || b.hunt.Beasts != 17 || b.hunt.Fangs != 9 || b.hunt.Choice != "move" || b.checkpoint() != 10 {
				t.Fatal("wrong persisted trail", b.advances, b.hunt)
			}
			// Replaying a delivery must not refresh or pay any rewards again.
			beforeBatch := b.batch
			s.refreshContributors(killSide{proofs: map[int64]int{b.cid: want << honoursShift}})
			if b.batch != beforeBatch || len(helper.out) != 0 {
				t.Fatal("duplicate progress")
			}
			if progress.FieldXP(a.level, m.Level, true) == 0 {
				// A real second kill with no shared XP must not resend the proof.
				a.swing, b.swing, a.busyUntil = night.Swing{}, night.Swing{}, 0
				m.HP = 100000
				attackBoss(t, helper, eid, 0)
				m.HP = 1
				beforeBatch = b.batch
				attackBoss(t, killer, eid, 0)
				if m.HP != 0 || b.batch != beforeBatch || int(b.honours()) != want {
					t.Fatal("repeat kill changed progress", m.HP, b.batch, beforeBatch)
				}
			}
		})
	}
	if kills != 5 || want != 31 {
		t.Fatal("incomplete boss coverage", kills, want)
	}
}

func joinBossParty(t *testing.T, s *NxServer, a, b *actor) {
	t.Helper()
	for _, j := range []struct {
		who  *actor
		verb byte
		peer int64
	}{{a, 1, 0}, {a, 2, b.cid}, {b, 3, 0}} {
		if _, code := s.parties.act(j.who.cid, j.who.name, j.verb, j.peer); code != 0 {
			t.Fatal("party", code)
		}
	}
}

func TestBossAssistWindow(t *testing.T) {
	s, db, players := mazeFixture(t)
	killer, helper := players[0], players[1]
	a, b := killer.act, helper.act
	if err := s.dir.AddBossProof(helper.aid, b.cid, killer.conn, 32); err == nil {
		t.Fatal("stale connection changed progress")
	}
	if _, _, _, kit, err := db.Trail(b.cid); err != nil || kit != 0 {
		t.Fatal("unexpected proof", kit, err)
	}
	joinBossParty(t, s, a, b)
	for i, m := range s.mobs {
		if !m.WorldBoss || m.Zone != "sands.temple" {
			continue
		}
		a.mapKey, a.zoneKey = parentOf(m.Zone), m.Zone
		for _, tc := range []struct {
			label string
			ticks int
			want  bool
		}{{"same party spectator", -1, false}, {"two seconds", 2 * contract.TickHz, true}, {"expired", 2*contract.TickHz + 1, false}, {"other map", 1, false}, {"other zone", 1, false}, {"down", 1, false}} {
			t.Run(tc.label, func(t *testing.T) {
				b.mapKey, b.x, b.y, b.hp = a.mapKey, m.X, m.Y, b.maxHP
				if tc.ticks >= 0 {
					s.recordHit(i, b, uint64(100-tc.ticks), false)
				}
				switch tc.label {
				case "other map":
					b.mapKey = "grassland"
				case "other zone":
					b.x, b.y = 0, 0
				case "down":
					b.hp = 0
				}
				helper.noteLocked()
				h := landHit{elite: true, eid: uint32(i + 1), level: m.Level, mx: m.X, my: m.Y, hits: s.recordHit(i, a, 100, true)}
				if got := killer.payKill(h).proofs[b.cid]; (got != 0) != tc.want {
					t.Fatal("wrong assist eligibility", got, b.mapKey, zoneAt(b.mapKey, b.x, b.y))
				}
			})
		}
		return
	}
	t.Fatal("missing guardian")
}

func TestBossAssistCadence(t *testing.T) {
	// Deliberately serialize a dodge after the entire PC auto-attack timer
	// (including its 50 ms margin), even though players can overlap them.
	path, ok := sampleLine(0, 0, 1, 1, 0, nil, func(int, int, int, int) bool { return true })
	if !ok || len(path) != 1 {
		t.Fatal(path)
	}
	s, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.walking = true
	speed := s.moveRate(a)
	step := (path[0].cost + speed - 1) / speed
	slowest := 0
	for _, tpl := range []int{0, 1004001, 1005001, 1021001, 1022001, 1023001, 1074040} {
		period, _ := night.BasicProfile(tpl)
		slowest = max(slowest, period)
		if period+1+step > 2*contract.TickHz {
			t.Fatal("ordinary dodge exceeds contribution window", tpl, period, step)
		}
	}
	a.hp = 1
	a.swing.BeginWeapon(int(s.cap.Tick()), slowest)
	before := a.swing
	if _, err := db.GiveDrop(a.cid, 2100001, 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	items, err := db.Holdings(a.cid)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range items {
		if h.Tpl == 2100001 {
			drinkHeld(t, n, h, 1, h.Rev)
			break
		}
	}
	if a.hp <= 1 || a.swing != before {
		t.Fatal("potion delayed the next attack", a.hp, before, a.swing)
	}
	t.Logf("slowest basic + PC margin + one diagonal walk = %d + 1 + %d = %d ticks", slowest, step, slowest+1+step)
	for _, job := range []int{1, 2, 3, 4, 5, 6, 90} {
		var gaps []int
		for i := 1; i <= 6; i++ {
			skill, ok := night.SkillOf(job*100 + i)
			if !ok || skill.Coeff == 0 || len(skill.Segs) == 0 {
				continue
			}
			// Minimum gap from last to first hit when repeating only this skill.
			gap := skill.Wind + max(skill.CD, skill.Rec, skill.Segs[len(skill.Segs)-1]) + skill.Segs[0] - skill.Segs[len(skill.Segs)-1]
			if i == 1 && gap > 2*contract.TickHz {
				t.Fatal("starter skill cannot sustain participation", job, gap)
			}
			gaps = append(gaps, gap)
		}
		t.Logf("job %d skill-only hit gaps %v ticks", job, gaps)
	}
}
