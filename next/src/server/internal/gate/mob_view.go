package gate

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"unicode/utf8"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/wire"
)

// Freeze once per world update under fieldMu. All viewers consume the same
// immutable zone rows. No socket writes from the monster loop.
type mobView struct {
	revision    uint32
	rows, tells []string
	hits        []uint8
	positions   [][2]int
	locks       []mobLock
	objectives  []respawnView
	rowBytes    int
}

// One key per public EID. Compare fields used on the wire or when
// selecting the viewer's rows. A dead slot is empty even when its
// actor still remembers a previous occupant.
type mobViewKey struct {
	target                     int64 // single-target warning priority only, never encoded
	zone, name                 string
	x, y, hp, max, wind, level int
	tactic, aimX, aimY, after  int
	kind, hits                 byte
	elite                      bool
}

func mobKey(m *night.MobActor) mobViewKey {
	return mobViewKey{
		zone: m.Zone, name: m.Name, x: m.X, y: m.Y, hp: m.HP, max: m.Max, wind: m.Wind, level: m.Level,
		tactic: m.Tactic, aimX: m.AimX, aimY: m.AimY, after: m.After,
		kind: m.Kind, hits: m.ObstacleHits, elite: m.Elite,
	}
}

func publicMobKey(m *night.MobActor) mobViewKey {
	if m.HP <= 0 {
		return mobViewKey{}
	}
	key := mobKey(m)
	switch m.Tactic {
	case night.Pillar:
		key.aimX, key.aimY = m.HomeX, m.HomeY
	case night.Scales:
		key.aimX, key.aimY = m.X+m.FaceX, m.Y+m.FaceY
	}
	return key
}

func (v *mobView) appendMob(eid int, m mobViewKey) {
	// Store the base row and its optional tactical suffix in one string.
	var buf [96]byte
	row := strconv.AppendInt(buf[:0], int64(eid), 10)
	for _, n := range [...]int{m.x, m.y, m.hp, m.max, m.wind, m.level} {
		row = strconv.AppendInt(append(row, ','), int64(n), 10)
	}
	row = utf8.AppendRune(append(row, ','), rune(m.kind))
	row = strconv.AppendBool(append(row, ','), m.elite)
	row = append(append(row, ','), m.name...)
	split := len(row)
	for _, n := range [...]int{m.tactic, m.aimX, m.aimY, m.after} {
		row = strconv.AppendInt(append(row, ','), int64(n), 10)
	}
	line := string(row)
	v.rows = append(v.rows, line[:split])
	v.hits = append(v.hits, m.hits)
	v.tells = append(v.tells, line[split:])
}

// Only compare the values which reach the client. Internal movement
// budgets and other AI state can change without a visible update.
func (v mobView) sameProjection(other mobView) bool {
	return slices.Equal(v.rows, other.rows) && slices.Equal(v.tells, other.tells) && slices.Equal(v.hits, other.hits)
}

type mobLock struct {
	target           int64 // zero for ground effects
	row, x, y, ticks int
	inner, outer     int
	cross            bool
}

func (l mobLock) threatens(cid int64, x, y int) bool {
	if l.target != 0 {
		return l.target == cid
	}
	return l.covers(x, y)
}

func (l mobLock) covers(x, y int) bool {
	d := cheb(x, y, l.x, l.y)
	return d >= l.inner && d <= l.outer && (!l.cross || l.x == x || l.y == y)
}

// Ground locks determine both the set of potential victims and which
// warnings stay on the page. Never retain a pointer to the live mob.
func areaMarker(m *night.MobActor) (mobLock, bool) {
	l := mobLock{x: m.AimX, y: m.AimY, ticks: m.Wind}
	switch m.Tactic {
	case night.Hydra:
		l.outer = 1
	case night.Web:
		l.outer = 1
		if m.Wind == 0 && m.After > 0 {
			// Lingering web slows movement but cannot deal another hit.
			l.ticks = math.MaxInt - 1
		}
	case night.Stones:
		l.outer, l.cross = 1, true
		if m.Wind == 0 && m.After >= 20 {
			// The first rock lands at 40, the second at 20.
			l.ticks = max(1, m.After-20)
		}
	case night.Pillar:
		if m.Wind > 0 {
			l.x, l.y, l.outer = m.X, m.Y, 2
		} else if m.Elite && m.After > 0 {
			// The wave radiates from the pillar, leaving a safe 3x3 core.
			l.x, l.y, l.inner, l.outer = m.HomeX, m.HomeY, 2, 3
			l.ticks = max(1, m.After-1)
		}
	case night.Meteor:
		// The locked cell alone is dangerous.
	default:
		if !m.Slam() {
			return mobLock{}, false
		}
		if m.After > 0 {
			l.outer, l.cross = 1, true
		}
	}
	return l, l.ticks > 0
}

func (s *NxServer) freezeMobsLocked() {
	now := 0
	if s.cap != nil {
		now = int(s.cap.Tick())
	}
	s.freezeMobsAtLocked(now)
}

func (s *NxServer) freezeMobsAtLocked(now int) {
	// Compare by slot before formatting. A move marks both zones, including
	// an old zone that has just lost its final visible mob.
	dirty := map[string]*mobView{}
	mark := func(zone string) {
		if dirty[zone] != nil {
			return
		}
		n := len(s.views[zone].rows)
		dirty[zone] = &mobView{
			rows: make([]string, 0, n), tells: make([]string, 0, n),
			hits: make([]byte, 0, n), positions: make([][2]int, 0, n),
		}
	}
	clocks := map[string][]respawnView{}
	if extra := len(s.mobs) - len(s.mobKeys); extra > 0 {
		s.mobKeys = append(s.mobKeys, make([]mobViewKey, extra)...)
	}
	for i, old := range s.mobKeys {
		var key mobViewKey
		if i < len(s.mobs) {
			m := &s.mobs[i]
			key = publicMobKey(m)
			if key.wind > 0 {
				if _, area := areaMarker(m); !area {
					key.target = s.windTarget[i]
				}
			}
			if respawnObjective(m) {
				v, ok := s.views[m.Zone]
				clock := respawnView{eid: uint32(i + 1), name: m.Name, x: m.BornX, y: m.BornY, dead: m.HP <= 0, left: m.RespawnIn(now)}
				group := clocks[m.Zone]
				if len(group) == 0 && len(v.objectives) == 1 && v.objectives[0] == clock {
					// One unchanged objective is common. Cap the shared slice
					// so appending a second one cannot affect prior readers.
					clocks[m.Zone] = v.objectives[:1:1]
				} else {
					clocks[m.Zone] = append(group, clock)
				}
				if !ok {
					mark(m.Zone)
				}
			}
		}
		if key == old {
			continue
		}
		if old.hp > 0 && (key.hp == 0 || key.zone != old.zone) {
			if _, ok := s.views[old.zone]; ok {
				mark(old.zone)
			}
		}
		if key.hp > 0 {
			mark(key.zone)
		}
		s.mobKeys[i] = key
	}
	s.mobKeys = s.mobKeys[:len(s.mobs)]
	// Readers copy a zone's header under fieldMu, then release the lock.
	// Replace changed entries only. Never mutate a previously published
	// slice, even when just the objective countdown changed.
	if s.views == nil && len(dirty) > 0 {
		s.views = make(map[string]mobView, len(dirty))
	}
	for zone, v := range s.views {
		if dirty[zone] == nil && !slices.Equal(v.objectives, clocks[zone]) {
			v.objectives = clocks[zone]
			s.views[zone] = v
		}
	}
	if len(dirty) > 0 {
		for i, key := range s.mobKeys {
			v := dirty[key.zone]
			if v == nil || key.hp <= 0 {
				continue
			}
			m := &s.mobs[i]
			v.positions = append(v.positions, [2]int{key.x, key.y})
			v.appendMob(i+1, key)
			if key.target != 0 {
				v.locks = append(v.locks, mobLock{row: len(v.rows) - 1, target: key.target, ticks: key.wind})
			} else if m.Wind > 0 || m.After > 0 {
				if l, ok := areaMarker(m); ok {
					l.row = len(v.rows) - 1
					v.locks = append(v.locks, l)
				}
			}
			v.rowBytes += v.rowSize(len(v.rows) - 1)
		}
		s.mobRevision++
		for zone, v := range dirty {
			v.revision = s.mobRevision
			v.objectives = clocks[zone]
			s.views[zone] = *v
		}
	}
}

// Handheld clients accept at most 16 rows. Keep stable public IDs and row
// order. Locks on the viewer or their cell outrank nearby idle mobs.
// Allow 48 bytes for the header and zone, and size rows with all extensions.
const mobPageLimit = 16
const mobPageBytes = wire.MaxBody - 48

func (v mobView) rowSize(i int) int { return 2 + len(v.rows[i]) + len(v.tells[i]) + 4 }

func (v mobView) fits() bool {
	return len(v.rows) <= mobPageLimit && v.rowBytes <= mobPageBytes
}

// Only crowded fields need a per-viewer page. The row strings already
// belong to an immutable world snapshot.
type mobPage struct {
	rows, tells [mobPageLimit]string
	hits        [mobPageLimit]byte
}

func (v mobView) nearby(x, y int) mobView {
	if v.fits() {
		return v
	}
	return v.selectPage(0, x, y, new(mobPage))
}

func (v mobView) selectPage(cid int64, x, y int, page *mobPage) mobView {
	var deadline []int
	if len(v.locks) != 0 {
		// Most regions fit locally, even with additional event spawns.
		var local [48]int
		if len(v.rows) <= len(local) {
			deadline = local[:len(v.rows)]
		} else {
			deadline = make([]int, len(v.rows))
		}
		for i := range deadline {
			deadline[i] = math.MaxInt
		}
		for _, l := range v.locks {
			if l.threatens(cid, x, y) {
				deadline[l.row] = l.ticks
			}
		}
	}

	// Only the first page can be sent. Consider every mob, but insert
	// equal distances after earlier rows to keep the existing tie order.
	type candidate struct{ row, due, distance int }
	var order [mobPageLimit]candidate
	n := 0
	for i := range v.rows {
		p := v.positions[i]
		c := candidate{row: i, distance: cheb(x, y, p[0], p[1])}
		if deadline != nil {
			c.due = deadline[i]
		}
		j := n
		for j > 0 {
			prev := order[j-1]
			if prev.due < c.due || prev.due == c.due && prev.distance <= c.distance {
				break
			}
			if j < len(order) {
				order[j] = prev
			}
			j--
		}
		if j < len(order) {
			order[j] = c
			n = min(n+1, len(order))
		}
	}
	limit, size := 0, 0
	for _, c := range order[:n] {
		size += v.rowSize(c.row)
		if size > mobPageBytes {
			break
		}
		limit++
	}

	// Apply the byte budget in priority order, then emit in EID order.
	keep := order[:limit]
	slices.SortFunc(keep, func(a, b candidate) int { return cmp.Compare(a.row, b.row) })
	for i, c := range keep {
		page.rows[i], page.tells[i], page.hits[i] = v.rows[c.row], v.tells[c.row], v.hits[c.row]
	}
	return mobView{
		revision: v.revision,
		rows:     page.rows[:limit:limit],
		tells:    page.tells[:limit:limit],
		hits:     page.hits[:limit:limit],
	}
}

func (v mobView) body(scene uint32, zone string) ([]byte, error) {
	return v.encode(scene, zone, false)
}
func (v mobView) encode(scene uint32, zone string, tactics bool) ([]byte, error) {
	return v.project(scene, zone, tactics, false)
}

func (v mobView) project(scene uint32, zone string, tactics, collisions bool) ([]byte, error) {
	// Scene, revision, zone and count precede the variable-length rows.
	size := 17 + len(zone)
	for i, row := range v.rows {
		size += 2 + len(row)
		if tactics {
			size += len(v.tells[i])
			if collisions && i < len(v.hits) {
				size += 4 // comma and at most three decimal digits
			}
		}
	}
	b := wire.NewBuilder(size)
	b.U32(1, scene)
	b.U32(2, v.revision)
	if err := b.Str(3, zone); err != nil {
		return nil, err
	}
	b.U8(4, byte(len(v.rows)))
	var buf [255]byte
	for i, row := range v.rows {
		if !tactics {
			if err := b.Str(byte(i+5), row); err != nil {
				return nil, err
			}
			continue
		}
		line := append(buf[:0], row...)
		line = append(line, v.tells[i]...)
		if collisions && i < len(v.hits) {
			line = strconv.AppendUint(append(line, ','), uint64(v.hits[i]), 10)
		}
		if err := b.StrBytes(byte(i+5), line); err != nil {
			return nil, err
		}
	}
	return b.Bytes()
}

func (n *nxConn) sendMobViewLocked() {
	a := n.act
	if a == nil || n.offered&contract.BitMobView == 0 {
		return
	}
	if a.climb != nil {
		a.lastMobPage = nil
		a.lastRespawn = nil
		n.sendTowerView()
		return
	}
	if a.maze.ID == 0 && !night.OpenHunt(a.zoneKey) {
		a.lastMobZone = "" // 回城时客户端清空投影，再出城必须重发。
		a.lastMobPage = nil
		a.lastRespawn = nil
		return
	}
	n.s.fieldMu.Lock()
	v := n.s.views[a.zoneKey]
	n.s.fieldMu.Unlock()
	changed := a.lastMobZone != a.zoneKey || a.lastMobScene != a.scene
	if changed {
		a.lastRespawn = nil
	}
	origin := [2]int{a.x, a.y}
	moved := origin != a.mobOrigin
	if !changed && a.lastMobView == v.revision && (v.fits() || !moved) {
		n.sendRespawnsLocked(v.objectives)
		return
	}
	objectives := v.objectives
	a.lastMobScene = a.scene
	a.lastMobView, a.lastMobZone, a.mobOrigin = v.revision, a.zoneKey, origin
	if v.fits() {
		a.lastMobPage = nil
	} else {
		var page mobPage
		v = v.selectPage(a.cid, a.x, a.y, &page)
		// A distant fight can advance the zone revision without changing
		// this page. Movement still refreshes client-facing directions.
		if !changed && !moved && a.lastMobPage != nil && *a.lastMobPage == page {
			n.sendRespawnsLocked(objectives)
			return
		}
		if a.lastMobPage == nil {
			a.lastMobPage = new(mobPage)
		}
		*a.lastMobPage = page
	}
	a.mobSerial = max(a.mobSerial+1, v.revision)
	v.revision = a.mobSerial
	zone := a.zoneKey
	if a.maze.ID != 0 {
		zone = "maze.hall"
	}
	body, err := v.project(a.scene, zone, n.offered&contract.BitTactics != 0, n.offered&contract.BitObstacle != 0)
	if err != nil {
		n.c.Close()
		return
	}
	n.write(wire.MsgMobView, body)
	n.sendRespawnsLocked(objectives)
}
