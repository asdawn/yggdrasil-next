package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/wire"
)

func TestLateRecovery(t *testing.T) {
	for _, job := range []int{3, 5} {
		for _, row := range [][2]int{{80, 400}, {140, 400}, {141, 402}, {150, 425}, {160, 450}, {179, 497}, {180, 500}, {200, 500}} {
			for _, elite := range []bool{false, true} {
				a := actor{job: job, level: row[0], maxHP: 9753, maxMP: 3000, hp: 900, mp: 50}
				a.fieldRecovery(row[0], elite)
				scale := 1
				if elite {
					scale = 2
				}
				if a.hp != 900+a.maxHP*row[1]*scale/10000 || a.mp != 50+30*scale {
					t.Fatal(job, row, elite, a.hp, a.mp)
				}
			}
		}
		a := actor{job: job, level: 180, maxHP: 10000, maxMP: 1000, hp: 6499, mp: 399}
		a.fieldRecovery(180, true)
		if a.hp != 6500 || a.mp != 400 {
			t.Fatal("soft cap", job, a.hp, a.mp)
		}
		a.hp, a.mp = 1000, 50
		a.fieldRecovery(1, false)
		if a.hp != 1000 || a.mp != 50 {
			t.Fatal("trivial kill", job)
		}
		a.hp = 0
		a.fieldRecovery(180, true)
		if a.hp != 0 || a.mp != 50 {
			t.Fatal("revived", job)
		}
	}
}

func TestLateRecoverySelf(t *testing.T) {
	_, _, players := mazeFixture(t)
	n := players[0]
	a := n.act
	n.offered = contract.SupportedCaps
	for _, row := range [][3]int{{5, 140, 400}, {5, 160, 450}, {3, 180, 500}, {1, 180, 200}, {4, 180, 600}, {90, 180, 600}} {
		a.job, a.level = row[0], row[1]
		fs, err := wire.Parse(selfBody(n, a, 0))
		if err != nil {
			t.Fatal(err)
		}
		m := wire.FieldMap(fs)
		hp, _ := wire.U16(m[53])
		mp, _ := wire.U16(m[54])
		if int(hp) != row[2] || mp != 100 {
			t.Fatal(row, hp, mp)
		}
	}
}

// No movement, potion, level-up or disconnect may be needed to keep
// successful field healing when another connection takes over the role.
func TestFieldRecoveryTakeover(t *testing.T) {
	for _, tc := range []struct {
		name  string
		skill uint32
	}{{"passive kill", 0}, {"nonlethal rally", 102}} {
		t.Run(tc.name, func(t *testing.T) {
			s, db, players := mazeFixture(t)
			old := players[0]
			a := old.act
			var index int
			for i, m := range s.mobs {
				if m.WorldBoss && bossSeal(m.Zone) != 0 && m.Level >= 60 {
					index = i
					break
				}
			}
			m := &s.mobs[index]
			if !m.WorldBoss {
				t.Fatal("missing boss")
			}
			tr, err := db.Train(a.cid, progress.Reward{XP: progress.Total(m.Level)})
			if err != nil {
				t.Fatal(err)
			}
			a.setTraining(tr)
			a.mapKey, a.zoneKey, a.x, a.y = parentOf(m.Zone), m.Zone, m.X, m.Y
			a.hp = a.maxHP / 3
			a.hunt.Book2 = true
			old.saveTrail()
			old.savePlace()
			old.noteLocked()
			old.writeSnapshot()
			hp, level := a.hp, a.level
			m.HP = 1
			if tc.skill != 0 {
				m.HP = 100000
				s.mobs = append(s.mobs, *m)
			}
			attackBoss(t, old, uint32(index+1), tc.skill)
			if a.hp <= hp || a.level != level || (s.mobs[index].HP == 0) != (tc.skill == 0) {
				t.Fatal("expected healing without a level-up", hp, a.hp, a.level)
			}
			next := &nxConn{s: s, aid: old.aid, conn: 3, offered: old.offered, out: make(chan []byte, 256)}
			s.track(next)
			var req wire.Builder
			req.Q(2, 0)
			req.Q(4, a.cid)
			req.U8(6, 1)
			body, err := req.Bytes()
			if err != nil || !next.selectPlayer(body) {
				t.Fatal("takeover failed", err)
			}
			next.mu.Lock()
			defer next.mu.Unlock()
			next.stopTickLocked()
			if next.act == nil || old.act != nil {
				t.Fatal("wrong connection")
			}
			if next.act.hp != a.hp || next.act.mp != a.mp {
				t.Fatalf("HP %d → %d → %d, MP %d → %d", hp, a.hp, next.act.hp, a.mp, next.act.mp)
			}
		})
	}
}
