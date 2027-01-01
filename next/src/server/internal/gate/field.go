package gate

import (
	"slices"
	"strings"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func zoneAt(mapKey string, x, y int) string {
	if mazeKey(mapKey) {
		if x >= 0 && y >= 0 && x < dataspec.MazeWidth && y < dataspec.MazeHeight {
			return mapKey + ".hall"
		}
		return ""
	}
	w, h, ok := dataspec.PublicMapSize(mapKey)
	if !ok || x < 0 || y < 0 || x >= w || y >= h {
		return ""
	}
	if dataspec.Town(mapKey) {
		return mapKey + ".center"
	}
	if mapKey == "tower" {
		return "tower.ruins"
	}
	return night.FieldZone(mapKey, x/dataspec.FieldWidth)
}

func parentOf(zone string) string {
	if i := strings.IndexByte(zone, '.'); i > 0 {
		return zone[:i]
	}
	return zone
}

func (s *NxServer) terrain(mapKey string) *dataspec.TerrainGrid {
	if s.pack == nil {
		return nil
	}
	if mapKey == noaMap {
		return s.pack.Temple.Grid
	}
	if mazeKey(mapKey) {
		return s.pack.Mazes[mapKey[4]-'0'].Grid
	}
	return s.pack.Terrain[mapKey]
}

func (s *NxServer) walkable(mapKey string, x, y int) bool {
	if zoneAt(mapKey, x, y) == "" {
		return false
	}
	if s.elevation != nil && mapKey == "royalia" {
		return s.elevation.id(position3{x, y, 0}) != 0
	}
	g := s.terrain(mapKey)
	return g != nil && !g.BlockedAt(x, y)
}

// An older save can be under a new fixture. Keep the player in the same zone.
func (s *NxServer) landing(key string, x, y int) (int, int) {
	if s.walkable(key, x, y) {
		return x, y
	}
	zone := zoneAt(key, x, y)
	for r := 1; r <= 8; r++ {
		for dx := -r; dx <= r; dx++ {
			dy := r - max(dx, -dx)
			for _, ny := range [...]int{y - dy, y + dy} {
				if zoneAt(key, x+dx, ny) == zone && s.walkable(key, x+dx, ny) {
					return x + dx, ny
				}
			}
		}
	}
	if dataspec.Town(key) {
		return birthX, birthY
	}
	return (x/dataspec.FieldWidth)*dataspec.FieldWidth + 8, 32
}

func (s *NxServer) zoneID(key string) uint32 {
	if s.pack == nil {
		return 0
	}
	for _, z := range s.pack.Zones {
		if z.Key == key {
			return uint32(z.ID)
		}
	}
	return 0
}

func campAt(mapKey string, x, y int) bool {
	if mazeKey(mapKey) {
		return cheb(x, y, mazeStartX, mazeStartY) <= 2
	}
	if mapKey == "tower" && (cheb(x, y, 87, 32) <= 5 || cheb(x, y, 48, 32) <= 3) {
		return true
	}
	if dataspec.Town(mapKey) {
		return true
	}
	if zoneAt(mapKey, x, y) == "" {
		return false
	}
	ox := (x / dataspec.FieldWidth) * dataspec.FieldWidth
	return cheb(x, y, ox+8, 32) <= 5 || cheb(x, y, ox+dataspec.EastCamp, 32) <= 5
}

type gateLink struct {
	toMap    string
	toX, toY int
}

type crossing struct {
	from string
	x, y int
	dest gateLink
}

var crossings = func() []crossing {
	out := []crossing{
		{"royalia", 3, 28, gateLink{"sylvan", 48, 28}},
		{"royalia", 92, 28, gateLink{"arcana", 48, 28}},
		{"sylvan", 48, 3, gateLink{"royalia", 48, 28}},
		{"arcana", 48, 3, gateLink{"royalia", 48, 28}},
		{"greenmarch", 188, 32, gateLink{"sands", 8, 32}},
		{"greenmarch", 183, 37, gateLink{"grassland", 200, 32}},
		{"grassland", 200, 37, gateLink{"greenmarch", 183, 32}},
		{"sands", 8, 27, gateLink{"greenmarch", 183, 32}},
		{"shadowmoor", 188, 32, gateLink{"cave", 8, 32}},
		{"cave", 8, 27, gateLink{"shadowmoor", 183, 32}},
	}
	for _, pair := range [][2]string{{"royalia", "grassland"}, {"arcana", "shadowmoor"}, {"sylvan", "greenmarch"}} {
		out = append(out, crossing{pair[0], 48, 57, gateLink{pair[1], 8, 32}}, crossing{pair[1], 3, 32, gateLink{pair[0], 48, 52}})
	}
	chain := []string{"grassland", "cave", "frostvalley", "elfwood", "tower", "sands", "wasteland"}
	for i, k := range chain[1:] {
		w, _, _ := dataspec.PublicMapSize(chain[i])
		out = append(out, crossing{chain[i], w - 4, 32, gateLink{k, 8, 32}}, crossing{k, 3, 32, gateLink{chain[i], w - 9, 32}})
	}
	return out
}()

func walkExit(mapKey string, x, y int) (gateLink, bool) {
	for _, g := range crossings {
		if g.from == mapKey && g.x == x && (g.y == y || g.y == 32 && y >= 30 && y <= 34) {
			return g.dest, true
		}
	}
	return gateLink{}, false
}

func gateTo(mapKey string, x, y int) (gateLink, bool) {
	for _, g := range crossings {
		if g.from != mapKey {
			continue
		}
		cx, cy := g.x, g.y
		if cy == 57 {
			cy -= 2
		}
		if cy == 32 {
			if cx == 3 {
				cx += 2
			} else {
				cx -= 2
			}
		}
		if cheb(x, y, cx, cy) <= 2 {
			return g.dest, true
		}
	}
	return gateLink{}, false
}

func shoalTooHigh(from, to string, level int) bool {
	return from == "greenmarch" && to == "sands" && level < night.ReefCrabLevel && progress.FieldXP(level, night.ReefCrabLevel, false) == 0
}

func (n *nxConn) travel(to gateLink) {
	if !n.s.walkable(to.toMap, to.toX, to.toY) {
		n.write(wire.MsgReject, rejectBody(n.act.seq, nil, contract.CodeRange, 0, 0))
		return
	}

	// Don't publish a destination which a reconnect cannot recover.
	if err := n.s.dir.SavePlace(n.act.cid, to.toMap, to.toX, to.toY, n.act.board, n.act.hp, 0); err != nil {
		n.write(wire.MsgReject, rejectBody(n.act.seq, nil, contract.CodeBusy, 0, 0))
		return
	}
	from := n.act.mapKey
	if dataspec.Town(to.toMap) {
		n.retryHuntProgress()
	}
	n.relocate(to)
	if n.offered&contract.BitFieldUI == 0 {
		return
	}
	a := n.act
	switch {
	case dataspec.Town(a.mapKey) && !dataspec.Town(from) && !a.trailDirty:
		n.notifyHuntBoard()
	case shoalTooHigh(from, a.mapKey, a.level):
		n.write(wire.MsgText, textBody(a.scene, 0, "浅海", "等级偏低，单独击杀无经验。走到(8,27)回林地。"))
	case from == "sands" && a.mapKey == "greenmarch" && a.level <= 20:
		n.write(wire.MsgText, textBody(a.scene, 0, "林地", "沿林地走到(183,37)可去狼谷。"))
	}
}
func (n *nxConn) relocate(to gateLink) {
	n.cancelEscort()
	n.act.resetFieldMotion()
	n.act.layer = 0
	n.act.mapKey = to.toMap
	n.act.x, n.act.y = to.toX, to.toY
	n.act.zoneKey = zoneAt(to.toMap, to.toX, to.toY)
	n.noteLocked()
	n.writeSnapshot()
}

func (a *actor) fieldPlace(hp int) nxstore.FieldPlace {
	p := nxstore.FieldPlace{MapKey: a.mapKey, X: a.x, Y: a.y, Board: a.board, HP: hp, Layer: a.layer}
	if a.maze.ID != 0 {
		site := a.maze.Site
		p.MapKey, p.X, p.Y, p.Layer = site.Map, site.X, site.Y, 0
	} else if a.climb != nil {
		p.MapKey, p.X, p.Y, p.Layer = "tower", 48, 32, 0
	}
	return p
}

func (n *nxConn) savePlace() {
	if n.act == nil {
		return
	}
	p := n.act.fieldPlace(n.act.hp)
	_ = n.s.dir.SavePlace(n.act.cid, p.MapKey, p.X, p.Y, p.Board, p.HP, p.Layer)
}

// Combat and loot have already resolved. Retry only the latest totals,
// not the kill, teaching items, or party distribution.
func (n *nxConn) saveKillProgress() {
	first := !n.act.trailDirty
	if n.saveTrail() != nil {
		n.act.trailDirty = true
		if first && n.offered&contract.BitFieldUI != 0 {
			n.write(wire.MsgText, textBody(n.act.scene, 0, "猎证", "猎证暂未保存。下次击杀、回城或领书时重试。"))
		}
	}
}

func (n *nxConn) retryHuntProgress() bool {
	return !n.act.trailDirty || n.saveTrail() == nil
}

func (n *nxConn) saveTrail() error {
	kit := 0
	if n.act.hunt.Book2 {
		kit = 1
		if n.act.hunt.Choice == "move" {
			kit = 2
		}
	}
	if n.act.hunt.Book3 {
		kit |= 4
	}
	if n.act.hunt.Book4 {
		kit |= 8
	}
	if err := n.s.dir.SaveTrail(n.act.cid, n.act.hunt.Beasts, n.act.hunt.Fangs, kit|n.act.advances); err != nil {
		return err
	}
	n.act.trailDirty = false
	return nil
}

func (n *nxConn) loadTrail() error {
	hp, beasts, fangs, kit, err := n.s.dir.Trail(n.act.cid)
	if err != nil {
		return err
	}
	if hp > 0 && hp <= n.act.maxHP {
		n.act.hp = hp
	}
	n.act.hunt.Beasts = beasts
	n.act.hunt.Fangs = fangs
	n.act.advances = kit & (496 | honoursMask<<honoursShift | pendingLessons)
	base := kit & 3
	if base == 1 || base == 2 {
		n.act.hunt.Book2 = true
		n.act.hunt.Choice = "stand"
		if base == 2 {
			n.act.hunt.Choice = "move"
		}
	}
	n.act.hunt.Book3 = kit&4 != 0
	n.act.hunt.Book4 = kit&8 != 0
	return nil
}

func (s *NxServer) primeMobs() {
	s.windTarget = make(map[int]int64)
	for _, m := range night.PopulateField(s.walkable) {
		if zoneAt(parentOf(m.Zone), m.X, m.Y) == m.Zone {
			s.mobs = append(s.mobs, m)
			if m.Slot == 0 && !m.Elite && night.OpenHunt(m.Zone) {
				s.practiceSpots = append(s.practiceSpots, practiceSpot{m.Zone, m.Name, m.Level, m.X, m.Y})
			}
		}
	}
	for _, boss := range atlas.Bosses {
		if s.walkable(parentOf(boss.Zone), boss.X, boss.Y) {
			s.mobs = append(s.mobs, boss.spawnWild())
		}
	}
	s.populateDelphi()
	s.eventStart = len(s.mobs)
	s.zoneMobs = make(map[string][]int)
	for i := range s.mobs {
		zone := s.mobs[i].Zone
		s.zoneMobs[zone] = append(s.zoneMobs[zone], i)
	}
	s.freezeMobsLocked()
}

func (s *NxServer) runMobs(stop <-chan struct{}) {
	t := time.NewTicker(time.Second / contract.TickHz)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			s.stepRoads()
			s.stepMobs()
		}
	}
}

type mobSnap struct {
	defence, reflect int
	aqua             bool
	c                *nxConn
	cid              int64
	scene, returns   uint32
	x, y, arm, level int
	zone             string
	safe             bool
	parryUntil       int
}

// A connection may move to another scene or respawn after the monster
// simulation releases fieldMu. Call while holding the connection lock.
func (sn mobSnap) canTakeHit() bool {
	a := sn.c.act
	return sn.c.roadID == 0 && a != nil && a.hp > 0 && a.climb == nil && a.cid == sn.cid &&
		a.scene == sn.scene && a.returns == sn.returns && a.zoneKey == sn.zone && !campAt(a.mapKey, a.x, a.y)
}

type focusPriority struct {
	target           *mobSnap
	taunted          bool
	damage, distance int
}

func (p focusPriority) beats(q focusPriority) bool {
	switch {
	case p.taunted != q.taunted:
		return p.taunted
	case p.damage != q.damage:
		return p.damage > q.damage
	case p.distance != q.distance:
		return p.distance < q.distance
	default:
		return p.target.cid < q.target.cid
	}
}

// Only check sight lines for contested pulls. A committed single-target
// attack never switches victims, even if another player just taunted.
func mobFocus(m *night.MobActor, snaps []mobSnap, locked int64, marked bool, blocked func(int, int) bool, threat threatWindow) (mobSnap, bool) {
	if len(snaps) <= 1 {
		// A lone player needs neither priority comparisons nor a sight test.
		if len(snaps) == 1 {
			sn := &snaps[0]
			if sn.zone == m.Zone && !sn.safe && (m.Wind == 0 || marked || sn.cid == locked) {
				return *sn, sn.cid != 0
			}
		}
		return mobSnap{}, false
	}
	if m.Wind > 0 && !marked {
		for i := range snaps {
			sn := &snaps[i]
			if sn.cid == locked && sn.zone == m.Zone && !sn.safe {
				return *sn, true
			}
		}
		return mobSnap{}, false
	}
	if m.Wind != 0 {
		threat = nil
	}
	// Keep the winning rank instead of reading both threat records for
	// every comparison. On retry, skip the blocked winner and test sight.
	pick := func(skip *mobSnap) (*mobSnap, bool) {
		var best focusPriority
		contested := false
		for i := range snaps {
			sn := &snaps[i]
			if sn.zone != m.Zone || sn.safe || skip != nil && skip.cid == sn.cid {
				continue
			}
			dx, dy := sn.x-m.X, sn.y-m.Y
			p := focusPriority{target: sn, distance: dx*dx + dy*dy}
			if len(threat) > 0 {
				if source := threat[sn.cid]; source != nil {
					p.taunted, p.damage = source.tauntUntil != 0, source.total
				}
			}
			if best.target != nil {
				contested = true
				if !p.beats(best) {
					continue
				}
			}
			if skip == nil || m.CanFocus(sn.x, sn.y, blocked) {
				best = p
			}
		}
		return best.target, contested
	}
	best, contested := pick(nil)
	if best == nil {
		return mobSnap{}, false
	}
	if m.Wind == 0 && contested && !m.CanFocus(best.x, best.y, blocked) {
		if alternative, _ := pick(best); alternative != nil {
			return *alternative, true
		}
	}
	return *best, true
}

// Losing a single-target windup does not end a fight if another player
// is still in pursuit range. That player needs a new, full warning.
func otherTarget(m *night.MobActor, snaps []mobSnap, blocked func(int, int) bool) bool {
	for _, sn := range snaps {
		if sn.zone == m.Zone && !sn.safe && m.CanFocus(sn.x, sn.y, blocked) {
			return true
		}
	}
	return false
}

// The three windows differ in length, but none can outlive the fight.
func (s *NxServer) clearEncounter(index int) {
	delete(s.threat, index)
	delete(s.hitRoster, index)
	delete(s.firstHit, index)
}

// Resolve every occupant from the same final windup tick. Commit one
// successful impact so each web, wave and recovery starts only once.
// Empty markers fall back to the normal miss and recovery logic.
func hitAreaMarker(m *night.MobActor, marker mobLock, now int, snaps []mobSnap, blocked func(int, int) bool, hurts map[int64]int) bool {
	attack := *m
	var struck int64
	for _, sn := range snaps {
		if sn.zone != attack.Zone || sn.safe || !marker.covers(sn.x, sn.y) {
			continue
		}
		impact := attack
		if dmg := impact.Tick(now, sn.x, sn.y, sn.arm, false, blocked); dmg > 0 {
			hurts[sn.cid] += sn.elemental(attack.Name, levelDamage(dmg, sn.level, attack.Level))
			if struck == 0 || sn.cid < struck {
				*m, struck = impact, sn.cid
			}
		}
	}
	return struck != 0
}

// A shop transaction, roster operation or private tower battle cannot
// change a field monster's target. Do not wait on those connection locks.
// Unpublished actors still go through the complete check below.
func (s *NxServer) fieldAudience(out []*nxConn) []*nxConn {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.conns {
		if key := c.deliveryMap.Load(); key != nil && (*key == "" || dataspec.Town(*key)) {
			continue
		}
		out = append(out, c)
	}
	return out
}

type mobSpan struct{ first, end int }

// Group copies for this tick only. Target and damage rules do not depend
// on connection order. Indices let small fields keep the snapshots local.
func indexMobSnaps(snaps []mobSnap, zones map[string]mobSpan) {
	if len(snaps) < 8 {
		// Skip sorting a small group but still index a lone party.
		for i := 1; i < len(snaps); i++ {
			if snaps[i].zone != snaps[0].zone {
				return
			}
		}
	} else {
		slices.SortFunc(snaps, func(a, b mobSnap) int { return strings.Compare(a.zone, b.zone) })
	}
	for i := 0; i < len(snaps); {
		end := i + 1
		for end < len(snaps) && snaps[end].zone == snaps[i].zone {
			end++
		}
		zones[snaps[i].zone] = mobSpan{i, end}
		i = end
	}
}

func (s *NxServer) stepMobs() {
	s.sweepGround()
	var peers [24]*nxConn
	conns := s.fieldAudience(peers[:0])
	var players [len(peers)]mobSnap
	snaps := players[:0]
	if len(conns) > cap(snaps) {
		snaps = make([]mobSnap, 0, len(conns))
	}
	hasTargets := false
	for _, c := range conns {
		// 在场连接的网络写已移出锁。略过目标会误清怪物的攻击前摇。
		c.mu.Lock()
		if c.act != nil && c.act.hp > 0 && c.roadID == 0 && c.act.climb == nil && !dataspec.Town(c.act.mapKey) {
			safe := campAt(c.act.mapKey, c.act.x, c.act.y)
			hasTargets = hasTargets || !safe
			snaps = append(snaps, mobSnap{
				scene: c.act.scene, returns: c.act.returns,
				c: c, cid: c.act.cid, x: c.act.x, y: c.act.y, arm: c.act.arm, level: c.act.level,
				zone: c.act.zoneKey, safe: safe, aqua: c.act.legend == 38, defence: c.act.gearStats.suit.Bonus(), reflect: c.act.gearStats.reflect, parryUntil: c.act.parryUntil,
			})
		}
		c.mu.Unlock()
	}
	byZone := make(map[string]mobSpan)
	indexMobSnaps(snaps, byZone)
	now := int(s.cap.Tick())
	hurts := map[int64]int{}
	sources := map[int64][]retaliation{}
	var parried map[int64]int
	wall := time.Now().Unix()
	s.fieldMu.Lock()
	s.expireEvents(wall)
	s.advanceRescue(wall, snaps)
	round := s.rescue.current
	// Cached only for this tick. Adjacent spawns usually share a zone,
	// while bosses and reused event slots may return to a previous one.
	indexed := len(byZone) > 0
	local := snaps
	var lastZone string
	for i := range s.mobs {
		m := &s.mobs[i]
		// Before the minimum respawn time no player can affect this slot.
		if m.Zone == "" || m.HP <= 0 && (m.RespawnIn(now) > 0 || m.Elite && mazeKey(m.Zone) && m.Zone != noaZone) {
			delete(s.windTarget, i)
			continue
		}
		if c, _ := s.rescue.convoy(i); c != nil && (m.HP <= 0 || c.Phase != nxstore.RescueStopped && c.Phase != nxstore.RescuePortal) {
			delete(s.windTarget, i)
			continue
		}
		if indexed && lastZone != m.Zone {
			lastZone = m.Zone
			span := byZone[lastZone]
			local = snaps[span.first:span.end]
		}
		if m.HP <= 0 {
			// 以出生点附近的所有玩家判定保护区，不能只看离尸体最近的一人。
			protected := false
			for _, sn := range local {
				if sn.zone == m.Zone && blocksRespawn(sn.x, sn.y, m.BornX, m.BornY) {
					protected = true
					break
				}
			}
			if !protected {
				m.Tick(now, -100, -100, 0, true, nil)
			}
			delete(s.windTarget, i)
			continue
		}
		parent := parentOf(m.Zone)
		// A ground warning survives a retreat while other players remain.
		var marker mobLock
		var marked bool
		if m.Wind > 0 {
			marker, marked = areaMarker(m)
		}
		blocked := func(x, y int) bool {
			return zoneAt(parent, x, y) != m.Zone || !s.walkable(parent, x, y) || mazeKey(parent) && campAt(parent, x, y)
		}
		threat := s.recentThreat(i, uint64(now), m.Zone, local)
		var target mobSnap
		var found bool
		if hasTargets && len(local) > 0 {
			target, found = mobFocus(m, local, s.windTarget[i], marked, blocked, threat)
		}
		if !found {
			delete(s.windTarget, i)
			if m.Wind > 0 && !marked && otherTarget(m, local, blocked) {
				m.CancelAttack()
				continue
			}
			if m.Engaged() || s.hitRoster[i] != nil {
				s.clearEncounter(i)
			}
			m.Disengage(blocked)
			continue
		}
		px, py, arm, level, cid := target.x, target.y, target.arm, target.level, target.cid
		if marked && m.Wind == 1 {
			// Stones and venom apply all damage via After below. Finish
			// the cast at its original aim, then check each occupant.
			if m.Tactic == night.Stones || m.Tactic == night.Hydra {
				px, py = marker.x, marker.y
			} else if hitAreaMarker(m, marker, now, local, blocked, hurts) {
				delete(s.windTarget, i)
				continue
			}
		}
		m.PlanRing(px, py, s.mobs, blocked)
		if m.Tactic == night.Flank {
			m.PlanFlank(px, py, s.mobs, blocked)
		}
		engaged := m.Engaged()
		dmg := m.Tick(now, px, py, arm, false, blocked)
		if engaged && !m.Engaged() {
			// A player can leave the leash without leaving this zone.
			s.clearEncounter(i)
		}
		if m.Wind > 0 {
			s.windTarget[i] = cid
		} else {
			delete(s.windTarget, i)
		}
		if (m.Tactic == night.Stones || m.Tactic == night.Pillar) && m.After > 0 {
			for _, sn := range local {
				if sn.zone == m.Zone && !sn.safe {
					hurts[sn.cid] += sn.elemental(m.Name, levelDamage(m.Rockfall(sn.x, sn.y, sn.arm)+m.PillarWave(sn.x, sn.y, sn.arm), sn.level, m.Level))
				}
			}
		}
		if m.Tactic == night.Hydra && m.After == night.VenomImpact {
			for _, sn := range local {
				if sn.zone == m.Zone && !sn.safe && cheb(sn.x, sn.y, m.AimX, m.AimY) <= 1 &&
					clearRay(m.X, m.Y, sn.x, sn.y, func(x, y int) bool { return s.walkable(parent, x, y) }) {
					hit := night.Strike(m.Atk, 16000, sn.arm, m.Level, night.B, false, false, false)
					hurts[sn.cid] += sn.elemental(m.Name, levelDamage(hit, sn.level, m.Level))
				}
			}
		}
		if dmg > 0 && m.Tactic == night.Flank && m.Flanked(px, py, s.mobs) {
			dmg *= 2
		}
		if dmg > 0 && (m.Tactic == night.Silk || mazeKey(parent)) && !clearRay(m.X, m.Y, px, py, func(x, y int) bool { return s.walkable(parent, x, y) }) {
			dmg = 0
		}
		if dmg > 0 && !avoids(cid, i, now, target.defence) {
			dmg = target.elemental(m.Name, levelDamage(dmg, level, m.Level))
			hurts[cid] += dmg
			parry := target.canParry(now, m, marked) && parried[cid] == 0
			if target.reflect > 0 {
				sources[cid] = append(sources[cid], retaliation{i, dmg, m.Life(), parry})
			}
			if parry {
				if parried == nil {
					parried = make(map[int64]int)
				}
				parried[cid] = dmg
			}
		}
	}
	s.freezeMobsAtLocked(now)
	s.fieldMu.Unlock()
	s.publishRescue(round, wall)
	for _, sn := range snaps {
		dmg := hurts[sn.cid]
		if dmg <= 0 {
			continue
		}
		sn.c.mu.Lock()
		if sn.canTakeHit() {
			blocked := parried[sn.cid] > 0 && sn.c.blockDirect(sn.parryUntil)
			if blocked {
				dmg -= parried[sn.cid]
			}
			sn.c.suffer(dmg, sources[sn.cid], blocked)
		}
		sn.c.mu.Unlock()
	}
}

// Trivial hunts do not restore HP/MP. Ease incoming hits when revisiting
// them, without restoring XP, rune drops or on-kill healing.
func levelDamage(hit, level, mob int) int {
	if hit <= 0 || level-mob <= 20 {
		return hit
	}
	return max(1, hit*(100-min(75, 4*(level-mob-20)))/100)
}

// Front-line characters take more simultaneous strikes at melee range.
func (a *actor) fieldDamage(dmg, now int) int {
	switch a.job {
	case 1:
		dmg = max(1, dmg*60/100)
	case 90:
		dmg = max(1, dmg*(63-min(10, max(0, 70-a.level)/2))/100)
	case 5:
		dmg = max(1, dmg*(74-min(12, max(0, 70-a.level)/2))/100)
	case 2, 6:
		dmg = max(1, dmg*90/100)
	case 4:
		// Help a new priest finish the first few wolves. Halve the
		// reduction at level 4 and retire it at the first farm checkpoint.
		if dmg > 0 && a.level < 5 && night.OpenHunt(a.zoneKey) && a.climb == nil && a.maze.ID == 0 {
			reduction := min(2, 5-a.level) * 10
			dmg = max(1, dmg*(100-reduction)/100)
		}
	}
	// Protect beginners while they learn to kite. Only public hunts use
	// the stronger mage curve. Private encounters keep their old values.
	if (a.job == 2 || a.job == 3) && a.level < 40 && night.OpenHunt(a.zoneKey) && a.climb == nil && a.maze.ID == 0 {
		cut := min(5, (40-a.level)/4)
		if a.job == 2 {
			cut = min(10, (40-a.level)/2)
		}
		dmg = max(1, dmg*(100-cut)/100)
	}
	return a.runicHit(dmg, now)
}

func (n *nxConn) hurt(dmg int) {
	if dmg <= 0 {
		return
	}
	a := n.act
	// Check before this hit, not after a lethal hit refills HP at camp.
	// A level-up or a teammate may have closed the original deficit.
	if a.hp >= a.maxHP {
		a.shortDose = false
		a.bigDoseGain = 0
	} else if a.bigDoseGain > 0 {
		// A partial heal can erase part of the difference between doses.
		// Later injuries cannot bring it back.
		a.bigDoseGain = min(a.bigDoseGain, a.maxHP-a.hp)
	}
	now := int(n.s.cap.Tick())
	dmg = a.fieldDamage(dmg, now)
	if dmg == 0 {
		n.writeSnapshot()
		return
	}
	overkill := dmg - a.hp
	if overkill >= 0 && n.offered&contract.BitFieldUI != 0 && a.climb == nil {
		a.resetLifeMotion()
		a.downUntil = now + 3*contract.TickHz
		a.overkill = overkill
		a.hp = 0
		n.noteLocked()
		n.writeSnapshot()
		return
	}
	n.applyImpact(dmg, now)
}

func (n *nxConn) resolveDown() {
	a := n.act
	a.downUntil = 0
	n.applyImpact(a.overkill, int(n.s.cap.Tick()))
	if a.hp == 0 {
		a.downUntil = int(n.s.cap.Tick()) + contract.TickHz
	}
}
func (n *nxConn) applyImpact(dmg, now int) {
	a := n.act
	overkill := dmg - a.hp
	down := overkill >= 0
	hit := nxstore.FieldImpact{MapKey: a.mapKey, X: a.x, Y: a.y, Board: a.board, HP: a.hp - dmg, Layer: a.layer, CampPenalty: down && a.level > 20}
	if a.climb != nil {
		hit.X, hit.Y = 48, 32
	}
	if down {
		hit.HP, hit.Layer = a.maxHP, 0
		if dataspec.Town(a.mapKey) {
			hit.X, hit.Y = birthX, birthY
		} else {
			if a.climb == nil {
				hit.X, hit.Y = (a.x/dataspec.FieldWidth)*dataspec.FieldWidth+8, 32
			}
		}
	}
	if a.maze.ID != 0 {
		p := a.maze.Site
		hit.MapKey, hit.X, hit.Y = p.Map, p.X, p.Y
	}
	var rev int64
	var err error
	if hit.CampPenalty || a.wearableArmour {
		hit.Roll = night.Basis(a.cid, 0, int(n.s.cap.Tick()), "item.wear")
		rev, err = n.s.dir.SaveImpact(a.cid, hit)
	} else {
		err = n.s.dir.SavePlace(a.cid, hit.MapKey, hit.X, hit.Y, hit.Board, hit.HP, hit.Layer)
	}
	if err != nil {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeMissing, 0, 0))
		return
	}
	if rev > 0 {
		a.bagRev = rev
	}
	privateTower := a.climb != nil
	if privateTower {
		if down {
			a.changeFloor(0)
		} else {
			hit.X, hit.Y = a.x, a.y
		}
	} else if down {
		a.resetLifeMotion()
	}
	if a.maze.ID != 0 {
		hit.X, hit.Y = a.x, a.y
		if down {
			hit.X, hit.Y = mazeStartX, mazeStartY
		}
	}
	a.restReady = 0
	a.hp, a.x, a.y, a.layer = hit.HP, hit.X, hit.Y, hit.Layer
	if down {
		n.cancelEscort()
		a.returns++
		a.swing = night.Swing{}
		a.zoneKey = zoneAt(a.mapKey, a.x, a.y)
	}
	n.noteLocked()
	n.writeSnapshot()
	if down && !privateTower {
		n.notifyHuntReturn(now, overkill)
	}
}

// C03 §2.3. Freeze offensive stats at commitment. Geometry, armour, facing
// and the individual target's critical roll still belong to each impact.
type strikePower struct {
	attack, level, critBonus int
	mastery                  jobMastery
	spent                    int // points paid at commitment, shared by all finisher segments
	hands                    nxstore.CastHands
}

// Previews are side-effect free. Pay once after validation at the end of
// windup, even if every later segment misses. An empty finisher still works.
func (a *actor) previewCoeff(id, base int) int {
	switch id {
	case night.PiercingShot:
		return a.focus.Coeff(base)
	case 406, 505, 506:
		return base * (100 + 6*a.charge) / 100
	}
	return base
}

func (a *actor) commitStrike(id, base int) (int, strikePower) {
	coeff, power := a.previewCoeff(id, base), a.skillPower(id)
	switch id {
	case night.PiercingShot:
		a.focus.Reset()
	case 406, 505, 506:
		power.spent = a.charge
		a.charge, a.lastSkill = 0, 0
	}
	return coeff, power
}

// The beta schools use direct skills and whole stacks. A job tier never
// adds stacks, modifies the listed skill coefficient or applies twice to
// derived hits. The jobless path still uses its original learned skills.
type jobMastery int

func (m jobMastery) apply(base int) int { return base * (100 + int(m)) / 100 }

func (a *actor) skillPower(id int) strikePower {
	power := a.strikePower()
	if id > 0 && id/100 == a.job {
		power.mastery = jobMastery(progress.MasteryTier("job", a.training.Job, a.level))
		// One temporary rank on the matching skill only. Snapshot it
		// with the job bonus at commitment, including shields and heals.
		if id == a.offhand.skill {
			power.mastery += 8
		}
	}
	return power
}

func (a *actor) strikePower() strikePower {
	attack, valid := a.attack()
	if !valid {
		attack = 0
	}
	return strikePower{attack: attack, level: a.level, critBonus: a.runes.hit + a.offhand.crit + 100*(a.luckScale(a.gearStats.luck)+a.gearStats.suit.Bonus()), hands: a.hands}
}

func (p strikePower) damage(a *actor, m *night.MobActor, eid uint32, coeff int) (int, bool) {
	crit := eid != 0 && a.cid != 0 && night.Basis(a.cid, eid, a.critTick, "crit") < 1000+p.critBonus
	direct := p.mastery.apply(night.Raw(p.attack, coeff))
	raw := night.ResolveStrike(direct, m.Armor, p.level, night.B, crit, false, false)
	if a.legend == 38 && undead(m.Name) {
		raw *= 2
	}
	return m.Incoming(a.x, a.y, raw), crit
}

// strike 优先锁定明确目标，仅 target=0 自动选择最近的可及目标。reach 为 0 时用普攻距离。
// useSwing 为真时使用起手时主手武器的普攻间隔；技能冷却由调用方另记。
// 没有目标，或普攻还在间隔里时，dmg 为 0，也不开始普攻冷却。
func (s *NxServer) strike(a *actor, coeff, reach int, useSwing bool, target uint32) (dmg int, eid uint32, killed, elite bool, level, mx, my int) {
	h := s.strikeOne(a, coeff, reach, useSwing, target)
	return h.dmg, h.eid, h.killed, h.elite, h.level, h.mx, h.my
}

func (s *NxServer) strikeOne(a *actor, coeff, reach int, useSwing bool, target uint32) landHit {
	return s.strikePoint(a, pendSeg{coeff: coeff, reach: reach, target: target}, useSwing)
}

func (s *NxServer) strikePoint(a *actor, seg pendSeg, useSwing bool) landHit {
	s.fieldMu.Lock()
	defer s.fieldMu.Unlock()
	coeff, reach, target := seg.coeff, seg.reach, seg.target
	mobs := a.foes(s)
	if coeff <= 0 {
		coeff = night.B
	}
	best := s.pointTarget(a, mobs, target, reach)
	if best < 0 {
		return landHit{}
	}
	ticks, _ := night.BasicProfile(a.mainTemplate)
	if useSwing && !a.swing.BeginWeapon(int(s.cap.Tick()), ticks) {
		return landHit{}
	}
	m := &mobs[best]
	power := seg.powerFor(a)
	if power.attack <= 0 {
		return landHit{}
	}
	dealt, crit := power.damage(a, m, uint32(best+1), coeff)
	if seg.skill == 9007 {
		dealt, crit = flashDamage(m, power, night.Basis(a.cid, uint32(best+1), a.critTick, "novan.flash")), true
	}
	if useSwing {
		dealt = night.BasicDamage(dealt, ticks)
	}
	before := m.HP
	hit := s.resolveHit(a, m, best, dealt)
	a.contact(m, hit, before-m.HP, int(s.cap.Tick()))
	hit.critical = crit
	if seg.skill == night.Fireball && hit.dmg > 0 && !hit.killed {
		a.ignite(m, hit.eid, seg, power)
	}
	return hit
}

func (a *actor) attack() (int, bool) {
	naked, ok := a.naked(a.level)
	if !ok {
		return 0, false
	}
	eff, _, _ := progress.Effective(a.invested, a.level)
	power, ok := progress.MainAttack(a.baseJob(), naked, eff, a.weaponBonus)
	return power * a.attackPercent() / 100, ok
}

func (a *actor) attackPercent() int {
	// Spellcasters lose more casts to windup against late mixed packs.
	if a.job == 2 || a.job == 4 || a.job == 6 {
		return 100 + min(23, max(0, a.level-75)/2)
	}
	return 100
}

func inReach(job, dx, dy, reach int) bool {
	if reach <= 0 {
		return night.BasicReach(job, dx, dy)
	}
	return night.InReach(dx, dy, reach)
}

// landHit 是一次段结算对一个目标的落地结果。eid 为 0 表示空放未中。
type landHit struct {
	source   string
	hits     attackers
	first    *huntClaim
	dmg      int
	eid      uint32
	critical bool
	ember    bool
	killed   bool
	elite    bool
	level    int
	mx       int
	my       int
}

// Reach checks the chosen centre at commit. The blast may extend beyond
// casting range, but never around walls, across zones or onto dead mobs.
// Resolve each selected target and its skill effect under one world lock.
// No targets still produces a miss without refunding committed mana.
func (s *NxServer) strikeArea(a *actor, seg pendSeg, sh night.Shape, locked bool) []landHit {
	s.fieldMu.Lock()
	defer s.fieldMu.Unlock()
	return s.strikeAreaLocked(a, seg, sh, locked)
}

func (s *NxServer) strikeAreaLocked(a *actor, seg pendSeg, sh night.Shape, locked bool) []landHit {
	coeff, reach, aim := seg.coeff, seg.reach, seg.aim
	mobs := a.foes(s)
	x, y := a.x, a.y
	if locked {
		x, y = aim.x, aim.y
		// A walk can change hunting zones without loading another map.
		// Recheck each pulse against its centre. Private tower floors
		// have their own monster list and do not use the public grid.
		if a.climb == nil && zoneAt(a.mapKey, x, y) != a.zoneKey {
			return []landHit{{}}
		}
	}
	if coeff <= 0 {
		coeff = night.B
	}
	var near [8]night.Cand
	cands := near[:0]
	s.visitZone(a, mobs, func(i int, m *night.MobActor) {
		dx, dy := m.X-x, m.Y-y
		if locked {
			if !night.InReach(dx, dy, sh.R1) || !clearRay(x, y, m.X, m.Y, func(x, y int) bool { return a.canStand(s, x, y) }) {
				return
			}
		} else if !s.canHit(a, m, reach) {
			return
		}
		// A ground step ends at the selected cell, even on a short click.
		// Clip by exact projection before the usual line width and cap.
		if lineStep(seg.skill) && a.castStep && (m.X-aim.x)*(aim.x-x)+(m.Y-aim.y)*(aim.y-y) > 0 {
			return
		}
		eid := uint32(i + 1)
		cands = append(cands, night.Cand{Eid: eid, Selected: eid == seg.target, X: dx * 1000, Y: dy * 1000})
	})
	picked := aim.pick(sh, a.x, a.y, cands)
	if len(picked) == 0 {
		return []landHit{{}}
	}
	power := seg.powerFor(a)
	if power.attack <= 0 {
		return []landHit{{}}
	}
	out := make([]landHit, 0, len(picked))
	for _, c := range picked {
		m := &mobs[c.Eid-1]
		dealt, crit := power.damage(a, m, c.Eid, coeff)
		index := int(c.Eid) - 1
		before := m.HP
		hit := s.resolveHit(a, m, index, dealt)
		a.contact(m, hit, before-m.HP, int(s.cap.Tick()))
		hit.critical = crit
		if a.climb == nil && m.HP > 0 && m.HP < before {
			switch {
			case seg.skill == night.LeapStrike && a.job == 1, seg.skill == night.IceFall && a.job == 2:
				m.SlowField(seg.at, seg.skill, respawnObjective(m))
			case seg.skill == night.FrostNova && a.job == 2 && !respawnObjective(m):
				m.BindFrost(seg.at)
			case seg.skill == 104 && a.job == 1 && !m.Elite && !m.WorldBoss:
				s.threat[index].warCry(a.cid)
			}
		}
		out = append(out, hit)
	}
	return out
}

func (s *NxServer) moveRate(a *actor) int {
	speed := stepMilli
	if a.walking {
		speed = walkMilli
	}
	if a.zoneKey != "cave.well" && a.maze.ID <= 0 || campAt(a.mapKey, a.x, a.y) {
		return speed
	}
	s.fieldMu.Lock()
	defer s.fieldMu.Unlock()
	webbed := func(i int) bool {
		m := &s.mobs[i]
		return m.Zone == a.zoneKey && m.Webbed(a.x, a.y)
	}
	// Swamp floors also spawn web casters. Only visit this event's
	// slots and match the exact floor, even when layouts repeat.
	if a.maze.ID > 0 {
		if e := s.mazes[a.maze.ID]; e != nil {
			for _, i := range e.slots {
				if webbed(i) {
					return speed / 2
				}
			}
		}
		return speed
	}
	for i := range s.mobs {
		if webbed(i) {
			return speed / 2
		}
	}
	return speed
}
