// mob.go — 怪物布点与 AI（04 号行动枚举 → 竖切四态：home 驻守 / aggro 追击 / 攻击 / 回位）。
package world

import (
	"math"
	"time"

	"reliquia/server/internal/dataspec"
)

type MobData struct {
	spec     *dataspec.Monster
	homeX    float64
	homeY    float64
	target   uint32 // 仇恨玩家 eid（0=无）
	respawnS int
	deadAt   int64 // 死亡 tick（0=存活）
	wander   int64 // 游荡换向到点 tick
	wanderD  int   // 游荡方向 dir+1（0=原地立）
	// B6-6 世界 Boss 伤害账：eid → 累计伤害。只有 spec.WorldBoss 的行分配（普通怪几十只
	// 一本账没人读，纯烧内存）。它同时是"伤害榜发盒"和"按份额分经验"的唯一依据。
	dmg      map[uint32]int64
	dmgTotal int64
	// C2-4 怪技能运行时：skillNext[i]=第 i 条技能下次可用 tick；phase=已触发的 phases 行数；
	// isSummon=本实体是召唤物（死亡即彻底移除，不占重生位）；summonEids=本怪召出的活物清单。
	skillNext  []int64
	phase      int
	isSummon   bool
	summonEids []uint32
}

// recordDamage 记一次有效伤害（applyHit 扣血处调用；miss 不进这里，见 combat.go）。
func (md *MobData) recordDamage(eid uint32, dmg int) {
	if md.dmg == nil {
		md.dmg = map[uint32]int64{}
	}
	md.dmg[eid] += int64(dmg)
	md.dmgTotal += int64(dmg)
}

var mobSpeed = map[string]float64{"melee": 2.0, "fast_melee": 2.8, "ranged": 1.6, "magic": 1.5, "heavy": 1.2, "swarm": 2.4, "summoner": 1.4, "boss": 1.4, "fixed": 0.0}

func mobAIKind(ai string) float64 {
	if s, ok := mobSpeed[ai]; ok {
		return s
	}
	return 2.0
}

// seedMobs 按 spawns.toml 铺常驻怪（B6-6：一行 = 一个环形布点带，越深越硬）。
// 以前所有怪都撒在 birth 8~28 的一圈里（spawnPoint 写死），高等级图因此变成
// "门口一堆同级怪、深处空白"，而"从门口一路推到图心外圈"正是 03 号要的练级路线。
func (m *Map) seedMobs() {
	snap := m.spec.Get()
	spawns := snap.SpawnsFor(m.Key)
	if len(spawns) == 0 {
		m.log.Printf("map %s: no spawns", m.Key)
		return
	}
	total, worlds := 0, 0
	for _, sp := range spawns {
		spec := snap.MonsterByKey(sp.Monster)
		if spec == nil {
			continue // 载入期已 fatal；热载窗口内的坏行跳过而不是崩图
		}
		respS := spawnRespawnS(sp, snap)
		for i := 0; i < sp.Count; i++ {
			x, y := m.bandPoint(sp)
			// 同物种不叠格：band 是"半径带"，两只同怪抽到同一格在玩家眼里就是一根柱子
			// （row_max_count 只挡行数，挡不了落点重合）。重采 6 次仍撞就接受——
			// 挤成两根柱子比丢一只怪好，密度是判据。
			for a := 0; a < 6 && m.kindNear(spec.Key, x, y, 0.8); a++ {
				x, y = m.bandPoint(sp)
			}
			e := m.putMob(spec, x, y, respS)
			if sp.World {
				m.announceWorldBoss(e, "已现身") // 世界 Boss 的玩法入口就是这条公告
				worlds++
			}
			total++
		}
	}
	m.log.Printf("map %s seeded %d mobs (spawns=%d groups, world=%d)", m.Key, total, len(spawns), worlds)
}

// spawnRespawnS 重生秒的唯一口径：世界 Boss 行不吃 respawn_s（表里写=两个口径，载入期拒），
// 用 config [world_boss].respawn_hours；其余行 0 → [spawn_meta].respawn_default_s。
func spawnRespawnS(sp dataspec.Spawn, snap *dataspec.Snapshot) int {
	if sp.World {
		if s := snap.Config.WorldBoss.RespawnS(); s > 0 {
			return s
		}
		return dataspec.DefaultSpawnRespawnS
	}
	if sp.RespawnS > 0 {
		return sp.RespawnS
	}
	if d := snap.Spawns.Meta.RespawnDefault; d > 0 {
		return d
	}
	return dataspec.DefaultSpawnRespawnS
}

// bandPoint 在 [band_min, band_max] 环带（以入图落点 birth 为心，单位格）取一个可走落点。
// 32 次随机重采仍撞墙 → 带中圈 16 个定角各试"最近可走"。宁可某一只贴边，
// 也不能把整图的怪挤回门口（那等于把 band 列降级成注释）。
func (m *Map) bandPoint(sp dataspec.Spawn) (float64, float64) {
	lo, hi := float64(sp.BandMin), float64(sp.BandMax)
	if hi <= lo { // 手工构造的快照（单测）兜底成旧的"门口圈"
		lo, hi = 8, 28
	}
	for try := 0; try < 32; try++ {
		a := m.rng.Float64() * 2 * math.Pi
		r := lo + m.rng.Float64()*(hi-lo)
		x := m.Birth[0] + math.Cos(a)*r
		y := m.Birth[1] + math.Sin(a)*r
		if x > 2 && y > 2 && x < m.W-2 && y < m.H-2 && m.walkable(x, y) {
			return x, y
		}
	}
	return m.bandFallback(lo, hi)
}

func (m *Map) bandFallback(lo, hi float64) (float64, float64) {
	rm := (lo + hi) / 2
	for k := 0; k < 16; k++ {
		a := float64(k) * math.Pi / 8
		x, y := m.freeSpotNear(m.Birth[0]+math.Cos(a)*rm, m.Birth[1]+math.Sin(a)*rm, 4)
		if d := math.Hypot(x-m.Birth[0], y-m.Birth[1]); d >= lo && d <= hi {
			return x, y
		}
	}
	return m.freeSpotNear(m.Birth[0], m.Birth[1], lo)
}

// kindNear 该坐标附近是否已有同物种的怪（建图去重用，距离阈值按"看着不像两只"定）。
func (m *Map) kindNear(key string, x, y, r float64) bool {
	for _, o := range m.entitiesSnapshot() {
		if o.Kind != KindMonster || o.mob == nil || o.mob.spec.Key != key {
			continue
		}
		if dx, dy := o.X-x, o.Y-y; dx*dx+dy*dy < r*r {
			return true
		}
	}
	return false
}

func (m *Map) putMob(spec *dataspec.Monster, x, y float64, respS int) *Entity {
	m.mu.Lock()
	eid := m.allocEID(KindMonster)
	m.mu.Unlock()
	md := &MobData{spec: spec, homeX: x, homeY: y, respawnS: respS}
	if spec.WorldBoss {
		md.dmg = map[uint32]int64{} // 账本随实体生，复活时清（见 reviveMob）
	}
	e := &Entity{
		EID: eid, Kind: KindMonster, Name: spec.Name, Model: uint16(spec.ID),
		X: x, Y: y, Dir: 8, HP: spec.HP, MaxHP: spec.HP, Level: spec.Level,
		speed: mobAIKind(spec.AI),
		mob:   md,
	}
	m.mu.Lock()
	m.entities[eid] = e
	m.order = append(m.order, eid)
	m.mu.Unlock()
	return e
}

// mobAI 每 tick：索敌/追击/回位/复活检查。攻击结算在 combatTick。
func (m *Map) mobAI(t int64) {
	players := make([]*Entity, 0, 8)
	for _, e := range m.entitiesSnapshot() {
		if e.Kind == KindPlayer && !e.Dead {
			players = append(players, e)
		}
	}
	aggroR := 6.0
	leashR := 16.0
	nowMs := time.Now().UnixMilli() // C2-3：减速到期判定用（curSpeed 口径全服统一走 unix ms）
	for _, e := range m.entitiesSnapshot() {
		if e.Kind != KindMonster {
			continue
		}
		md := e.mob
		if e.Dead {
			if md.isSummon { // C2-4：召唤物死了就彻底移除（不重生、不留尸占位）
				m.removeEntities([]*Entity{e})
				continue
			}
			if md.deadAt > 0 && float64(t-md.deadAt) >= float64(md.respawnS)*hz(m) {
				m.reviveMob(e)
			}
			continue
		}
		// 索敌（精英/boss 半径加大）
		r := aggroR
		if md.spec.Elite {
			r = 8
		}
		if md.spec.Boss {
			r = 10
		}
		if md.target == 0 || float64(t-e.hitCD) > hz(m)*3 { // 3s 无受击重估仇恨
			var best *Entity
			bd := math.MaxFloat64
			for _, p := range players {
				if d := dist(e, p); d < bd && d <= r {
					bd, best = d, p
				}
			}
			if best != nil {
				md.target = best.EID
			} else {
				md.target = 0
			}
		}
		if md.target != 0 {
			tgt := m.entities[md.target]
			if tgt == nil || tgt.Dead {
				md.target = 0
			} else if math.Hypot(e.X-md.homeX, e.Y-md.homeY) > leashR {
				md.target = 0 // 脱 leash
			} else {
				d := dist(e, tgt)
				e.Dir = octantTo(tgt.X-e.X, tgt.Y-e.Y)
				if d > reachOf(e)*0.85 {
					// P5：追击同受阻挡裁决（贴墙滑动）；被完全隔断则保持朝向原地，
					// 由客户端/固件看到同样结果——"墙能挡怪"是本批次的核心手感。
					m.tryStep(e, dirDX[e.Dir]*e.curSpeed(nowMs)/hz(m), dirDY[e.Dir]*e.curSpeed(nowMs)/hz(m))
				}
				continue
			}
		}
		// 无目标：越界回位 → 否则 home 附近小步游荡（站桩太死，世界要有生气）
		hx, hy := md.homeX, md.homeY
		if math.Hypot(e.X-hx, e.Y-hy) > 3.0 {
			e.Dir = octantTo(hx-e.X, hy-e.Y)
			m.tryStep(e, dirDX[e.Dir]*e.curSpeed(nowMs)/hz(m), dirDY[e.Dir]*e.curSpeed(nowMs)/hz(m))
			if e.HP < e.MaxHP {
				e.HP = min(e.MaxHP, e.HP+e.MaxHP/20) // 回位快速回复
			}
		} else {
			if t >= md.wander {
				md.wander = t + int64(10+m.rng.Intn(70)) // 0.5~4s 换向
				if m.rng.Intn(4) == 0 {
					md.wanderD = 0 // 偶尔立定
				} else {
					md.wanderD = 1 + m.rng.Intn(8)
				}
			}
			if md.wanderD > 0 {
				d := uint8(md.wanderD - 1)
				nx := clampTile(e.X+dirDX[d]*e.curSpeed(nowMs)/hz(m), m.W)
				ny := clampTile(e.Y+dirDY[d]*e.curSpeed(nowMs)/hz(m), m.H)
				if math.Hypot(nx-hx, ny-hy) > 3.0 || !m.walkable(nx, ny) {
					md.wanderD = 0 // 超界或撞障碍 → 本圈立定，下次换向
				} else {
					e.X, e.Y = nx, ny
					e.Dir = d
				}
			} else {
				e.Dir = 8
			}
		}
	}
}

func (m *Map) reviveMob(e *Entity) {
	md := e.mob
	world := md.spec.WorldBoss
	e.Dead = false
	e.HP = e.MaxHP
	e.deadReset()
	if world {
		// 世界 Boss 复活 = 新一轮 2h 周期开始：上一场的伤害账必须清零，
		// 否则上个周期的划水玩家还能在白嫖这一轮的宝箱。
		for k := range md.dmg {
			delete(md.dmg, k)
		}
		md.dmgTotal = 0
	}
	x, y := m.spawnPointNear(md.homeX, md.homeY, 4)
	e.X, e.Y = x, y
	e.Dir = 8
	if world {
		m.announceWorldBoss(e, "已刷新")
	}
	// entity_add / mob_hp 由观察者 aoiTick 补发（死亡时已 del）
}

// spawnPointNear 复活点：home 周围 r 内可走格（P5 接 freeSpotNear，绝不复活进墙里）。
func (m *Map) spawnPointNear(hx, hy, r float64) (float64, float64) {
	return m.freeSpotNear(hx+(m.rng.Float64()*2-1)*r, hy+(m.rng.Float64()*2-1)*r, r)
}

func (e *Entity) deadReset() {
	e.mob.deadAt = 0
	e.mob.target = 0
	e.lastHit = 0
}

// octantTo 目标向量 → 8 向枚举（0=N 顺时针；与 dirDX/DY 表配套）。
func octantTo(dx, dy float64) uint8 {
	if dx == 0 && dy == 0 {
		return 8
	}
	q := int(math.Round(math.Atan2(dy, dx)/(math.Pi/4))) % 8
	if q < 0 {
		q += 8
	}
	// q: 0=E 1=NE 2=N 3=NW 4=W 5=SW 6=S 7=SE → 枚举 (2-q) mod 8
	return uint8((2 - q + 8) % 8)
}

func hz(m *Map) float64 {
	if h := m.spec.Get().Config.TickHz; h > 0 {
		return float64(h)
	}
	return 20
}
