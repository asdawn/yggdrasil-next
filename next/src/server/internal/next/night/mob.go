package night

import (
	"fmt"
	"os"
	"strings"

	"reliquia/server/internal/dataspec"
)

// 怪物分布、刷新、活动和普攻距离。数字来自 W01 §3、§6 与 C02。不抽掉落概率。

type brain struct {
	cap, refresh, windup, recovery, gap, pct int
	speed                                    int // 格/秒的千分
	sight, leash, reach                      int // 毫格
}

var profiles = [256]brain{
	'M': {3, 240, 16, 10, 42, 100, 2000, 6000, 12000, 1500},
	'W': {4, 220, 14, 10, 40, 85, 3000, 7000, 14000, 1500},
	'S': {6, 260, 14, 8, 36, 65, 2600, 5000, 12000, 1200},
	'R': {2, 300, 24, 12, 56, 95, 1800, 8000, 14000, 7000},
	'B': {2, 360, 32, 24, 100, 140, 2200, 8000, 16000, 7000},
}

func brains() *[256]brain { return &profiles }

type zoneRow struct {
	key, shape   string
	slot, lo, hi int
	groups       string
}

func zoneRows() []zoneRow {
	return []zoneRow{
		{"grassland.farm", "田", 0, 1, 10, "乳狼M/野狼W/田鼠S/岩角牛B"},
		{"grassland.ravine", "谷", 1, 8, 18, "野狼W/头狼W!/蛛蚁S/岩角牛B"},
		{"grassland.quarry", "岩", 2, 16, 25, "矿蜥M/穴蝠S/投石人R/矿牛B!"},
		{"cave.well", "井", 0, 20, 35, "幼蛛S/织蛛R/幼蛛S/穴卫M!"},
		{"cave.gallery", "岔", 1, 30, 43, "甲虫M/壁蛛R/盲蝠S/廊卫M!"},
		{"cave.horn", "坛", 2, 40, 50, "石牛B/弓卫R/甲虫S/铜卫M!"},
		{"frostvalley.foot", "田", 0, 40, 55, "雪狼W/岩羊B/冰蝠S/路霸R!"},
		{"frostvalley.drift", "岩", 1, 50, 67, "雪豹W/雪卫M/投冰者R/冰犀B!"},
		{"frostvalley.grotto", "坛", 2, 62, 75, "冰蛛S/雪灵R/冰卫M/雪魇R!"},
		{"elfwood.post", "林", 0, 65, 80, "林狼W/游弓R/木卫M/破门兽B!"},
		{"elfwood.grove", "林", 1, 72, 85, "苗木S/树人M/藤妖R/古树M!"},
		{"elfwood.blight", "岔", 2, 80, 90, "孢群S/毒蕨R/腐木M/菌王R!"},
		{"sands.shoal", "潮", 0, 110, 120, "礁蟹M/鱼群S/水灵R/巨蟹M!"},
		{"sands.coral", "岔", 1, 118, 130, "鱼群S/珊瑚弓R/鳐群W/海牛B!"},
		{"sands.rift", "潮", 2, 125, 140, "海蛇W/渊卫R/裂谷蟹M/潮巫R!"},
		{"sands.temple", "坛", 3, 135, 145, "槊卫M/神官R/水母S/海将B!"},
		{"wasteland.camp", "垒", 0, 140, 155, "斥候M/弩兵R/战犬W/车兽B!"},
		{"wasteland.lava", "岩", 1, 155, 165, "焰犬W/火巫R/火蝠S/熔卫M!"},
		{"wasteland.prison", "岔", 2, 165, 180, "狱卒M/看守R/狱犬W/刑官B!"},
		{"wasteland.citadel", "垒", 3, 180, 195, "盾卫M/旗官R/援兵S/骑将B!"},
		{"wasteland.throne", "坛", 4, 195, 200, "黑卫M/祭司R/暗影W/禁军B!"},
		{"greenmarch.trail", "田", 0, 1, 12, "哥布林M/大哥布林M/钩尾蝎W/魔像M!/强兽人R"},
		{"shadowmoor.trail", "田", 0, 1, 12, "蜘蛛S/狗头人W/骷髅怪M/亡灵巫师B!/半兽人M"},
	}
}

func shapeUD(shape string) (u, d int) {
	switch shape {
	case "田", "岩":
		return 48, 16
	case "谷", "坛", "林", "潮":
		return 50, 14
	case "井":
		return 49, 15
	case "岔", "垒":
		return 51, 13
	default:
		return 50, 14
	}
}

var mobSlot = [][2]int{{0, 0}, {-2, 0}, {2, 0}, {0, 2}, {0, -2}, {-2, 2}}

// MobLife identifies a single engagement. A slot can be reused during an
// effect, and the world slice can move without the monster changing. Use a
// nonzero-sized token, assigned lazily under the same lock as damage.
type MobLife struct{ _ byte }

func (m *MobActor) Life() *MobLife {
	if m.life == nil {
		m.life = new(MobLife)
	}
	return m.life
}

// Engaged includes the first hit before the next pursuit tick.
func (m *MobActor) Engaged() bool { return m.Chasing || m.life != nil }

func (m *MobActor) ActiveLife(life *MobLife) bool {
	return life != nil && life == m.life && m.HP > 0 && !m.Returning
}

// MobActor 是一只常驻怪。
type MobActor struct {
	StunUntil                             int
	life                                  *MobLife
	frostUntil, leapUntil, iceUntil       int
	scripted, slowResist                  bool
	ObstacleHits                          uint8
	Returning, Detour                     bool
	RingX, RingY                          int
	Tactic, AimX, AimY, After             int
	Zone, Name, Drop                      string
	Kind                                  byte
	Level, Slot                           int
	Elite, WorldBoss                      bool
	X, Y                                  int
	HomeX, HomeY                          int
	BornX, BornY                          int
	HP, Max, Armor, Atk                   int
	Acc, Pause, Route, Wind, Next, DeadAt int
	FaceX, FaceY                          int
	Chasing                               bool
}

func (m MobActor) sight() int {
	b := brains()[m.Kind]
	if m.Elite {
		return b.sight + 2000
	}
	return b.sight
}

func (m MobActor) leash() int {
	b := brains()[m.Kind]
	if m.Elite {
		return b.leash + 2000
	}
	return b.leash
}

// CanFocus ranks alternatives during public pursuit. A lone target still uses
// Tick's normal obstacle detour and return-to-home behavior.
func (m *MobActor) CanFocus(x, y int, blocked func(int, int) bool) bool {
	return (m.Chasing || milliHit(x-m.X, y-m.Y, m.sight())) &&
		milliHit(x-m.HomeX, y-m.HomeY, m.leash()) && clearShot(m.X, m.Y, x, y, blocked)
}

func (m MobActor) refresh() int {
	if m.Elite {
		return 900
	}
	return brains()[m.Kind].refresh
}

// InReach compares whole-cell offsets to a closed radius in thousandths of a cell.
func InReach(dx, dy, reach int) bool {
	return reach >= 0 && milliHit(dx, dy, reach)
}

func milliHit(dx, dy, reach int) bool {
	a := int64(dx) * 1000
	b := int64(dy) * 1000
	return a*a+b*b <= int64(reach)*int64(reach)
}

func groupLevel(i, lo, hi int) int {
	switch i {
	case 0:
		return lo
	case 4:
		return hi - 3
	case 3:
		return hi
	default:
		return (lo + hi) / 2
	}
}

const fieldWidth = dataspec.FieldWidth

// ReefCrabLevel is the lowest permanent spawn level in Atlantis.
const ReefCrabLevel = 99

// The shoal entrance now offers melee fish alongside the ranged water
// spirits. Use the pack's home to keep all of its bodies at one level.
func (row zoneRow) level(group int, name string, home [2]int) int {
	switch row.key + "/" + name {
	case "elfwood.blight/腐木":
		return 92
	case "sands.shoal/礁蟹":
		return ReefCrabLevel
	case "sands.shoal/鱼群":
		if home[0] < dataspec.FieldWidth/2 && home[1] < dataspec.FieldHeight/2 {
			return 110
		}
	case "sands.shoal/水灵":
		if home[0] >= dataspec.FieldWidth/2 && home[1] >= dataspec.FieldHeight/2 {
			return 115
		}
		return 106
	}
	return groupLevel(group, row.lo, row.hi)
}

// Populate 给离线回放提供正式地图的常驻怪，不含王都和塔层。
func Populate() []MobActor { return PopulateField(nil) }

// PopulateField 允许服务器在旧地图上保留可用的默认出生格。
func PopulateField(walkable func(string, int, int) bool) []MobActor {
	var out []MobActor
	for _, row := range zoneRows() {
		u, d := shapeUD(row.shape)
		ox := row.slot * dataspec.FieldWidth
		homes := [][2]int{{ox + 24, 32}, {ox + 48, u}, {ox + 48, d}, {ox + 72, 32}, {ox + 62, 24}}
		parts := splitGroups(row.groups)
		for gi, part := range parts {
			name, kind, elite := parseGroup(part)
			b := brains()[kind]
			n := b.cap
			if len(parts) == 5 {
				n = min(2, n)
			}
			if elite {
				n = 1
			}
			lv := row.level(gi, name, homes[gi])
			for s := 0; s < n && s < len(mobSlot); s++ {
				home := homes[gi]
				x := home[0] + mobSlot[s][0]
				y := home[1] + mobSlot[s][1]
				// 留出狮门到农田的第一段练级路，第三只乳狼从北侧单独接敌。
				if row.key == "grassland.farm" && name == "乳狼" && s == 2 && (walkable == nil || walkable("grassland", 28, 36)) {
					x, y = 28, 36
					home = [2]int{x, y}
				}
				out = append(out, spawn(row.key, name, kind, lv, s, elite, x, y, home))
			}
		}
		// The northern route bypasses the level-12 elite on the east road.
		// Keep the gates and both safe camps clear, with the existing progression.
		if row.key == "greenmarch.trail" || row.key == "shadowmoor.trail" {
			for i, p := range [][2]int{{55, 42}, {63, 52}, {67, 40}, {74, 47}, {80, 55}} {
				name, kind, elite := parseGroup(parts[[]int{1, 2, 4, 1, 3}[i]])
				out = append(out, spawn(row.key, name, kind, 12+i*2, 0, elite, p[0], p[1], p))
			}
		}
		// Three outer patrol routes. Spread small packs between rooms instead
		// of duplicating elite drops, first-kill targets or quest encounters.
		for i, p := range [][2]int{{143, u}, {119, 32}, {24, 95}, {48, 127 - d}, {143, 127 - u}, {167, 95}} {
			group := []int{2, 1, 1, 2, 1, 2}[i]
			if strings.HasSuffix(parts[group], "!") {
				group = 2
			}
			name, kind, _ := parseGroup(parts[group])
			home := [2]int{ox + p[0], p[1]}
			lv := row.level(group, name, home)
			if len(parts) == 5 {
				lv = 12 + i*8/5
			}
			for slot := 0; slot < 2; slot++ {
				out = append(out, spawn(row.key, name, kind, lv, slot, false, home[0]+mobSlot[slot][0], home[1], home))
			}
		}
	}
	return out
}

// Encounter creates a scripted enemy with the same stats and AI as wild enemies.
func Encounter(zone, name string, kind byte, level, slot int, elite bool, x, y int) MobActor {
	m := spawn(zone, name, kind, level, slot, elite, x, y, [2]int{x, y})
	m.scripted = true
	return m
}

// Resident is an ordinary respawning public monster with a fixed home.
func Resident(zone, name string, kind byte, lv, slot int, elite bool, x, y int) MobActor {
	return spawn(zone, name, kind, lv, slot, elite, x, y, [2]int{x, y})
}

func spawn(zone, name string, kind byte, lv, slot int, elite bool, x, y int, home [2]int) MobActor {
	hp, armor, atk := Mob(lv)
	// Golems already double their life and armour. A warded sentry
	// already takes quarter damage while protected by its pillar.
	if elite && name != "魔像" && tactic(name) != Pillar {
		hp, atk = hp*260/100, atk*150/100
	}
	switch name {
	case "祭司":
		if zone == "wasteland.throne" {
			hp = hp * 80 / 100
		}
	case "鳐群", "海蛇":
		// Four swift attackers. Keep their bite, shorten the cleanup.
		hp = hp * 75 / 100
	case "鱼群", "水母":
		// Six simultaneous attackers per shoal. Keep the swarm intact.
		hp, atk = hp*75/100, atk*85/100
	case "魔像":
		hp, armor = hp*2, armor*2
	case "强兽人", "亡灵巫师":
		armor /= 2
	case "大哥布林", "半兽人":
		hp += hp / 4
	case "钩尾蝎":
		armor += lv
	}
	return MobActor{
		Zone: zone, Name: name, Kind: kind, Tactic: tactic(name), Level: lv, Slot: slot, Elite: elite,
		X: x, Y: y, HomeX: home[0], HomeY: home[1], BornX: x, BornY: y,
		HP: hp, Max: hp, Armor: armor, Atk: atk, DeadAt: -1,
	}
}

func splitGroups(s string) []string {
	var out []string
	start := 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == '/' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return out
}

func parseGroup(s string) (name string, kind byte, elite bool) {
	if len(s) > 0 && s[len(s)-1] == '!' {
		elite = true
		s = s[:len(s)-1]
	}
	kind = s[len(s)-1]
	name = s[:len(s)-1]
	return name, kind, elite
}

// WildSpawn includes ordinary and elite residents of public hunts,
// excluding scripted encounters and public world bosses.
func (m *MobActor) WildSpawn() bool {
	return !m.scripted && !m.WorldBoss && OpenHunt(m.Zone)
}

// BindFrost stops ordinary movement, not attacks (including dives).
// Multiple mages refresh the deadline without stacking durations.
func (m *MobActor) BindFrost(now int) {
	if m.HP <= 0 || !m.WildSpawn() {
		return
	}
	duration := 24
	if m.Elite {
		duration /= 2
	}
	m.frostUntil = max(m.frostUntil, now+duration)
}

// SlowField excludes scripted encounters except public world bosses.
// Keep separate deadlines for the two C03 movement reductions so
// a weaker slow can outlast a stronger one without adding their amounts.
func (m *MobActor) SlowField(now, skill int, objective bool) {
	if m.HP <= 0 || m.scripted && !m.WorldBoss || !OpenHunt(m.Zone) {
		return
	}
	switch skill {
	case LeapStrike:
		m.leapUntil = max(m.leapUntil, now+30)
	case IceFall:
		m.iceUntil = max(m.iceUntil, now+40)
	default:
		return
	}
	m.slowResist = m.WorldBoss || objective
}

func (m *MobActor) walkGain(now, gain int) int {
	switch {
	case now >= m.iceUntil && now >= m.leapUntil:
		return gain
	case m.slowResist:
		return gain * 85 / 100
	case now < m.iceUntil:
		return gain * 70 / 100
	default:
		return gain * 80 / 100
	}
}

func (m *MobActor) clearMovementEffects() {
	m.StunUntil = 0
	m.frostUntil, m.leapUntil, m.iceUntil = 0, 0, 0
	m.slowResist = false
}

// Tick 推进一步。玩家在安全格时清目标和未落攻击。返回这一拍打出的伤害。
func (m *MobActor) Tick(now, px, py, armor int, safe bool, blocked func(int, int) bool) int {
	if m.HP <= 0 {
		m.revive(now, px, py)
		return 0
	}
	if safe {
		m.Disengage(blocked)
		return 0
	}
	if !milliHit(px-m.HomeX, py-m.HomeY, m.leash()) && m.Wind == 0 && m.After == 0 && (m.Engaged() || m.Returning) {
		m.Disengage(blocked)
		return 0
	}
	if now < m.StunUntil {
		return 0
	}
	if milliHit(px-m.X, py-m.Y, m.sight()) && milliHit(px-m.HomeX, py-m.HomeY, m.leash()) {
		m.Chasing, m.Returning = true, false
	}
	b := m.pattern(brains()[m.Kind])
	if m.After > 0 {
		m.After--
		if m.Tactic == Forage {
			if m.X == m.HomeX && m.Y == m.HomeY {
				m.HP = min(m.Max, m.HP+m.Max/3)
				m.After = 0
			} else {
				m.stepAt(now, px, py, blocked)
			}
			return 0
		}
	}
	if m.Wind > 0 {
		m.Wind--
		if m.Wind == 0 {
			m.Next = now + b.gap
			if m.Slam() {
				hit := m.SlamHits(px, py, blocked)
				m.After = 0
				if !hit {
					m.Pause = 12
					return 0
				}
				return m.SlamDamage(armor)
			}
			if m.Tactic != Dive && m.Tactic != Stones && m.Tactic != Web && !clearShot(m.X, m.Y, px, py, blocked) {
				return 0
			}
			return m.impact(b, px, py, armor, blocked)
		}
		return 0
	}
	if m.Chasing && (m.Tactic == 0 || m.WorldBoss) && m.X == px && m.Y == py {
		m.stepAt(now, px, py, blocked)
		return 0
	}
	if m.Chasing && now >= m.Next && !(m.Tactic == Flank && m.After > 0) && milliHit(px-m.X, py-m.Y, b.reach) && clearShot(m.X, m.Y, px, py, blocked) {
		m.FaceX, m.FaceY = signOf(px-m.X), signOf(py-m.Y)
		m.AimX, m.AimY = px, py
		m.Wind = b.windup
		// Elite brutes reserve After for the second-phase cross. Freeze the
		// footprint at windup, even if a hit changes HP during the tell.
		if m.Slam() && m.HP*2 <= m.Max {
			m.After = m.Wind + 1
		}
		return 0
	}
	m.stepAt(now, px, py, blocked)
	return 0
}

// RespawnIn reports the remaining minimum delay. A dead monster at zero
// still needs the protection radius to be clear.
func (m *MobActor) RespawnIn(now int) int {
	if m.HP > 0 {
		return 0
	}
	return max(0, m.DeadAt+m.refresh()-now)
}

func (m *MobActor) revive(now, px, py int) {
	if m.RespawnIn(now) > 0 || milliHit(px-m.BornX, py-m.BornY, 3000) {
		return
	}
	m.HP = m.Max
	m.life = nil
	m.Returning, m.Detour = false, false
	m.RingX, m.RingY = 0, 0
	m.X, m.Y = m.BornX, m.BornY
	m.Chasing = false
	m.Wind = 0
	m.After, m.Next, m.Pause, m.FaceX, m.FaceY = 0, 0, 0, 0, 0
	m.Drop = ""
}

// Hurt 扣血。死时记下掉落来源键，不抽物品。
func (m *MobActor) Hurt(now, dmg int) {
	if m.HP <= 0 || dmg <= 0 {
		return
	}
	m.HP -= dmg
	if m.HP <= 0 {
		m.HP = 0
		m.clearMovementEffects()
		m.life = nil
		m.DeadAt = now
		m.Chasing = false
		m.Wind = 0
		m.Drop = "hunt." + m.Zone
		if m.Elite {
			m.Drop = "elite." + m.Zone
		}
	}
}

func (m *MobActor) stepAt(now, px, py int, blocked func(int, int) bool) {
	// A patrol rest still elapses while the monster cannot walk.
	if m.Pause > 0 {
		m.Pause--
		return
	}
	if now < m.frostUntil {
		return
	}
	b := brains()[m.Kind]
	gx, gy := m.HomeX, m.HomeY
	if m.Returning {
		gx, gy = m.BornX, m.BornY
		if m.X == gx && m.Y == gy {
			m.Returning = false
			return
		}
	} else if m.Chasing {
		gx, gy = m.pursuit(px, py)
		if m.Tactic == 0 || m.WorldBoss {
			if px == m.X && py == m.Y {
				// The player stepped onto us. Leave their cell before attacking.
				gx, gy = m.RingX, m.RingY
				if gx == 0 && gy == 0 {
					for _, d := range [...][2]int{{1, 0}, {0, 1}, {-1, 0}, {0, -1}} {
						if m.allowed(px+d[0], py+d[1], blocked) {
							gx, gy = px+d[0], py+d[1]
							break
						}
					}
					if gx == 0 && gy == 0 {
						return
					}
				}
			} else if m.Kind == 'R' && clearShot(m.X, m.Y, px, py, blocked) {
				dist := cheb(m.X, m.Y, px, py)
				// The (5,5) corner is visible but just beyond a seven-cell
				// shot. Only hold position when the attack can actually start.
				if dist >= 3 && dist <= 5 && milliHit(px-m.X, py-m.Y, b.reach) {
					return
				}
				if dist < 3 {
					dx, dy := signOf(m.X-px), signOf(m.Y-py)
					if dx == 0 && dy == 0 {
						dx = 1
					}
					gx, gy = m.X+dx, m.Y+dy
				}
			} else if m.Kind != 'R' && m.Kind != 'B' {
				if milliHit(px-m.X, py-m.Y, b.reach) && clearShot(m.X, m.Y, px, py, blocked) {
					return
				}
				if m.RingX != 0 || m.RingY != 0 {
					gx, gy = m.RingX, m.RingY
				}
			}
		}
	} else {
		pts := [][2]int{{-2, 0}, {0, 2}, {2, 0}, {0, -2}}
		p := pts[(m.Slot+m.Route)%4]
		gx, gy = m.HomeX+p[0], m.HomeY+p[1]
		if m.X == gx && m.Y == gy {
			m.Pause = 20
			m.Route++
			return
		}
	}
	m.Acc += m.walkGain(now, b.speed/20)
	if m.Acc < 1000 {
		return
	}
	m.Acc -= 1000
	dx, dy := stepToward(m.X, m.Y, gx, gy)
	nx, ny := m.X+dx, m.Y+dy
	if !m.allowed(nx, ny, blocked) {
		if !m.Detour && blocked != nil && blocked(nx, ny) {
			m.ObstacleHits++
			m.Detour = true
			return
		}
		m.Detour = true
	}
	if m.Detour {
		var ok bool
		nx, ny, ok = m.around(gx, gy, blocked)
		if !ok {
			if !m.Chasing && !m.Returning {
				m.Route++
			}
			m.Pause = 6
			return
		}
		dx, dy = nx-m.X, ny-m.Y
		m.Detour = !clearShot(nx, ny, gx, gy, blocked)
	}
	if m.Chasing && m.Tactic == 0 && nx == px && ny == py {
		return
	}
	if m.Tactic == Scales {
		m.FaceX, m.FaceY = dx, dy
	}
	m.X, m.Y = nx, ny
}

func stepToward(x, y, gx, gy int) (int, int) {
	dx, dy := gx-x, gy-y
	if dx == 0 && dy == 0 {
		return 0, 0
	}
	sx, sy := signOf(dx), signOf(dy)
	if abs(dx) >= abs(dy) {
		return sx, 0
	}
	return 0, sy
}

func signOf(v int) int {
	if v > 0 {
		return 1
	}
	if v < 0 {
		return -1
	}
	return 0
}

// Only public hunting grounds use the east and west camps. Tower floors
// and mazes share their coordinates but have their own collision grids.
func (m *MobActor) publicCamp(x, y int) bool {
	ox := m.HomeX - m.HomeX%fieldWidth
	if cheb(x, y, ox+8, 32) > 5 && cheb(x, y, ox+dataspec.EastCamp, 32) > 5 {
		return false
	}
	return !strings.HasPrefix(m.Zone, "maze") && !strings.HasPrefix(m.Zone, "tower.f")
}

func cheb(ax, ay, bx, by int) int {
	dx, dy := ax-bx, ay-by
	if dx < 0 {
		dx = -dx
	}
	if dy < 0 {
		dy = -dy
	}
	if dx > dy {
		return dx
	}
	return dy
}

// Walk 走一格。墙和安全格都不进。
func Walk(x, y, dx, dy int, blocked func(int, int) bool) (int, int, bool) {
	nx, ny := x+dx, y+dy
	if blocked != nil && blocked(nx, ny) {
		return x, y, false
	}
	return nx, ny, true
}

// BasicReach 是 C02 的普攻起手距离。1 战士、5 刺客为 1.75 格，3 弓手 6 格，2/4/6 为 5 格。
func BasicReach(job, dx, dy int) bool {
	reach := 1750
	switch job {
	case 3:
		reach = 6000
	case 2, 4, 6:
		reach = 5000
	}
	return milliHit(dx, dy, reach)
}

// Swing 是一次普攻。无急速时两次起手隔 20 拍，前摇 4 拍。
type Swing struct {
	Began    int
	Interval int
	Ready    bool
}

func (s *Swing) Start(now int) bool {
	return s.BeginWeapon(now, 20)
}
func (s *Swing) BeginWeapon(now, interval int) bool {
	if s.Ready && now < s.NextAt() {
		return false
	}
	s.Interval = interval
	s.Began = now
	s.Ready = true
	return true
}

func (s Swing) HitAt() int { return s.Began + 4 }
func (s Swing) NextAt() int {
	if s.Interval <= 0 {
		return s.Began + 20
	}
	return s.Began + s.Interval
}

// RenderMobs 是客户端读的常驻表。一行一只。
func RenderMobs() string {
	var b strings.Builder
	b.WriteString("# zone name kind level elite x y slot\n")
	for _, m := range Populate() {
		elite := 0
		if m.Elite {
			elite = 1
		}
		fmt.Fprintf(&b, "%s %s %c %d %d %d %d %d\n", m.Zone, m.Name, m.Kind, m.Level, elite, m.X, m.Y, m.Slot)
	}
	return b.String()
}

// WriteMobTable 把常驻表写给客户端。
func WriteMobTable(path string) error {
	return os.WriteFile(path, []byte(RenderMobs()), 0o644)
}
