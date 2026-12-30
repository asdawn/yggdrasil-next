package gate

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

// All mutable event state and mob indices belong to fieldMu. Players only
// retain an immutable return address and floor identity across ticks.
type mazeVisit struct {
	ID    int64
	Site  nxstore.DigSite
	Floor int
}
type mazeEvent struct {
	nxstore.MazeEvent
	slots   []int
	spawned [11]bool
	lord    bool
}

const (
	mazeStartX = 6
	mazeStartY = 6
	mazeGoalX  = 58
	mazeGoalY  = 42
)

func mazeLevel(floor int) int { return 5 + 20*(floor-1) }
func (e *mazeEvent) key(floor int) string {
	return fmt.Sprintf("maze%c_%x_%d", e.Plan[floor-1], e.ID, floor)
}
func mazeKey(key string) bool {
	return len(key) > 6 && strings.HasPrefix(key, "maze") && key[4] >= '0' && key[4] <= '9' && key[5] == '_'
}

func (a *actor) wireMap() string {
	if a.maze.ID != 0 {
		return "maze"
	}
	return a.mapKey
}

func (s *NxServer) restoreEvents(now int64) error {
	events, err := s.dir.MazeEvents(now)
	if err != nil {
		return err
	}
	s.mazes = map[int64]*mazeEvent{}
	for _, e := range events {
		if _, ok := s.wildZone(zoneAt(e.Site.Map, e.Site.X, e.Site.Y)); !ok || !s.walkable(e.Site.Map, e.Site.X, e.Site.Y) {
			return fmt.Errorf("迷宫 %d 出口不可达", e.ID)
		}
		s.installEvent(e)
	}
	return nil
}

func (s *NxServer) installEvent(record nxstore.MazeEvent) {
	e := &mazeEvent{MazeEvent: record}
	s.mazes[e.ID] = e
	if e.Plan == "" {
		p := e.Site
		z, _ := s.wildZone(zoneAt(p.Map, p.X, p.Y))
		name := "守卫"
		for _, m := range s.mobs {
			if m.Zone == z.Key && m.Level == z.Hi && !strings.HasPrefix(m.Name, "愤怒的") {
				name = m.Name
				break
			}
		}
		boss := worldBoss{Zone: z.Key, Name: "愤怒的" + name, Level: z.Hi, X: p.X, Y: p.Y}
		s.addEventMob(e, boss.spawn())
	}
	s.mazeRev.Add(1)
}

func (s *NxServer) addEventMob(e *mazeEvent, m night.MobActor) {
	i := len(s.mobs)
	if n := len(s.freeMobs); n > 0 {
		i = s.freeMobs[n-1]
		s.freeMobs = s.freeMobs[:n-1]
		s.mobs[i] = m
	} else {
		s.mobs = append(s.mobs, m)
	}
	e.slots = append(e.slots, i)
}

func (s *NxServer) retire(e *mazeEvent, killingBlow uint32) {
	for _, i := range e.slots {
		// Do not renumber any living entity in another zone.
		s.mobs[i].Zone = ""
		s.mobs[i].HP = 0
		delete(s.windTarget, i)
		// resolveHit consumes the lord's ledger immediately after hurtMob.
		if uint32(i+1) == killingBlow {
			delete(s.threat, i)
		} else {
			s.clearEncounter(i)
		}
		s.freeMobs = append(s.freeMobs, i)
	}
	if len(e.Plan) > 0 {
		floors := make(map[string]bool, len(e.Plan))
		for f := 1; f <= len(e.Plan); f++ {
			key := e.key(f)
			delete(s.views, key+".hall")
			floors[key] = true
		}
		// The view is gone even if a new event reuses the same EID and
		// row before the next freeze. Invalidate only keys on these floors.
		// A freshly borrowed slot can still carry a public zone's old key.
		for _, i := range e.slots {
			if i < len(s.mobKeys) && floors[parentOf(s.mobKeys[i].zone)] {
				s.mobKeys[i] = mobViewKey{}
			}
		}
		// All visitors are evacuated together, even those still looting a
		// different floor. Never renew the expiry or ownership windows.
		s.groundMu.Lock()
		for key := range floors {
			delete(s.groundRev, key)
		}
		moved := false
		for i := range s.ground {
			if floors[s.ground[i].MapKey] {
				s.ground[i].returnTo(e.Site)
				moved = true
			}
		}
		if moved {
			s.changeGroundLocked(e.Site.Map)
		}
		s.groundMu.Unlock()
	}
	delete(s.mazes, e.ID)
	s.mazeRev.Add(1)
}

func (s *NxServer) expireEvents(now int64) {
	for _, e := range s.mazes {
		if e.Expires <= now {
			s.retire(e, 0)
			s.mazeCleanup = true
		}
	}
	if s.mazeCleanup && s.dir.ExpireMazes(now) == nil {
		s.mazeCleanup = false
	}
}

func (s *NxServer) spawnFloor(e *mazeEvent, floor int) {
	if e.spawned[floor] {
		return
	}
	e.spawned[floor] = true
	preset := s.pack.Mazes[e.Plan[floor-1]-'0']
	zone := e.key(floor) + ".hall"
	level := mazeLevel(floor)
	for y, row := range preset.Layout {
		for x, tile := range row {
			if tile >= '1' && tile <= '3' {
				name := preset.Mobs[tile-'1']
				s.addEventMob(e, night.Encounter(zone, name[:len(name)-1], name[len(name)-1], level, len(e.slots), false, 4*x+2, 4*y+2))
			}
		}
	}
	if e.Cleared < floor {
		s.addEventMob(e, worldBoss{zone, "层主·" + preset.Boss, mazeGoalX, mazeGoalY, level}.spawn())
	}
}

// Resolve lethal hits under the same lock as the damage. A failed or stale
// database write cannot open a portal or award a second kill.
func (s *NxServer) hurtMob(a *actor, m *night.MobActor, eid uint32, damage int) int {
	if a.maze.ID == noaVisit {
		return s.hurtHydra(a, m, eid, damage)
	}
	if a.maze.ID != 0 {
		e := s.mazes[a.maze.ID]
		now := time.Now().Unix()
		if e == nil || now >= e.Expires {
			return 0
		}
		if m.Elite && damage >= m.HP {
			lord := e.lord && a.maze.Floor == len(e.Plan)
			if !lord && e.Cleared+1 != a.maze.Floor {
				return 0
			}
			if err := s.dir.AdvanceMaze(e.ID, e.Cleared, now); err != nil {
				return 0
			}
			if lord {
				s.retire(e, eid)
				return damage
			}
			e.Cleared++
			s.mazeRev.Add(1)
		}
	}
	m.Hurt(int(s.cap.Tick()), damage)
	return damage
}

// Entrances on the same tile are ordered by discovery. Once the first is
// closed, the next one on that tile is still usable.
func (s *NxServer) entrances(a *actor) []*mazeEvent {
	var out []*mazeEvent
	for _, e := range s.mazes {
		p := e.Site
		if e.Plan != "" && p.Map == a.mapKey && zoneAt(p.Map, p.X, p.Y) == a.zoneKey {
			out = append(out, e)
		}
	}
	slices.SortFunc(out, func(l, r *mazeEvent) int {
		d := cheb(a.x, a.y, l.Site.X, l.Site.Y) - cheb(a.x, a.y, r.Site.X, r.Site.Y)
		if d != 0 {
			return d
		}
		if l.ID < r.ID {
			return -1
		}
		if l.ID > r.ID {
			return 1
		}
		return 0
	})
	return out
}

func (s *NxServer) mazeScene(a *actor, b *wire.Builder) {
	s.fieldMu.Lock()
	defer s.fieldMu.Unlock()
	if a.training.Noa != 0 {
		b.U8(42, a.training.Noa)
	}
	if a.maze.ID == noaVisit {
		s.templeScene(b)
		return
	}
	if a.maze.ID == 0 {
		a.mazeRev = s.mazeRev.Load()
		var list strings.Builder
		for _, e := range s.entrances(a) {
			row := fmt.Sprintf("%d,%d,%d;", e.Site.X, e.Site.Y, len(e.Plan))
			if list.Len()+len(row) > 255 {
				break
			}
			list.WriteString(row)
		}
		if list.Len() > 0 {
			_ = b.Str(33, list.String())
		}
		return
	}
	e := s.mazes[a.maze.ID]
	if e == nil {
		return
	}
	a.mazeRev = s.mazeRev.Load()
	f := a.maze.Floor
	index := e.Plan[f-1] - '0'
	prefab := s.pack.Mazes[index]
	b.U8(34, byte(f))
	b.U8(35, byte(len(e.Plan)))
	b.U8(36, index)
	_ = b.Str(37, prefab.Theme+" · "+prefab.Name)
	_ = b.Str(38, prefab.Mask)
	if f <= e.Cleared {
		state := byte(1)
		if f == len(e.Plan) {
			state = 2
			if e.lord {
				state = 3
			}
		}
		b.U8(39, state)
	}
	b.U16(40, uint16(mazeLevel(f)))
}

// Select the destination while holding fieldMu. Network and presence changes
// happen only after releasing it.
func (s *NxServer) mazeDestination(a *actor, verb byte) (mazeVisit, gateLink, int) {
	s.fieldMu.Lock()
	defer s.fieldMu.Unlock()
	v := a.maze
	fail := func(code int) (mazeVisit, gateLink, int) { return v, gateLink{}, code }
	now := time.Now().Unix()
	if verb == 14 && v.ID != 0 {
		return mazeVisit{}, gateLink{v.Site.Map, v.Site.X, v.Site.Y}, 0
	}
	if verb != 13 {
		return fail(contract.CodeRange)
	}
	if v.ID == 0 {
		for _, e := range s.entrances(a) {
			p := e.Site
			if e.Expires > now && cheb(a.x, a.y, p.X, p.Y) <= 1 {
				s.spawnFloor(e, 1)
				return mazeVisit{e.ID, p, 1}, gateLink{e.key(1), mazeStartX, mazeStartY}, 0
			}
		}
		return fail(contract.CodeRange)
	}
	e := s.mazes[v.ID]
	if e == nil || e.Expires <= now || cheb(a.x, a.y, mazeGoalX, mazeGoalY) > 1 {
		return fail(contract.CodeRange)
	}
	if v.Floor > e.Cleared {
		return fail(contract.CodeUnmet)
	}
	if v.Floor < len(e.Plan) {
		v.Floor++
		s.spawnFloor(e, v.Floor)
		return v, gateLink{e.key(v.Floor), mazeStartX, mazeStartY}, 0
	}
	if e.lord {
		return fail(contract.CodeClaimed)
	}
	e.lord = true
	m := worldBoss{a.zoneKey, "迷宫之主", mazeGoalX, mazeGoalY, min(200, mazeLevel(v.Floor)+10)}.spawn()
	m.Max *= 2
	m.HP = m.Max
	s.addEventMob(e, m)
	s.mazeRev.Add(1)
	return v, gateLink{}, 0
}

func (n *nxConn) mazeAction(verb byte) int {
	a := n.act
	if n.offered&contract.BitMaze == 0 || n.roadID != 0 || a.climb != nil || a.hp <= 0 {
		return contract.CodePhase
	}
	if verb == 15 {
		return n.chooseJobless()
	}
	v, to, code := n.s.mazeDestination(a, verb)
	if code != 0 {
		return code
	}
	if to.toMap != "" {
		a.maze = v
		n.relocate(to)
		n.savePlace()
	} else {
		n.writeSnapshot()
	}
	return 0
}

// Return every visitor, including idle players, on the next world tick.
// The durable position is always the original dig site.
func (n *nxConn) syncMaze() bool {
	a := n.act
	if n.offered&contract.BitMaze == 0 || a.mazeRev == n.s.mazeRev.Load() {
		return false
	}
	if a.maze.ID > 0 {
		n.s.fieldMu.Lock()
		gone := n.s.mazes[a.maze.ID] == nil
		n.s.fieldMu.Unlock()
		if gone {
			p := a.maze.Site
			a.maze = mazeVisit{}
			n.relocate(gateLink{p.Map, p.X, p.Y})
			n.savePlace()
			n.notice("迷宫已关闭，已返回入口。未过期的战利品也在这里。")
			return true
		}
	}
	if a.maze.ID != 0 || night.OpenHunt(a.zoneKey) {
		n.writeSnapshot()
	} else {
		a.mazeRev = n.s.mazeRev.Load()
	}
	return false
}
