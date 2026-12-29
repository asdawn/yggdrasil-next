// spawn.go — P6 B6-6 刷怪与怪量（spawns.toml 布点契约 + monsters.toml 字段契约 + [world_boss]）。
//
// 为什么校验写在载入期：内测判据是"新号 1→80 不断档"。这句话以前只能靠人肉跑图验证，
// 而跑图恰恰是最贵的验证——一旦某张图的怪改过等级或删过行，只有真玩家练到那个等级才会发现。
// 本文件把它翻译成表不变式：密度（每图 40~60 常驻）、几何（环形布点带落在图内切圆里，
// 且躲开出生安全圈）、来源（怪自己的 map 必须等于布点 map）、
// 阶梯（每个玩家等级都有同级差 ≤6 的可打对象）。任何一条破口 = 载入 fatal，坏表上不了线。
//
// 与 04 号 §2/§3.1/§4 的对应：40~60 常驻是"500~900 只/小时"挂机产出的前提；
// 精英 IR 下限 400‰、世界 Boss 实例数 = [world_boss].count 都是本文件唯一读取处。
package dataspec

import (
	"fmt"
	"math"
)

// SpawnMeta = spawns.toml [spawn_meta]（B6-6 新增；以前"半径/重生/数量"散在 world 硬编码里，
// 改一档要重编译，是典型的"表是装饰"病）。
type SpawnMeta struct {
	SafeRadius     int `toml:"safe_radius"`       // band_min 下限：出生/NPC 落点周围不许落怪
	RespawnDefault int `toml:"respawn_default_s"` // 行未写 respawn_s 时的缺省秒
	RespawnMaxS    int `toml:"respawn_max_s"`     // 重生秒上限（区域 Boss 2h 档；世界 Boss 不吃这条）
	MapMinMobs     int `toml:"map_min_mobs"`      // 单图常驻下限
	MapMaxMobs     int `toml:"map_max_mobs"`      // 单图常驻上限
	RowMaxCount    int `toml:"row_max_count"`     // 单行物种数上限（防"同一怪铺一排"的视觉重复）
	EdgeMargin     int `toml:"band_edge_margin"`  // band_max ≤ 图内切半径 − 本值
	LadderFrom     int `toml:"ladder_from"`       // 不断档检查的玩家等级区间（判据 1→80）
	LadderTo       int `toml:"ladder_to"`
	LadderTol      int `toml:"ladder_tol"` // 允许的最大同级差：|怪级 − 玩家级| ≤ tol
}

const (
	defaultSpawnSafeRadius = 8
	defaultSpawnRespawnS   = 15
	defaultSpawnRespawnMax = 7200
	defaultSpawnMapMin     = 40
	defaultSpawnMapMax     = 60
	defaultSpawnRowMax     = 12
	defaultSpawnEdgeMargin = 8
	defaultSpawnLadderFrom = 1
	defaultSpawnLadderTo   = 80
	defaultSpawnLadderTol  = 6
	// 重生秒硬顶：respawn_max_s 自己也不能写出"半天才回一只"这种把挂机点判死刑的值。
	spawnRespawnHardCapS = 86400
)

// DefaultSpawnRespawnS 给 world 兜底用（手搓快照没跑过 Normalize 时），与本文件缺省同源，
// 免得"15 秒"这个数在 dataspec 和 world 各写一遍、改一处漏一处。
const DefaultSpawnRespawnS = defaultSpawnRespawnS

// Normalize 回填缺省 + 元参数自洽（Load 内、items 校验之前调用）。
func (sm *SpawnMeta) Normalize() error {
	setIf(&sm.SafeRadius, defaultSpawnSafeRadius)
	setIf(&sm.RespawnDefault, defaultSpawnRespawnS)
	setIf(&sm.RespawnMaxS, defaultSpawnRespawnMax)
	setIf(&sm.MapMinMobs, defaultSpawnMapMin)
	setIf(&sm.MapMaxMobs, defaultSpawnMapMax)
	setIf(&sm.RowMaxCount, defaultSpawnRowMax)
	setIf(&sm.EdgeMargin, defaultSpawnEdgeMargin)
	setIf(&sm.LadderFrom, defaultSpawnLadderFrom)
	setIf(&sm.LadderTo, defaultSpawnLadderTo)
	setIf(&sm.LadderTol, defaultSpawnLadderTol)
	if sm.SafeRadius < 0 || sm.RespawnDefault <= 0 || sm.RespawnMaxS <= sm.RespawnDefault {
		return fmt.Errorf("spawn_meta bad safe_radius=%d respawn_default_s=%d respawn_max_s=%d",
			sm.SafeRadius, sm.RespawnDefault, sm.RespawnMaxS)
	}
	if sm.RespawnMaxS > spawnRespawnHardCapS {
		return fmt.Errorf("spawn_meta respawn_max_s %d > hard cap %d", sm.RespawnMaxS, spawnRespawnHardCapS)
	}
	if sm.MapMinMobs <= 0 || sm.MapMaxMobs < sm.MapMinMobs {
		return fmt.Errorf("spawn_meta bad map_min_mobs=%d map_max_mobs=%d", sm.MapMinMobs, sm.MapMaxMobs)
	}
	if sm.RowMaxCount <= 0 || sm.EdgeMargin < 0 {
		return fmt.Errorf("spawn_meta bad row_max_count=%d band_edge_margin=%d", sm.RowMaxCount, sm.EdgeMargin)
	}
	if sm.LadderFrom < 1 || sm.LadderTo < sm.LadderFrom || sm.LadderTol < 1 {
		return fmt.Errorf("spawn_meta bad ladder_from=%d ladder_to=%d ladder_tol=%d",
			sm.LadderFrom, sm.LadderTo, sm.LadderTol)
	}
	return nil
}

func setIf(p *int, def int) {
	if *p == 0 {
		*p = def
	}
}

// WorldBoss = config.toml [world_boss]。B6-6 之前这三个键没有任何消费者（纯死配置），
// 现在：respawn_hours 是世界 Boss 刷新秒的唯一口径（spawns 行不许写 respawn_s），
// loot_rank_top 驱动伤害排行发盒，count 与 spawns 的 world 行数对账（03 号"×4 分驻"的进度表）。
type WorldBoss struct {
	Count        int `toml:"count"`         // 本 build 在场实例数（= spawns 里 world=true 的行数）
	RespawnHours int `toml:"respawn_hours"` // 刷新周期（小时）
	LootRankTop  int `toml:"loot_rank_top"` // 伤害前 N 名各 1 盒（04 号 §3.1）
	PerMap       int `toml:"per_map"`       // 单图最多几尊（首发 1：同图两尊世界 Boss 会互抢输出与人气）
}

const (
	defaultWBBossRespawnHours = 2
	defaultWBBossLootRankTop  = 10
	defaultWBBossPerMap       = 1
	wbRespawnHardHours        = 168 // 一周封顶：写错单位（天当小时）也不会刷出"永不复活"的世界 Boss
)

// Normalize 回填缺省；count=0 表示"本 build 还没有世界 Boss"（合法，用于未开世界 Boss 的裁剪表）。
func (wb *WorldBoss) Normalize() error {
	setIf(&wb.RespawnHours, defaultWBBossRespawnHours)
	setIf(&wb.LootRankTop, defaultWBBossLootRankTop)
	setIf(&wb.PerMap, defaultWBBossPerMap)
	if wb.Count < 0 || wb.RespawnHours <= 0 || wb.RespawnHours > wbRespawnHardHours ||
		wb.LootRankTop <= 0 || wb.PerMap <= 0 {
		return fmt.Errorf("world_boss bad count=%d respawn_hours=%d loot_rank_top=%d per_map=%d",
			wb.Count, wb.RespawnHours, wb.LootRankTop, wb.PerMap)
	}
	return nil
}

// RespawnS 世界 Boss 重生秒（由小时数换算，spawns 行不重复这个数）。
func (wb WorldBoss) RespawnS() int { return wb.RespawnHours * 3600 }

// MonsterAIKinds = monsters.toml 的 ai 枚举，与 world.mobSpeed 的键集合**必须一致**。
// 以前 ai 写错不报错（mobAIKind 静默回退 2.0 速度），等于"表里写了个不存在的行为"。
// 对账断言在 world/b66_spawn_test.go（两边谁漏了都会红）。
var MonsterAIKinds = map[string]bool{
	"melee": true, "fast_melee": true, "ranged": true, "magic": true,
	"heavy": true, "swarm": true, "summoner": true, "boss": true,
	"fixed": true, // C2-4：固定射程（速度 0：不追不荡，原地弹道——04 号"固定射程"的裁决）
}

// InscribedRadius 图内切半径（= 以图心为心的最大圆，也是"birth 在图心"时的布点几何上限）。
func InscribedRadius(w, h int) float64 { return math.Min(float64(w), float64(h)) / 2 }

// validateMonsters 怪物行字段契约（B6-6 新增）。
// 只查"会让战斗/掉落算错"的硬事实：唯一性、正数、伤害区间、ai 枚举、map 存在、
// 世界 Boss 必须是 Boss、IR 落在 04 号 §3.1 的两档内。
func validateMonsters(mm *Monsters, mapByKey map[string]bool) error {
	seenID := map[int]string{}
	seenKey := map[string]bool{}
	for _, mo := range mm.Monster {
		if mo.ID <= 0 || mo.Key == "" {
			return fmt.Errorf("monster bad id/key %+v", mo)
		}
		if dup, ok := seenID[mo.ID]; ok {
			return fmt.Errorf("duplicate monster id %d (%s/%s)", mo.ID, dup, mo.Key)
		}
		seenID[mo.ID] = mo.Key
		if seenKey[mo.Key] {
			return fmt.Errorf("duplicate monster key %q", mo.Key)
		}
		seenKey[mo.Key] = true
		if !mapByKey[mo.Map] {
			return fmt.Errorf("monster %s on unknown map %q", mo.Key, mo.Map)
		}
		if mo.Level <= 0 {
			return fmt.Errorf("monster %s bad level %d", mo.Key, mo.Level)
		}
		if mo.HP <= 0 {
			return fmt.Errorf("monster %s bad hp %d", mo.Key, mo.HP)
		}
		if mo.DmgMin <= 0 || mo.DmgMax < mo.DmgMin {
			return fmt.Errorf("monster %s bad dmg range %d~%d", mo.Key, mo.DmgMin, mo.DmgMax)
		}
		if mo.Def < 0 || mo.ML < 0 {
			return fmt.Errorf("monster %s bad def/ml %d/%d", mo.Key, mo.Def, mo.ML)
		}
		if !MonsterAIKinds[mo.AI] {
			return fmt.Errorf("monster %s ai %q not in enum", mo.Key, mo.AI)
		}
		// 先判身份再判数值：世界 Boss 漏标 boss 时，它的 1500‰ 会先撞上"普通档 IR"那条，
		// 报出来的错就像在说"爆率写错了"，掩盖真正的问题（身份错）。
		if mo.WorldBoss && !mo.Boss {
			return fmt.Errorf("monster %s world_boss requires boss", mo.Key)
		}
		// IR 分档（04 号 §3.1）：普通 160~220‰（容 100~300 的调参带），精英/Boss 400~1500‰。
		// 0 或越界 = 这怪打了不掉东西、或白到破坏挂机产出锚，都属于"抄漏行"级别的数据错。
		switch {
		case mo.Elite || mo.Boss:
			if mo.IRPermil < 400 || mo.IRPermil > 1500 {
				return fmt.Errorf("monster %s elite/boss ir_permil %d out of 400..1500", mo.Key, mo.IRPermil)
			}
		default:
			if mo.IRPermil < 100 || mo.IRPermil > 300 {
				return fmt.Errorf("monster %s ir_permil %d out of 100..300", mo.Key, mo.IRPermil)
			}
		}
		if mo.ExpMult < 0 {
			return fmt.Errorf("monster %s bad exp_mult %v", mo.Key, mo.ExpMult)
		}
	}
	return nil
}

// validateSpawnLayout 布点契约（必须在 LinkTerrain 之后调用：要用图尺寸与"有无逐格卷"）。
func validateSpawnLayout(s *Snapshot) error {
	spawns, maps := s.Spawns, s.Maps
	if spawns == nil || maps == nil {
		return fmt.Errorf("spawn layout: missing spawns/maps")
	}
	meta := spawns.Meta
	mobByID := map[string]*Monster{}
	for i := range s.Monsters.Monster {
		m := &s.Monsters.Monster[i]
		mobByID[m.Key] = m
	}
	type acc struct {
		total, world int
		levels       []int
	}
	perMap := map[string]*acc{}
	seenRow := map[string]bool{} // map|monster 去重：同物种铺两行=绕开 row_max_count
	worldRows := 0
	// 逐格权威模式 = 目录里至少有地形分片。P5 之前/裁剪过的数据目录一张分片都没有，
	// 那时可走性回退矩形栅格（TestTerrainRequiredWhenDirExists 的既定行为），
	// 此时不能用"没有逐格卷"去判"不许布点"——那会把回退路径整条打死。
	gridMode := len(s.Terrain) > 0
	for _, sp := range spawns.Spawn {
		if sp.Count <= 0 {
			return fmt.Errorf("spawn %s/%s bad count %d", sp.Map, sp.Monster, sp.Count)
		}
		rowKey := sp.Map + "|" + sp.Monster
		if seenRow[rowKey] {
			return fmt.Errorf("duplicate spawn row %s", rowKey)
		}
		seenRow[rowKey] = true
		mp := mapsById(sp.Map, maps)
		if mp == nil {
			return fmt.Errorf("spawn %s references unknown map %q", rowKey, sp.Map)
		}
		// 布点资格 = 有逐格地形。没有 terrain 卷的图，"落点可走"这句话无从校验（未开图）。
		// gridMode 之外（裁剪数据目录）跳过，理由见上面那段注释。
		if gridMode && s.TerrainFor(sp.Map) == nil {
			return fmt.Errorf("spawn %s on map %q without terrain/<map>.terrain (未开图不许布点)", rowKey, sp.Map)
		}
		if mp.Safe {
			return fmt.Errorf("spawn %s on safe map %q (王都必须零怪)", rowKey, sp.Map)
		}
		mo := mobByID[sp.Monster]
		if mo == nil {
			return fmt.Errorf("spawn %s references unknown monster", rowKey)
		}
		if mo.Map != sp.Map {
			return fmt.Errorf("spawn %s/%s: monster own map is %q (串图=抄漏行)", rowKey, sp.Monster, mo.Map)
		}
		if sp.Count > meta.RowMaxCount {
			return fmt.Errorf("spawn %s count %d > row_max_count %d", rowKey, sp.Count, meta.RowMaxCount)
		}
		// 几何：带必须在 [safe_radius, 内切半径 − margin]，且带本身有厚度
		insc := InscribedRadius(mp.W, mp.H)
		limit := insc - float64(meta.EdgeMargin)
		if sp.BandMin < meta.SafeRadius {
			return fmt.Errorf("spawn %s band_min %d < safe_radius %d (出生点不许被怪盖住)", rowKey, sp.BandMin, meta.SafeRadius)
		}
		if sp.BandMax <= sp.BandMin {
			return fmt.Errorf("spawn %s band_max %d <= band_min %d", rowKey, sp.BandMax, sp.BandMin)
		}
		if float64(sp.BandMax) > limit {
			return fmt.Errorf("spawn %s band_max %d > 内切半径 %.0f − margin %d", rowKey, sp.BandMax, insc, meta.EdgeMargin)
		}
		// 重生秒：世界 Boss 走 [world_boss].respawn_hours，行里写了就是两个口径（拒表）
		if sp.World {
			if !mo.WorldBoss {
				return fmt.Errorf("spawn %s world=true but monster %q is not world_boss", rowKey, sp.Monster)
			}
			if sp.RespawnS != 0 {
				return fmt.Errorf("spawn %s world row must not set respawn_s (config [world_boss].respawn_hours 是唯一口径)", rowKey)
			}
			if sp.Count != 1 {
				return fmt.Errorf("spawn %s world row count must be 1, got %d", rowKey, sp.Count)
			}
			worldRows++
		} else {
			if mo.WorldBoss {
				return fmt.Errorf("monster %q is world_boss: must be placed with world=true", sp.Monster)
			}
			if sp.RespawnS < 0 || sp.RespawnS > meta.RespawnMaxS {
				return fmt.Errorf("spawn %s respawn_s %d out of 0..%d", rowKey, sp.RespawnS, meta.RespawnMaxS)
			}
		}
		a := perMap[sp.Map]
		if a == nil {
			a = &acc{}
			perMap[sp.Map] = a
		}
		a.total += sp.Count
		if sp.World {
			a.world++
		} else {
			a.levels = append(a.levels, mo.Level)
		}
	}
	// 密度 + 世界 Boss 单图上限：常驻数太少=挂机点空转，太多=帧预算与 AOI 白烧（04 号 §2）
	for _, mp := range maps.Map {
		a := perMap[mp.Key]
		if a == nil {
			if mp.Safe || s.TerrainFor(mp.Key) == nil {
				continue // 王都/未开图：零布点是本来的形状
			}
			return fmt.Errorf("map %q has terrain but no spawns (开放图必须有布点)", mp.Key)
		}
		if a.total < meta.MapMinMobs || a.total > meta.MapMaxMobs {
			return fmt.Errorf("map %q resident mobs %d out of %d..%d", mp.Key, a.total, meta.MapMinMobs, meta.MapMaxMobs)
		}
		if a.world > s.Config.WorldBoss.PerMap {
			return fmt.Errorf("map %q has %d world bosses > per_map %d", mp.Key, a.world, s.Config.WorldBoss.PerMap)
		}
	}
	// 实例数对账：[world_boss].count 是"设计承诺"，world 行是"实际布点"，二者必须同数。
	// 开新图（tower/sands/wasteland 出 terrain）时这条会红，逼着把 03 号"混沌领主 ×4"补齐。
	if worldRows != s.Config.WorldBoss.Count {
		return fmt.Errorf("spawns place %d world bosses but config [world_boss].count = %d",
			worldRows, s.Config.WorldBoss.Count)
	}
	// 等级阶梯（判据本体）：区间内每个玩家等级 L，都要存在 |怪级−L| ≤ tol 的**可布点怪**。
	// 世界 Boss 不进阶梯池：它按定义是"打不过的社交事件"，拿它填档等于自欺。
	var levels []int
	for _, a := range perMap {
		levels = append(levels, a.levels...)
	}
	for p := meta.LadderFrom; p <= meta.LadderTo; p++ {
		ok := false
		for _, lv := range levels {
			if absInt(lv-p) <= meta.LadderTol {
				ok = true
				break
			}
		}
		if !ok {
			return fmt.Errorf("exp ladder broken at player level %d: no spawned monster within ±%d (判据 1→80 不断档)",
				p, meta.LadderTol)
		}
	}
	return nil
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// validateBossBox [boss_box] 与 [[roll]].boss_box_rate_wan 的自洽（B6-6）。
// 两个件数键都要 ≥1（写 0 = "Boss 不掉了"，那不如删表；留 0 只会让"必出"变成静默失效），
// 且盒专属 roll 必须有至少一行——否则 world_items 就是"只掉装备不掉材料"，
// 衡光羽/谐音石这类赛季限定料永远进不了玩家背包。
func validateBossBox(d *Drops) error {
	if d == nil {
		return nil
	}
	if d.BossBox.RegionGuaranteed < 1 || d.BossBox.WorldItems < 1 {
		return fmt.Errorf("boss_box bad region_guaranteed=%d world_items=%d (both must be ≥1)",
			d.BossBox.RegionGuaranteed, d.BossBox.WorldItems)
	}
	boxed := 0
	for _, r := range d.Roll {
		if r.BossBoxRateWan < 0 || r.BossBoxRateWan > 10000 {
			return fmt.Errorf("roll %s boss_box_rate_wan %d out of 0..10000", r.Key, r.BossBoxRateWan)
		}
		if r.BossBoxRateWan > 0 {
			boxed++
		}
	}
	if boxed == 0 {
		return fmt.Errorf("boss_box set but no [[roll]] has boss_box_rate_wan (盒里只剩装备，赛季料无处产出)")
	}
	return nil
}
