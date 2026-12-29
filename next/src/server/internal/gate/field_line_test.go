package gate

import (
	"strconv"
	"testing"

	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/wire"
)

func TestClickedLineSkills(t *testing.T) {
	s, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	tr, err := db.Train(a.cid, progress.Reward{XP: progress.Total(180)})
	if err != nil {
		t.Fatal(err)
	}
	a.setTraining(tr)
	a.x, a.y = 24, 32
	a.hunt.Book2, a.hunt.Book3, a.hunt.Book4 = true, true, true
	a.advances = 48
	for _, id := range []int{301, 305, 503, 9002} {
		t.Run(strconv.Itoa(id), func(t *testing.T) {
			row, _ := night.SkillOf(id)
			a.job, a.sex = row.Job, 1
			if a.job == 3 {
				a.sex = 2
			}
			updateLimits(a)
			a.mp, a.hp, a.busyUntil, a.castNext = a.maxMP, a.maxHP, 0, 0
			s.mobs = nil
			const health = 100000
			for _, offset := range [][2]int{{3, 1}, {2, 1}, {3, 0}, {-3, -1}} {
				m := night.MobActor{X: a.x + offset[0], Y: a.y + offset[1], Zone: a.zoneKey, HP: health, Max: health}
				if !s.canHit(a, &m, row.Reach) {
					t.Fatal("blocked setup", offset)
				}
				s.mobs = append(s.mobs, m)
			}
			mp, cost := a.mp, a.skillCost(row)
			attackBoss(t, n, 1, uint32(id))
			if a.mp != mp-cost || a.castNext != row.CD {
				t.Fatal("incorrect mana or cooldown", mp, cost, a.mp, a.castNext)
			}
			for i, m := range s.mobs {
				if (m.HP < health) != (i < 2) {
					t.Errorf("target at (%d,%d) lost %d HP, mana spent %d, cooldown %d", m.X-a.x, m.Y-a.y, health-m.HP, mp-a.mp, a.castNext)
				}
			}
		})
	}
}

func TestLineUsesInitialBearing(t *testing.T) {
	s, _, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.job, a.sex, a.x, a.y = 3, 2, 24, 32
	updateLimits(a)
	a.hp, a.mp = a.maxHP, a.maxMP
	s.mobs = []night.MobActor{
		{X: 27, Y: 33, Zone: a.zoneKey, HP: 10000, Max: 10000},
		{X: 26, Y: 33, Zone: a.zoneKey, HP: 10000, Max: 10000},
	}
	sendFieldAction(t, n, 1, 301)
	if !a.casting || len(n.out) == 0 {
		t.Fatal("cast rejected")
	}
	f, _, err := wire.Decode(<-n.out)
	if err != nil || f.ID != wire.MsgCast {
		t.Fatal("missing cast", err)
	}
	fs, err := wire.Parse(f.Body)
	if err != nil {
		t.Fatal(err)
	}
	packet := wire.FieldMap(fs)
	target, _ := wire.U32(packet[4])
	dir, _ := u8(packet[11])
	x, _ := wire.U16(packet[12])
	y, _ := wire.U16(packet[13])
	length, _ := wire.U16(packet[15])
	width, _ := wire.U16(packet[16])
	tx, xok := wire.U16(packet[18])
	ty, yok := wire.U16(packet[19])
	if !xok || !yok || tx != 110 || ty != 134 {
		t.Fatal("missing initial target", tx, ty)
	}
	if target != 1 || dir != 2 || x != 98 || y != 130 || length != 6000 || width != 500 {
		t.Fatal("legacy facing or q4 origin changed", target, dir, x, y, length, width)
	}
	// The selected target sidesteps during windup. Another enemy still
	// standing on the original ray should be the only one struck.
	s.mobs[0].Y = 32
	a.castE = 0
	n.step()
	if s.mobs[0].HP != 10000 || s.mobs[1].HP >= 10000 {
		t.Fatal("line homed after windup", s.mobs[0].HP, s.mobs[1].HP)
	}
}

func TestLineBearingsAndOtherShapes(t *testing.T) {
	count, old := 0, 0
	for _, job := range []int{1, 2, 3, 4, 5, 6, 90} {
		for no := 1; no <= 6; no++ {
			row, ok := night.SkillOf(job*100 + no)
			if !ok {
				continue
			}
			sh := row.Shape()
			a := actor{castTarget: 1, castKind: sh.Kind, castAim: spellAim{dir: 7, x: 625, y: 71}}
			fs, err := wire.Parse(castBody(&a, uint32(row.ID), 1, 2))
			if err != nil {
				t.Fatal(err)
			}
			msg := wire.FieldMap(fs)
			if row.Kind == night.KindLine || row.ID == leapSkill {
				tx, xok := wire.U16(msg[18])
				ty, yok := wire.U16(msg[19])
				if !xok || !yok || tx != 2502 || ty != 286 {
					t.Fatal("truncated target", row.ID, tx, ty)
				}
			} else if msg[18].Val != nil || msg[19].Val != nil {
				t.Fatal("unexpected cast coordinates", row.ID)
			}
			for x := -7; x <= 7; x++ {
				for y := -7; y <= 7; y++ {
					heading := spellAim{night.DirTo(0, 0, x, y), x, y}
					one := []night.Cand{{Eid: 1, X: x * 1000, Y: y * 1000}}
					inside := len(heading.pick(sh, 0, 0, one)) > 0
					if row.Kind != night.KindLine {
						if inside != (len(sh.Pick(0, 0, heading.dir, one)) > 0) {
							t.Fatal("nonlinear shape changed", row.ID, x, y)
						}
						continue
					}
					if inside != ((x*x+y*y)*1000000 <= sh.R1*sh.R1) {
						t.Fatal("wrong reach", row.ID, x, y)
					}
					if inside {
						count++
						if len(sh.Pick(0, 0, heading.dir, one)) > 0 {
							old++
						}
					}
				}
			}
		}
	}
	if count != 356 || old != 132 {
		t.Fatalf("static target coverage, exact %d and eight directions %d", count, old)
	}
}
