package gate

import (
	"testing"

	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/wire"
)

func TestHeroParryWindow(t *testing.T) {
	sn := mobSnap{parryUntil: 210}
	wild := leapMob(25, 32)
	wild.Elite = true
	for now, want := range map[int]bool{199: false, 200: true, 209: true, 210: false} {
		if sn.canParry(now, &wild, false) != want {
			t.Fatal("window", now)
		}
	}
	boss, objective := wild, wild
	boss.WorldBoss = true
	objective.Zone, objective.Name = "elfwood.post", "破门兽"
	scripted := night.Encounter(wild.Zone, "守卫", 'M', 30, 0, false, 25, 32)
	if sn.canParry(202, &wild, true) || sn.canParry(202, &boss, false) || sn.canParry(202, &objective, false) || sn.canParry(202, &scripted, false) {
		t.Fatal("parried ground, boss or script")
	}
	a := &actor{job: 90, level: 29, hp: 500, x: 24, y: 32, mapKey: "grassland", zoneKey: wild.Zone}
	arm := func() { a.rally(heroParrySkill, 200, 2, strikePower{}) }
	arm()
	a.level = 30
	a.maze.ID = 1
	arm()
	a.maze.ID = 0
	a.climb = &towerRun{}
	arm()
	a.climb = nil
	a.x = 8
	arm()
	if a.parryUntil != 0 {
		t.Fatal("locked or outside public hunt")
	}
	a.x = 24
	arm()
	n := &nxConn{act: a, out: make(chan []byte, 4)}
	if a.parryUntil != 210 || n.blockDirect(209) || !n.blockDirect(210) || n.blockDirect(210) || len(n.out) > 0 {
		t.Fatal("stale, repeated or old HUD")
	}
	arm()
	a.resetLifeMotion()
	if a.parryUntil != 0 {
		t.Fatal("survived reset")
	}
}

func parryHero(t *testing.T) *nxConn {
	t.Helper()
	n, _ := heroFieldFixture(t)
	a, s := n.act, n.s
	tr, err := s.dir.Train(a.cid, progress.Reward{XP: (progress.Total(30) + 1) / 2})
	if err != nil || tr.Level != 30 {
		t.Fatal(tr, err)
	}
	a.setTraining(tr)
	s.conns = map[uint64]*nxConn{n.conn: n}
	s.mobs = []night.MobActor{leapMob(25, 32)}
	n.writeSnapshot()
	a.hp, a.mp = a.maxHP, a.maxMP
	for len(n.out) > 0 {
		<-n.out
	}
	return n
}

func TestHeroParryDirect(t *testing.T) {
	n := parryHero(t)
	a, s := n.act, n.s
	m := leapMob(25, 32)
	m.Level, m.Atk, m.Wind, m.AimX, m.AimY = 30, 120, 1, a.x, a.y
	sendFieldAction(t, n, 1, heroParrySkill)
	if a.parryUntil != 0 || !a.casting || a.castE != 4 {
		t.Fatal("early parry", a.castE, a.parryUntil)
	}
	a.castE = 0
	n.step()
	if a.parryUntil != 10 || a.castNext != 53 || a.training.Skills[2] != 2 || s.mobs[0].HP >= s.mobs[0].Max {
		t.Fatal("missing hit", a.parryUntil, a.castNext, a.training)
	}
	drain := func() {
		for len(n.out) > 0 {
			<-n.out
		}
	}
	drain()
	hit := func(mobs ...night.MobActor) {
		s.mobs = mobs
		s.windTarget = map[int]int64{}
		for i := range mobs {
			s.windTarget[i] = a.cid
		}
		s.stepMobs()
	}
	// A missed locked flank and a damaging web must both leave the window open.
	miss := m
	miss.Tactic, miss.AimX = night.Flank, a.x+1
	before := a.hp
	hit(miss)
	if a.hp != before || a.parryUntil != 10 {
		t.Fatal("miss", before, a.hp, a.parryUntil)
	}
	web := m
	web.Tactic = night.Web
	hit(web)
	if a.hp >= before || a.parryUntil != 10 {
		t.Fatal("ground", before, a.hp, a.parryUntil)
	}
	drain()
	// Resolve just the first attacker before shields. The second and third
	// share one ordinary hurt transaction and one set of damage reductions.
	a.barrier = 5
	first := m
	first.Atk *= 3
	direct := m
	damage := direct.Tick(0, a.x, a.y, a.arm, false, nil)
	expected := *a
	want := expected.fieldDamage(2*damage, 0)
	before = a.hp
	hit(first, m, m)
	text := leapFrame(t, n, wire.MsgText)
	msg, _ := wire.Str(text[6])
	if msg != "挡下了一次直击。" || a.parryUntil != 0 || want <= 0 || before-a.hp != want || a.barrier != expected.barrier || a.training.Skills[2] != 2 {
		t.Fatal("direct", msg, before, a.hp, want, a.barrier, a.training)
	}
	drain()
	before = a.hp
	hit(m)
	if a.hp >= before {
		t.Fatal("parried twice")
	}
	drain()
	before = a.hp
	a.barrier, a.parryUntil = a.maxHP, 10
	hit(m)
	leapFrame(t, n, wire.MsgText)
	if a.hp != before || a.barrier != a.maxHP || a.parryUntil != 0 || len(n.out) > 0 {
		t.Fatal("direct spent a shield or issued a second receipt", a.hp, a.barrier, a.parryUntil, len(n.out))
	}
}

func TestHeroParryNoHit(t *testing.T) {
	n := parryHero(t)
	a := n.act
	sendFieldAction(t, n, 1, heroParrySkill)
	if !a.casting {
		t.Fatal("cast")
	}
	n.s.mobs[0].HP = 0
	a.castE = 0
	n.step()
	if a.parryUntil != 0 || a.training.Skills[2] != 0 {
		t.Fatal("armed on miss")
	}
	a.parryUntil = 10
	a.x = 191
	a.path = []moveStep{{x: 192, y: 32, cost: stepMilli}}
	n.step()
	if a.zoneKey != "grassland.ravine" || a.parryUntil != 0 {
		t.Fatal("crossed zone", a.x, a.zoneKey, a.parryUntil)
	}
}
