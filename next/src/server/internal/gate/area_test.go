package gate

import (
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/sim"
	"testing"
)

// Geometry-only tests do not apply any skill-specific effects.
func (s *NxServer) strikeSet(a *actor, coeff, reach int, sh night.Shape, dir int) []landHit {
	return s.strikeAt(a, coeff, reach, sh, spellAim{dir, a.x, a.y}, false)
}

func (s *NxServer) strikeAt(a *actor, coeff, reach int, sh night.Shape, aim spellAim, locked bool) []landHit {
	return s.strikeArea(a, pendSeg{coeff: coeff, reach: reach, aim: aim}, sh, locked)
}

func TestSpellAreaLock(t *testing.T) {
	grid := &dataspec.TerrainGrid{W: 96, H: 64, Blocked: make([]bool, 96*64)}
	s := &NxServer{cap: new(sim.Capital), pack: &dataspec.NextPack{Terrain: map[string]*dataspec.TerrainGrid{"grassland": grid}}}
	a := &actor{zoneKey: "grassland.farm", mapKey: "grassland", x: 20, y: 32, sex: 2, level: 60}
	for _, id := range []int{202, 203, 204, 302} {
		row, _ := night.SkillOf(id)
		if !row.LocksArea() {
			t.Fatalf("%d not ground locked", id)
		}
		a.job = row.Job
		x := a.x + row.Reach/1000
		s.mobs = []night.MobActor{
			{X: x, Y: 32, HP: 99999, Zone: a.zoneKey},
			{X: x + 1, Y: 32, HP: 99999, Zone: a.zoneKey},
			{X: 21, Y: 32, HP: 99999, Zone: a.zoneKey},
			{X: x, Y: 31, HP: 99999, Zone: "other"},
			{X: x, Y: 34, HP: 99999, Zone: a.zoneKey},
		}
		if _, ok := s.aim(a, 2, row.Reach); ok {
			t.Fatal("accepted out-of-range primary")
		}
		point, ok := s.aim(a, 1, row.Reach)
		if !ok || point.x != x || point.y != 32 {
			t.Fatal(id, point, ok)
		}
		grid.Blocked[33*96+x] = true
		hits := s.strikeAt(a, row.Coeff, row.Reach, row.Shape(), point, true)
		if len(hits) != 2 || hits[0].eid != 1 || hits[1].eid != 2 {
			t.Fatal(id, hits)
		}
		s.mobs[0].X = 22
		hits = s.strikeAt(a, row.Coeff, row.Reach, row.Shape(), point, true)
		if len(hits) != 1 || hits[0].eid != 2 {
			t.Fatal("retargeted a moving mob", id, hits)
		}
		grid.Blocked[33*96+x] = false
	}
	for _, id := range []int{101, 102, 103, 201, 301, 303, 9004} {
		row, _ := night.SkillOf(id)
		if row.LocksArea() {
			t.Fatal(id)
		}
	}
}

func TestRallySingleProc(t *testing.T) {
	for _, tc := range [][2]int{{1, 102}, {1, 103}, {90, 9004}} {
		a := actor{job: tc[0], maxHP: 1000, hp: 500}
		a.rally(tc[1], 0, 1, strikePower{})
		a.rally(201, 0, 3, strikePower{})
		if a.hp != 500 {
			t.Fatal("single target or non-melee rally")
		}
		a.rally(tc[1], 0, 5, strikePower{})
		a.rally(tc[1], 119, 4, strikePower{})
		if a.hp != 580 {
			t.Fatal("rally internal cooldown", a.hp)
		}
		a.hp = 999
		a.rally(tc[1], 120, 2, strikePower{})
		if a.hp != 1000 {
			t.Fatal("cooldown end or hp clamp", a.hp)
		}
	}
}

func TestRecoveryRules(t *testing.T) {
	for job, pct := range map[int]int{1: 2, 2: 6, 3: 4, 4: 6, 5: 4, 6: 6, 90: 6} {
		for _, lv := range []int{1, 30, 31, 50, 80, 150, 200} {
			for _, elite := range []bool{false, true} {
				a := actor{job: job, level: lv, maxHP: 10000, maxMP: 10000, hp: 2000, mp: 1000}
				expected := a
				recoveryProposal{hpPct: pct, normalDamagePct: 100}.kill(&expected, night.MobActor{Level: lv, Elite: elite})
				if (job == 3 || job == 5) && lv > 140 {
					bonus := min(lv-140, 40) * 100 / 40
					if elite {
						bonus *= 2
					}
					expected.hp += bonus
				}
				a.fieldRecovery(lv, elite)
				if a.hp != expected.hp || a.mp != expected.mp {
					t.Fatal("drift", job, lv, elite, a.hp, a.mp)
				}
			}
		}
	}
	a := actor{job: 2, level: 120, maxHP: 1000, maxMP: 1000, hp: 649, mp: 399}
	a.fieldRecovery(120, true)
	if a.hp != 650 || a.mp != 400 {
		t.Fatal("soft caps", a.hp, a.mp)
	}
	a.runes = inscription{first: 2000033, second: 2000034}
	a.fieldRecovery(120, true)
	if a.hp != 670 || a.mp != 400 {
		t.Fatal("rune heal over soft cap", a.hp, a.mp)
	}
	a.runes = inscription{first: 2000035, second: 2000036}
	a.fieldRecovery(120, false)
	if a.mp != 402 {
		t.Fatal("tide beyond soft cap", a.mp)
	}
	a.maxMP, a.mp = 98, 97
	a.runicKill()
	a.runicKill()
	if a.mp != 98 {
		t.Fatal("minimum one, capped at max", a.mp)
	}
	a.maxMP = 1000
	a.hp, a.mp = 900, 900
	a.fieldRecovery(1, false)
	if a.hp != 900 || a.mp != 900 {
		t.Fatal("no recovery from trivial mobs")
	}
	a.hp, a.mp = 0, 50
	a.fieldRecovery(120, true)
	if a.hp != 0 || a.mp != 50 {
		t.Fatal("cannot resurrect the fallen")
	}
}
