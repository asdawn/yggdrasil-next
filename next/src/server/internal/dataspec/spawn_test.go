// spawn_test.go — P6 B6-6 刷怪与怪量的表侧验收。
//
// 判据"新号 1→80 不断档"以前只能靠人肉跑图，本批把它变成载入期不变式，所以锚分两层：
//  1. 真表正向：四张开放图各自 40~60 常驻、1..80 每级都有 ±6 的可打怪、世界 Boss 实例数
//     与 [world_boss].count 对账、[world_boss]/[exp_mult].world_boss_party/[boss_box] 真被解析；
//  2. 负例：把"看着像配置其实是笔误"的每一种写法（串图、密度越界、band 压到出生圈、
//     band 出内切圆、世界行手写 respawn_s、非 Boss 挂 world_boss、ai 拼错、IR 越档…）
//     直接构造结构体喂校验器——比复制一份坏 TOML 更准，错误定位就在同一条规则上。
package dataspec

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// spawnLevels 铺满 1..80 的档（tol=6 时最大容许断档 12 级，这里每 4 级一档）。
var spawnLevels = []int{1, 5, 9, 13, 17, 21, 25, 29, 33, 37, 41, 45, 49, 53, 57, 61, 65, 69, 73, 77}

// spawnFixture 最小可过表：一张有逐格卷的开放图 + 安全区王都 + 一张没开图 + 尾档世界 Boss。
func spawnFixture() *Snapshot {
	g := &TerrainGrid{Map: "grassland", W: 256, H: 256}
	snap := &Snapshot{
		Maps: &Maps{Map: []Map{
			{ID: 1, Key: "grassland", Name: "翠风草原", W: 256, H: 256, BirthX: 128, BirthY: 128},
			{ID: 2, Key: "royalia", Name: "王都", W: 256, H: 256, Safe: true, BirthX: 128, BirthY: 128},
			{ID: 3, Key: "tower", Name: "登衡塔", W: 256, H: 256, BirthX: 128, BirthY: 128}, // 无逐格卷=未开
		}},
		Monsters:  &Monsters{},
		Spawns:    &Spawns{Meta: SpawnMeta{SafeRadius: 8, RespawnDefault: 15, RespawnMaxS: 7200, MapMinMobs: 40, MapMaxMobs: 60, RowMaxCount: 12, EdgeMargin: 8, LadderFrom: 1, LadderTo: 80, LadderTol: 6}},
		Terrain:   []*TerrainGrid{g},
		TerrainBy: map[string]*TerrainGrid{"grassland": g, "royalia": {Map: "royalia", W: 256, H: 256}},
		Config:    &Config{TickHz: 20, WorldBoss: WorldBoss{Count: 1, RespawnHours: 2, LootRankTop: 10, PerMap: 1}},
		Drops: &Drops{
			BossBox: struct {
				RegionGuaranteed int `toml:"region_guaranteed"`
				WorldItems       int `toml:"world_items"`
			}{RegionGuaranteed: 2, WorldItems: 1},
			Roll: []DropRoll{{Key: "skill_book", BossBoxRateWan: 3000}},
		},
	}
	for i, lv := range spawnLevels {
		key := fmt.Sprintf("mob%d", i+1)
		snap.Monsters.Monster = append(snap.Monsters.Monster, Monster{
			ID: 1000 + i, Key: key, Name: fmt.Sprintf("怪%d", lv), Map: "grassland",
			Level: lv, HP: 100 + lv*10, DmgMin: lv, DmgMax: lv + 4, AI: "melee", IRPermil: 160,
		})
		snap.Spawns.Spawn = append(snap.Spawns.Spawn, Spawn{
			Map: "grassland", Monster: key, Count: 2, BandMin: 10 + lv, BandMax: 16 + lv,
		})
	}
	// 世界 Boss（80 级档由它之外的怪覆盖，见 spawnLevels 尾档 77）
	snap.Monsters.Monster = append(snap.Monsters.Monster, Monster{
		ID: 3001, Key: "wb", Name: "世界Boss", Map: "grassland", Level: 82, HP: 100000,
		DmgMin: 200, DmgMax: 240, AI: "boss", Boss: true, WorldBoss: true, IRPermil: 1500, ExpMult: 10,
	})
	snap.Spawns.Spawn = append(snap.Spawns.Spawn, Spawn{
		Map: "grassland", Monster: "wb", Count: 1, BandMin: 100, BandMax: 110, World: true,
	})
	return snap
}

// validateSpawn 跑夹具（mut 就地改一处），按 Load 的顺序跑齐三段校验。
func validateSpawn(t *testing.T, mut func(*Snapshot)) error {
	t.Helper()
	snap := spawnFixture()
	if mut != nil {
		mut(snap)
	}
	mapByKey := map[string]bool{}
	for _, mp := range snap.Maps.Map {
		mapByKey[mp.Key] = true
	}
	if err := validateMonsters(snap.Monsters, mapByKey); err != nil {
		return err
	}
	if err := validateSpawnLayout(snap); err != nil {
		return err
	}
	return validateBossBox(snap.Drops)
}

// lastWorldRow 取夹具里的世界行/怪（负例里反复用）。
func lastWorldRow(s *Snapshot) *Spawn { return &s.Spawns.Spawn[len(s.Spawns.Spawn)-1] }

// TestB66SpawnFixturePasses 夹具本身必须能过（否则下面的负例是在跟空气比划）。
func TestB66SpawnFixturePasses(t *testing.T) {
	if err := validateSpawn(t, nil); err != nil {
		t.Fatalf("fixture should pass: %v", err)
	}
	s := spawnFixture()
	total := 0
	for _, sp := range s.Spawns.Spawn {
		total += sp.Count
	}
	if total < 40 || total > 60 {
		t.Fatalf("fixture density %d out of range", total)
	}
}

// TestB66SpawnValidationRejects 每种坏写法都要在同一条规则上炸。
func TestB66SpawnValidationRejects(t *testing.T) {
	// 把整图搬到另一张图（负例里"未开图/安全区"两种情形都要连怪行一起挪）
	relocate := func(dst string) func(*Snapshot) {
		return func(s *Snapshot) {
			for i := range s.Spawns.Spawn {
				s.Spawns.Spawn[i].Map = dst
			}
			for i := range s.Monsters.Monster {
				s.Monsters.Monster[i].Map = dst
			}
		}
	}
	cases := []struct {
		name string
		mut  func(*Snapshot)
		want string
	}{
		{"未开图不许布点", relocate("tower"), "without terrain"},
		{"安全区零怪", relocate("royalia"), "safe map"},
		{"串图", func(s *Snapshot) { s.Monsters.Monster[0].Map = "tower" }, "串图"},
		{"密度下限", func(s *Snapshot) {
			for i := range s.Spawns.Spawn {
				s.Spawns.Spawn[i].Count = 1
			}
		}, "out of 40..60"},
		{"密度上限", func(s *Snapshot) {
			for i := range s.Spawns.Spawn {
				if s.Spawns.Spawn[i].World {
					continue // 世界行 count 必须是 1，改它先命中那条规则
				}
				s.Spawns.Spawn[i].Count = 7
			}
		}, "out of 40..60"},
		{"单行超上限", func(s *Snapshot) { s.Spawns.Spawn[0].Count = 13 }, "row_max_count"},
		{"band 压到出生圈", func(s *Snapshot) { s.Spawns.Spawn[0].BandMin = 4 }, "safe_radius"},
		{"band 无厚度", func(s *Snapshot) { s.Spawns.Spawn[0].BandMax = s.Spawns.Spawn[0].BandMin }, "band_max"},
		{"band 出内切圆", func(s *Snapshot) { lastWorldRow(s).BandMax = 130 }, "内切半径"},
		{"世界行手写 respawn_s", func(s *Snapshot) { lastWorldRow(s).RespawnS = 60 }, "respawn_s"},
		{"世界行 count≠1", func(s *Snapshot) { lastWorldRow(s).Count = 3 }, "count must be 1"},
		{"world 行指普通怪", func(s *Snapshot) {
			// 先摘掉 mob1 自己的行，否则先命中"重复布点行"，测的就不是这条规则了
			// （必须建新切片：append(s[:0],s[1:]...) 那类原地删容易删错一格）
			rows := make([]Spawn, 0, len(s.Spawns.Spawn))
			for _, sp := range s.Spawns.Spawn {
				if sp.Monster == "mob1" {
					continue
				}
				rows = append(rows, sp)
			}
			s.Spawns.Spawn = rows
			lastWorldRow(s).Monster = "mob1"
		}, "not world_boss"},
		{"世界 Boss 当普通怪铺", func(s *Snapshot) { lastWorldRow(s).World = false }, "must be placed with world=true"},
		{"实例数与承诺不符", func(s *Snapshot) { s.Config.WorldBoss.Count = 4 }, "config [world_boss].count"},
		{"等级断档", func(s *Snapshot) {
			// 摘掉中间段：夹具里 mobN 的等级是 spawnLevels[N-1]，删掉 mob6..15（等级 21~57）
			// 就留下 17 ↔ 61 的四十级空洞。只留行不怪会命中别的规则，所以整行摘掉。
			// 保留行 count 提到 5：否则 10 行×2=21 只，先撞"常驻 40..60"那条，测不到阶梯。
			keep := make([]Spawn, 0, len(s.Spawns.Spawn))
			for _, sp := range s.Spawns.Spawn {
				var idx int
				fmt.Sscanf(sp.Monster, "mob%d", &idx)
				if !sp.World && idx > 5 && idx < 16 {
					continue
				}
				if !sp.World {
					sp.Count = 5
				}
				keep = append(keep, sp)
			}
			s.Spawns.Spawn = keep
		}, "ladder broken"},
		{"重复布点行", func(s *Snapshot) {
			s.Spawns.Spawn = append(s.Spawns.Spawn, s.Spawns.Spawn[0])
		}, "duplicate spawn row"},
		{"count=0", func(s *Snapshot) { s.Spawns.Spawn[0].Count = 0 }, "bad count"},
		{"重生秒超上限", func(s *Snapshot) { s.Spawns.Spawn[0].RespawnS = 90000 }, "respawn_s"},
		{"ai 拼错", func(s *Snapshot) { s.Monsters.Monster[0].AI = "melee_" }, "not in enum"},
		{"普通怪 IR 越档", func(s *Snapshot) { s.Monsters.Monster[0].IRPermil = 90 }, "out of 100..300"},
		{"精英 IR 低于档", func(s *Snapshot) {
			s.Monsters.Monster[0].Elite = true
			s.Monsters.Monster[0].IRPermil = 160
		}, "out of 400..1500"},
		{"id 重复", func(s *Snapshot) { s.Monsters.Monster[1].ID = s.Monsters.Monster[0].ID }, "duplicate monster id"},
		{"key 重复", func(s *Snapshot) { s.Monsters.Monster[1].Key = s.Monsters.Monster[0].Key }, "duplicate monster key"},
		{"伤害区间反了", func(s *Snapshot) {
			s.Monsters.Monster[0].DmgMin, s.Monsters.Monster[0].DmgMax = 50, 30
		}, "bad dmg range"},
		{"血量非正", func(s *Snapshot) { s.Monsters.Monster[0].HP = 0 }, "bad hp"},
		{"怪引用不存在的图", func(s *Snapshot) { s.Monsters.Monster[0].Map = "noman" }, "unknown map"},
		{"世界怪没标 Boss", func(s *Snapshot) {
			for i := range s.Monsters.Monster {
				if s.Monsters.Monster[i].Key == "wb" {
					s.Monsters.Monster[i].Boss = false
				}
			}
		}, "requires boss"},
		{"宝箱件数写 0", func(s *Snapshot) { s.Drops.BossBox.RegionGuaranteed = 0 }, "must be ≥1"},
		{"没有盒专属 roll", func(s *Snapshot) {
			s.Drops.Roll[0].BossBoxRateWan = 0
		}, "boss_box_rate_wan"},
	}
	for _, c := range cases {
		err := validateSpawn(t, c.mut)
		if err == nil {
			t.Errorf("%s: expected reject, got nil", c.name)
			continue
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: want %q in %q", c.name, c.want, err)
		}
	}
}

// TestB66RealTables 真表正向：开放图密度、1→80 阶梯、世界 Boss 实例与刷新口径。
// 这一段就是判据的直接翻译——跑通它就不必再"跑图看看有没有断档"。
func TestB66RealTables(t *testing.T) {
	var s Store
	if err := s.Load(filepath.Join(repoRoot(t), "settings", "dataspec")); err != nil {
		t.Fatalf("load: %v", err)
	}
	snap := s.Get()

	open := map[string]bool{}
	for _, sp := range snap.Spawns.Spawn {
		open[sp.Map] = true
	}
	if len(open) != 7 {
		t.Fatalf("open maps=%d (want grassland/cave/frostvalley/elfwood/tower/sands/wasteland，C2-1 起七图)", len(open))
	}
	for key := range open {
		total := 0
		for _, sp := range snap.SpawnsFor(key) {
			total += sp.Count
		}
		if total < snap.Spawns.Meta.MapMinMobs || total > snap.Spawns.Meta.MapMaxMobs {
			t.Errorf("map %s 常驻 %d out of %d..%d", key, total,
				snap.Spawns.Meta.MapMinMobs, snap.Spawns.Meta.MapMaxMobs)
		}
	}
	// 判据本体：1..80 每级都要有 ±tol 的可打怪（校验器已保证，这里独立复算一次防"规则被绕过"）
	var lv []int
	for _, sp := range snap.Spawns.Spawn {
		if sp.World {
			continue
		}
		if mo := snap.MonsterByKey(sp.Monster); mo != nil {
			lv = append(lv, mo.Level)
		}
	}
	tol := snap.Spawns.Meta.LadderTol
	for p := 1; p <= snap.Spawns.Meta.LadderTo; p++ {
		ok := false
		for _, x := range lv {
			if absInt(x-p) <= tol {
				ok = true
				break
			}
		}
		if !ok {
			t.Errorf("ladder gap at level %d", p)
		}
	}
	// [world_boss] 三个键真被解析并被布点用掉
	wb := snap.Config.WorldBoss
	if wb.Count < 1 || wb.RespawnHours != 2 || wb.LootRankTop != 10 || wb.PerMap != 1 {
		t.Errorf("world_boss parsed wrong: %+v", wb)
	}
	if wb.RespawnS() != 7200 {
		t.Errorf("respawn_s=%d want 7200", wb.RespawnS())
	}
	worlds := 0
	for _, sp := range snap.Spawns.Spawn {
		if !sp.World {
			continue
		}
		worlds++
		if sp.RespawnS != 0 {
			t.Errorf("world row %s sets respawn_s", sp.Monster)
		}
		mo := snap.MonsterByKey(sp.Monster)
		if mo == nil || !mo.WorldBoss || !mo.Boss {
			t.Errorf("world row %s monster flags wrong", sp.Monster)
		}
	}
	if worlds != wb.Count {
		t.Errorf("world rows=%d config count=%d", worlds, wb.Count)
	}
	if snap.Config.ExpMult.WorldBossParty < 1 {
		t.Errorf("exp_mult.world_boss_party unparsed: %v", snap.Config.ExpMult.WorldBossParty)
	}
	if snap.Drops.BossBox.RegionGuaranteed != 2 || snap.Drops.BossBox.WorldItems != 1 {
		t.Errorf("boss_box parsed wrong: %+v", snap.Drops.BossBox)
	}
	var boxed int
	for _, r := range snap.Drops.Roll {
		if r.BossBoxRateWan > 0 {
			boxed++
		}
	}
	if boxed == 0 {
		t.Error("no [[roll]] has boss_box_rate_wan")
	}
	// "28 怪"扩编后的口径：名册 ≥40；1→80 的四张练级图每张 ≥8 个专属物种。
	// C2-1 起高级三图（tower/sands/wasteland）等级窗口窄（各约 25 级），4~5 物种
	// 就把 ±6 阶梯铺满；再硬凑物种只会出"填数怪"（每只都要专属贴图），不给玩法加东西。
	if len(snap.Monsters.Monster) < 40 {
		t.Errorf("monster roster shrank: %d", len(snap.Monsters.Monster))
	}
	lateGame := map[string]bool{"tower": true, "sands": true, "wasteland": true}
	for key := range open {
		n := 0
		for _, mo := range snap.Monsters.Monster {
			if mo.Map == key {
				n++
			}
		}
		min := 8
		if lateGame[key] {
			min = 4
		}
		if n < min {
			t.Errorf("map %s has only %d species (want ≥%d)", key, n, min)
		}
	}
}

// TestB66SpawnMetaNormalization 元参数缺省回填：表里整段 [spawn_meta] 删掉也必须能用
// （world 侧读 Meta.RespawnDefault，回填漏了就是"重生 0 秒"）。
func TestB66SpawnMetaNormalization(t *testing.T) {
	var sm SpawnMeta
	if err := sm.Normalize(); err != nil {
		t.Fatalf("empty meta should backfill: %v", err)
	}
	if sm.SafeRadius != 8 || sm.RespawnDefault != 15 || sm.MapMinMobs != 40 || sm.MapMaxMobs != 60 || sm.LadderTol != 6 {
		t.Fatalf("defaults: %+v", sm)
	}
	var wb WorldBoss
	if err := wb.Normalize(); err != nil {
		t.Fatalf("empty world_boss should backfill: %v", err)
	}
	if wb.RespawnHours != 2 || wb.LootRankTop != 10 || wb.PerMap != 1 || wb.RespawnS() != 7200 {
		t.Fatalf("world_boss defaults: %+v", wb)
	}
	badMeta := SpawnMeta{SafeRadius: -1}
	if err := badMeta.Normalize(); err == nil {
		t.Error("negative safe_radius should reject")
	}
	badWB := WorldBoss{RespawnHours: 200}
	if err := badWB.Normalize(); err == nil {
		t.Error("respawn_hours beyond a week should reject")
	}
}

// TestC2LadderTo160 是 C2-1 的判据锚：ladder_to 抬到 160 后，1..160 每个玩家等级
// 都要有 |怪级−L| ≤ tol 的**已布点**可打对象（世界 Boss 不算），且高级三图真开图
// （有 terrain + 有布点 + 密度达标）。载入期 fatal 已保证这些，这里独立复算一遍，
// 防"校验器被改松而没人发现"。
func TestC2LadderTo160(t *testing.T) {
	var s Store
	if err := s.Load(filepath.Join(repoRoot(t), "settings", "dataspec")); err != nil {
		t.Fatalf("load: %v", err)
	}
	snap := s.Get()

	if got := snap.Spawns.Meta.LadderTo; got != 160 {
		t.Fatalf("ladder_to=%d，C2-1 判据要求 160（二转 Lv140 之后还要能打到 160）", got)
	}
	tol := snap.Spawns.Meta.LadderTol

	// 三图开图证据：terrain 在、布点在、密度在 40~60。
	for _, key := range []string{"tower", "sands", "wasteland"} {
		if snap.TerrainFor(key) == nil {
			t.Errorf("map %s 缺 terrain（未开图）", key)
		}
		total := 0
		for _, sp := range snap.SpawnsFor(key) {
			total += sp.Count
		}
		if total < snap.Spawns.Meta.MapMinMobs || total > snap.Spawns.Meta.MapMaxMobs {
			t.Errorf("map %s 常驻 %d out of %d..%d", key, total,
				snap.Spawns.Meta.MapMinMobs, snap.Spawns.Meta.MapMaxMobs)
		}
	}

	// 阶梯本体：1..160 每级独立复算。
	var lv []int
	for _, sp := range snap.Spawns.Spawn {
		if sp.World {
			continue // 世界 Boss 不进阶梯池（按定义打不过，拿它填档=自欺）
		}
		if mo := snap.MonsterByKey(sp.Monster); mo != nil {
			lv = append(lv, mo.Level)
		}
	}
	for p := 1; p <= 160; p++ {
		ok := false
		for _, x := range lv {
			if absInt(x-p) <= tol {
				ok = true
				break
			}
		}
		if !ok {
			t.Errorf("C2 ladder gap at level %d（判据：1→160 无断档）", p)
		}
	}

	// 高段怪真进了池：Lv81~165 的代表怪都必须有布点行（图鉴怪≠可打怪）。
	placed := map[string]bool{}
	for _, sp := range snap.Spawns.Spawn {
		placed[sp.Monster] = true
	}
	for _, key := range []string{
		"towergolem", "runesentry", "runearchon", "floorlord",
		"vortexdrifter", "brineshade", "deepwatcher", "drownedmaw", "vortexmanta",
		"ashenreaver", "ashenworm", "ashenwarlord", "emberfiend",
	} {
		if !placed[key] {
			t.Errorf("怪 %s 没有布点行（进不了阶梯池）", key)
		}
	}
	// 最终世界 Boss：chaoslord 必须有 world 行且落在 wasteland。
	found := false
	for _, sp := range snap.Spawns.Spawn {
		if sp.Monster == "chaoslord" {
			found = sp.World && sp.Map == "wasteland"
		}
	}
	if !found {
		t.Error("chaoslord 应以 world=true 布在 wasteland（C2-1 开图后 [world_boss].count=2 的另一尊）")
	}
}
