package gate

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/repo"
)

// Route counters describe the pack containing a lethal tick. Never infer
// the final attacker from the zone alone, particularly near a world boss.
type impactAudit struct {
	card, seed, hp, mp, started, cooldown int
	lastDose                              [2]int
	spend                                 [2]int
	actions, switches                     int
	laterHP, laterMP                      bool
	bound                                 int
	commits, hits, mana                   [7]int
	uses                                  [7]int
	name                                  string
	reserve                               bool
	write                                 func(...any)
}

func (p *impactAudit) enter(e *expeditionLab) {
	p.hp, p.mp, p.started = e.a.hp, e.a.mp, e.now
	p.cooldown = max(0, e.a.pots.HPUntil-e.now)
	p.uses = e.use
}

func (p *impactAudit) down(e *expeditionLab, mobs []night.MobActor, target, damage, distance int) {
	if p.write == nil {
		return
	}
	a, m := &e.a, mobs[target]
	active := 0
	for _, mob := range mobs {
		if mob.HP > 0 {
			active++
		}
	}
	casts := e.use
	for i := range casts {
		casts[i] -= p.uses[i]
	}
	p.write(a.zoneKey, p.name, p.card, p.seed, e.policy, m.Name, m.Level, m.Elite, m.WorldBoss, len(mobs), active, m.HP, m.Max, distance,
		p.started, e.now-p.started, p.hp, p.mp, p.cooldown, a.hp+damage, damage, a.maxHP, a.mp, a.maxMP, a.arm,
		p.lastDose[0], max(0, a.pots.HPUntil-e.now), e.stock(0), p.lastDose[1], max(0, a.pots.MPUntil-e.now), e.stock(1),
		casts[0], casts[1], casts[2], casts[3], casts[4], casts[5], casts[6])
}

func TestFieldImpactLab(t *testing.T) {
	out := os.Getenv("BALANCE_OUT")
	if out == "" || os.Getenv("BALANCE_IMPACTS") == "" {
		t.Skip("set BALANCE_OUT and BALANCE_IMPACTS to trace knockouts")
	}
	seeds, err := strconv.Atoi(os.Getenv("BALANCE_IMPACTS"))
	if err != nil || seeds < 1 || seeds > 120 {
		t.Fatal("BALANCE_IMPACTS must be in 1..120")
	}
	if err := os.MkdirAll(out, 0755); err != nil {
		t.Fatal(err)
	}
	p, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	write := labCSV(t, "knockouts", "zone", "mode", "card", "seed", "policy", "pack", "level", "elite", "boss", "size", "alive", "foeHP", "foeMax", "distance",
		"tick", "duration", "entryHP", "entryMP", "entryCD", "before", "damage", "maxHP", "mp", "maxMP", "armour", "lastHP", "hpCD", "hpStock", "lastMP", "mpCD", "mpStock",
		"basic", "s1", "s2", "s3", "s4", "s5", "s6")
	sum := labCSV(t, "pressure", "zone", "mode", "card", "seed", "policy", "deaths", "timeouts", "kills", "xp", "time", "coins", "potions", "small", "medium", "large", "warnings", "steps")
	first := 251091
	if os.Getenv("BALANCE_CONFIRM") == "1" {
		first = 1702741
	}
	for _, g := range circuitGraphs(t, p) {
		var boss bool
		for _, n := range g.nodes[1:] {
			boss = boss || n.pack[0].WorldBoss
		}
		modes := []string{"small", "matched"}
		if g.zone == "cave.gallery" {
			modes = append(modes, "reserve", "walk", "untrained", "light")
		} else if boss {
			modes = append(modes, "evade")
		} else {
			continue
		}
		for _, mode := range modes {
			for _, card := range fieldCards {
				for i := 0; i < seeds; i++ {
					seed := first + i*29
					gear := g.level
					if mode == "light" {
						gear = max(1, g.level*7/10)
					}
					e := labSetup(p.Runes, card, g.level, gear, 60, 0, int64(seed))
					e.a.zoneKey, e.policy = g.zone, i%3
					e.matchDeficit = mode == "matched"
					e.audit = &impactAudit{name: mode, card: card, seed: seed, reserve: mode == "reserve", write: write}
					key := parentOf(g.zone)
					ev := bossEvasion{key: key, grid: p.Terrain[key]}
					if mode == "evade" {
						e.evasion = &ev
					}
					runCircuit(t, g, &e, 1, map[int]bool{})
					sum(g.zone, mode, card, seed, e.policy, e.downs, e.aborts, e.kills, e.xpEarned, e.now, e.coins, e.buy,
						e.bought[0], e.bought[1], e.bought[2], ev.warnings, ev.steps)
				}
			}
		}
	}
}
