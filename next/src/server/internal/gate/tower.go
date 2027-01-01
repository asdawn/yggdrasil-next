package gate

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strconv"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

//go:embed encounters.json
var encounterData []byte

type towerFloor struct {
	Key, Name, Trigger           string
	Level                        int
	Spawn, Ready, Exit, PrepExit [2]int
	Walk                         [][3]int
	Points                       [][2]int
	Anchors                      []struct {
		Enemy            string
		X, Y, Solo, Tick int
	}
	grid *dataspec.TerrainGrid
}
type worldBoss struct {
	Zone, Name  string
	X, Y, Level int
}

var atlas struct {
	Floors []towerFloor
	Bosses []worldBoss
	Drops  map[string][]struct {
		Source, Item string
		BP           int
	}
}

func init() {
	if err := json.Unmarshal(encounterData, &atlas); err != nil {
		panic(err)
	}
	for i := range atlas.Floors {
		f := &atlas.Floors[i]
		f.grid = &dataspec.TerrainGrid{W: 48, H: 48, Blocked: make([]bool, 48*48)}
		for j := range f.grid.Blocked {
			f.grid.Blocked[j] = true
		}
		for _, r := range f.Walk {
			for x := r[0]; x < r[0]+r[2]; x++ {
				f.grid.Blocked[r[1]*48+x] = false
			}
		}
	}
}

func (b worldBoss) spawn() night.MobActor {
	kind := byte('B')
	if b.Zone == "frostvalley.grotto" || b.Zone == "sands.temple" {
		kind = 'R'
	}
	m := night.Encounter(b.Zone, b.Name, kind, b.Level, 0, true, b.X, b.Y)
	// Give wild bosses time to telegraph their second phase.
	m.Max *= 4
	m.HP = m.Max
	return m
}

// Only the atlas bosses use the new rhythm. Treasure guards, maze lords
// and the temple Hydra share spawn() for stats but keep their own tactics.
func (b worldBoss) spawnWild() night.MobActor {
	m := b.spawn()
	m.WorldBoss = true
	if m.Kind == 'R' {
		// Reuse the client's cell lock and warning. Ranged bosses used to
		// hit any target still in reach, even after a successful sidestep.
		m.Tactic = night.Meteor
	}
	return m
}

func regionLoot(zone string, job, wearer, level int, elite bool, roll func(string) int) []night.Grant {
	var out []night.Grant
	for i, r := range atlas.Drops[zone] {
		if (r.Source == "elite") != elite || roll("region."+strconv.Itoa(i)) >= r.BP {
			continue
		}
		id, _ := strconv.Atoi(r.Item)
		grade := 0
		if id == nxstore.SpineBow {
			grade = 1
		}
		switch r.Item {
		case "runes":
			id = 2000031 + roll("region.rune")*6/night.B
		case "white_job":
			// One regional piece, independent of any common gear roll.
			school := nxstore.GearJob(job)
			if school < 1 || school > 5 {
				continue
			}
			family := [...]int{0, 1, 3, 2, 4, 5}[school]
			if roll("region.white.hand") >= night.B/2 {
				family += 10
			}
			id = night.Gear(family, min(wearer, level))
			grade = 1
		case "cold_1", "cold_2":
			// Both atlas tiers are green cold cloaks. Family 76 is the
			// guard set and must stay distinct from new drift drops.
			id, grade = night.Gear(64, level), 2
		case "set_2", "set_3":
			id = 1077000 + level
			grade = 2
			if r.Item == "set_3" {
				grade = 3
				id += 1000
			}
			// The suffix is the atlas tier, not the quality of the set.
			if nxstore.FieldGuardPiece(id) {
				grade = nxstore.GuardGrade
			}
		}
		if id != 0 {
			out = append(out, night.Grant{Tpl: id, Grade: grade})
		}
	}
	return out
}

// A private floor belongs to one live actor. No private entity, ground drop
// or saved coordinate enters the public tower camp.
type towerRun struct {
	occurrence        int64
	number, seal, age int
	ready             bool
	mobs              []night.MobActor
	view              mobView
}

func (r *towerRun) floor() *towerFloor { return &atlas.Floors[r.number-1] }
func (r *towerRun) wave() {
	f := r.floor()
	for _, p := range f.Anchors {
		if p.Tick != r.age {
			continue
		}
		kind := byte('M')
		switch p.Enemy {
		case "投手", "镜术士", "廊弓", "风弓":
			kind = 'R'
		case "风犬", "鹰", "火蝠":
			kind = 'W'
		case "双卫", "塔心魔像", "炉卫":
			kind = 'B'
		}
		for i := 0; i < p.Solo; i++ {
			x := p.X + i
			if f.grid.BlockedAt(x, p.Y) {
				x = p.X
			}
			m := night.Encounter(f.Key, p.Enemy, kind, f.Level, len(r.mobs), p.Enemy == "塔心魔像" || p.Enemy == "双卫", x, p.Y)
			if p.Enemy == "塔心魔像" {
				m.Max *= 2
				m.HP = m.Max
			}
			r.mobs = append(r.mobs, m)
		}
	}
}
func (r *towerRun) remaining() int {
	n := 0
	for _, m := range r.mobs {
		if m.HP > 0 {
			n++
		}
	}
	for _, p := range r.floor().Anchors {
		if !r.ready || p.Tick > r.age {
			n += p.Solo
		}
	}
	return n
}
func (r *towerRun) goal() [2]int {
	f := r.floor()
	if !r.ready {
		return f.Ready
	}
	if r.seal < len(f.Points) {
		return f.Points[r.seal]
	}
	return f.Exit
}

// Count only active floor ticks. Standing on the entrance platform avoids
// the next pulse but never pauses the clock. A full wave can still be
// thinned before a horn sounds, so only the lifetime cap ends that clock.
func (r *towerRun) hazardTicks() int {
	if !r.ready || r.seal >= len(r.floor().Points) {
		return 0
	}
	switch r.number {
	case 5, 6, 7, 9, 10:
		const first, period = 6 * contract.TickHz, 8 * contract.TickHz
		if r.age < first {
			return first - r.age
		}
		return period - (r.age-first)%period
	case 8:
		if len(r.mobs) < 14 {
			const period = 11 * contract.TickHz
			return period - r.age%period
		}
	}
	return 0
}

func (a *actor) foes(s *NxServer) []night.MobActor {
	if a.climb != nil {
		return a.climb.mobs
	}
	return s.mobs
}
func (a *actor) canStand(s *NxServer, x, y int) bool {
	if a.climb != nil {
		return !a.climb.floor().grid.BlockedAt(x, y)
	}
	return s.walkable(a.mapKey, x, y)
}
func (a *actor) checkpoint() int {
	return nxstore.TowerCheckpoint(a.advances)
}
func (a *actor) changeFloor(number int) {
	a.resetFieldMotion()
	a.climb = nil
	a.x, a.y = 48, 32
	a.zoneKey = "tower.camp"
	if number > 0 {
		r := &towerRun{number: number}
		a.climb = r
		f := r.floor()
		a.x, a.y, a.zoneKey = f.Spawn[0], f.Spawn[1], f.Key
	}
}
func (n *nxConn) towerAction(verb byte) int {
	a := n.act
	var reward string
	if a.mapKey != "tower" || a.hp <= 0 || n.roadID != 0 {
		return contract.CodeRange
	}
	r := a.climb
	switch {
	case r == nil:
		if (verb != 10 && verb != 12) || cheb(48, 32, a.x, a.y) > 2 {
			return contract.CodeRange
		}
		entry, err := n.s.dir.BeginTower(n.aid, a.cid, n.conn, verb == 12)
		if err != nil {
			return shopCode(err)
		}
		a.changeFloor(entry.Floor)
		a.climb.occurrence = entry.Occurrence
		reward = "在出口通层才结算经验，每层首通更多。倒地回营保留已通层的经验。塔内击杀不消耗野外保底。"
	case verb == 11:
		a.changeFloor(0)
	case verb != 10:
		return contract.CodeClosed
	default:
		g := r.goal()
		if cheb(g[0], g[1], a.x, a.y) > 1 {
			return contract.CodeRange
		}
		if !r.ready {
			r.ready = true
			r.wave()
		} else if r.seal < len(r.floor().Points) {
			r.seal++
			// The flags, valves and seals suppress their floor's hazards.
			if r.number == 4 && r.seal < len(r.floor().Points) {
				for i := range r.mobs {
					m := &r.mobs[i]
					if m.HP > 0 {
						p := r.goal()
						m.X, m.Y, m.HomeX, m.HomeY = p[0], p[1], p[0], p[1]
					}
				}
			}
		} else {
			if r.remaining() != 0 {
				return contract.CodeUnmet
			}
			entry := nxstore.TowerEntry{Occurrence: r.occurrence, Floor: r.number}
			clear, err := n.s.dir.ClearTower(n.aid, a.cid, n.conn, entry)
			if err != nil {
				return shopCode(err)
			}
			a.applyTraining(clear.Training)
			a.advances |= clear.Flag
			label := "通关"
			if clear.First {
				label = "首通"
			}
			reward = fmt.Sprintf("第 %d 层%s，经验 +%d。", r.number, label, clear.Gain)
			if clear.Gain == 0 {
				reason := "等级差过大"
				if a.level >= 200 {
					reason = "已满级"
				}
				reward = fmt.Sprintf("第 %d 层%s，%s，本层无经验。", r.number, label, reason)
			}
			if clear.Tpl != 0 {
				item := "谐音碎片"
				if clear.Tpl != nxstore.HarmonyShard {
					item = "卫队图样"
				}
				destination := "已收入背包"
				if clear.Stored {
					destination = "已存入背包 → 暂存"
				}
				reward += fmt.Sprintf("%s ×1 %s。", item, destination)
				a.bagRev = clear.BagRev
			}
			a.changeFloor((r.number + 1) % (len(atlas.Floors) + 1))
			if a.climb != nil {
				a.climb.occurrence = r.occurrence
			}
		}
	}
	a.path = nil
	n.noteLocked()
	n.savePlace()
	n.writeSnapshot()
	if reward != "" {
		n.write(wire.MsgText, textBody(a.scene, 0, "高塔", reward))
	}
	return 0
}

// Return whether this tick needs a snapshot. Movement, damage and training
// can already send one, so the caller coalesces the updates.
func (n *nxConn) stepTower() bool {
	a := n.act
	r := a.climb
	if r == nil || !r.ready {
		return false
	}
	due := r.hazardTicks()
	r.age++
	before := len(r.mobs)
	r.wave()
	blocked := r.floor().grid.BlockedAt
	damage := 0
	var sources []retaliation
	for i := range r.mobs {
		m := &r.mobs[i]
		if m.HP <= 0 {
			continue
		}
		m.PlanRing(a.x, a.y, r.mobs, blocked)
		d := m.Tick(int(n.s.cap.Tick()), a.x, a.y, a.arm, false, blocked)
		if d > 0 && clearRay(m.X, m.Y, a.x, a.y, func(x, y int) bool { return !blocked(x, y) }) {
			if !avoids(a.cid, i, int(n.s.cap.Tick()), a.gearStats.suit.Bonus()) {
				raw := levelDamage(d, a.level, m.Level)
				damage += raw
				if a.gearStats.reflect > 0 {
					sources = append(sources, retaliation{i, raw, m.Life(), false})
				}
			}
		}
	}
	if due == 1 && a.y > 10 {
		if r.number == 8 {
			if r.remaining() < 5 {
				p := r.goal()
				r.mobs = append(r.mobs, night.Encounter(r.floor().Key, "援兵", 'M', r.floor().Level, len(r.mobs), false, p[0], p[1]))
			}
		} else {
			damage += max(1, a.maxHP/20)
		}
	}
	if damage > 0 {
		n.suffer(damage, sources, false)
	}
	return len(r.mobs) != before || n.offered&contract.BitFieldUI != 0 && (due == 3*contract.TickHz+1 || due == 1)
}
func (n *nxConn) sendTowerView() {
	a := n.act
	r := a.climb
	var v mobView
	for i := range r.mobs {
		m := &r.mobs[i]
		if m.HP <= 0 {
			continue
		}
		v.appendMob(i+1, mobKey(m))
	}
	// A new floor or a repeated selection needs one fresh view, even
	// when it is empty and the previous view was empty too.
	if a.lastMobZone == a.zoneKey && r.view.revision != 0 && v.sameProjection(r.view) {
		return
	}
	v.revision = a.mobSerial + 1
	body, err := v.project(a.scene, a.zoneKey, n.offered&contract.BitTactics != 0, n.offered&contract.BitObstacle != 0)
	if err == nil {
		r.view = v
		a.lastMobZone, a.mobSerial = a.zoneKey, v.revision
		n.write(wire.MsgMobView, body)
	}
}
