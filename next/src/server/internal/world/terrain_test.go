// terrain_test.go — P5 B1 验收：栅格语义（三端同定义）、贴墙滑动、落点可走、墙能挡怪。
package world

import (
	"math"
	"math/rand"
	"path/filepath"
	"testing"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/repo"
)

func loadRepoSpec(t *testing.T) *dataspec.Store {
	t.Helper()
	var s dataspec.Store
	if err := s.Load(filepath.Join(repo.Root(), "settings", "dataspec")); err != nil {
		t.Fatalf("dataspec: %v", err)
	}
	return &s
}

// testMap 手工建图（不起 actor goroutine，tick 由测试直接驱动，结论确定）
func testMap(t *testing.T, rects ...dataspec.Structure) *Map {
	t.Helper()
	m := &Map{
		ID: 9, Key: "test", W: 256, H: 256, Birth: [2]float64{128, 128},
		spec:     loadRepoSpec(t),
		entities: map[uint32]*Entity{},
		rng:      rand.New(rand.NewSource(11)),
	}
	m.terr = NewTerrain(int(m.W), int(m.H), rects)
	return m
}

func block(id int, x, y, w, h int) dataspec.Structure {
	return dataspec.Structure{ID: id, Map: "test", Kind: "rock", Key: "t", X: x, Y: y, W: w, H: h, Block: true}
}

// TestTerrainHalfOpenCoverage 锁定"左下角闭、右上角开"：客户端/固件必须同语义。
func TestTerrainHalfOpenCoverage(t *testing.T) {
	st := block(1, 10, 20, 2, 3) // 覆盖 x10..11 × y20..22
	tr := NewTerrain(64, 64, []dataspec.Structure{st})
	if !st.Covers(10, 20) || !st.Covers(11, 22) {
		t.Fatal("左下/右上内角应被覆盖")
	}
	if st.Covers(12, 20) || st.Covers(10, 23) || st.Covers(9, 20) {
		t.Fatal("右上开区间不得覆盖")
	}
	if got := tr.Count(); got != 6 {
		t.Fatalf("blocked tiles=%d want 6", got)
	}
	if !tr.Blocked(10, 20) || tr.Blocked(12, 20) || tr.Blocked(10, 23) {
		t.Fatal("位图与 Covers 语义不一致")
	}
	if !tr.Blocked(-1, 0) || !tr.Blocked(0, 64) { // 越界=阻挡（边界另由 clampTile 管）
		t.Fatal("越界应视为阻挡")
	}
	// 装饰不阻挡
	tr2 := NewTerrain(64, 64, []dataspec.Structure{{ID: 2, X: 5, Y: 5, W: 3, H: 3, Block: false}})
	if tr2.Count() != 0 || tr2.Blocked(5, 5) {
		t.Fatal("block=false 仅装饰，不得参与可走性")
	}
}

// TestTryStepBlockedAndSlide 正撞停止、斜向贴墙滑动（保留 Dir 便于客户端播转身）。
func TestTryStepBlockedAndSlide(t *testing.T) {
	m := testMap(t, block(1, 100, 120, 20, 1)) // y=120 一行横墙，x100..119
	p := &Entity{EID: 1, Kind: KindPlayer, X: 105, Y: 121.4, speed: 4.0, Dir: 4}
	m.entities[p.EID] = p
	// 向南直撞墙：走 20 tick 后仍应在墙北侧（y ≥ 121）
	for i := 0; i < 20; i++ {
		m.tryStep(p, dirDX[p.Dir]*p.speed/20.0, dirDY[p.Dir]*p.speed/20.0)
	}
	if p.Y < 121 {
		t.Fatalf("穿墙了：y=%.3f", p.Y)
	}
	if p.Dir != 4 {
		t.Fatalf("撞墙应保留朝向，dir=%d", p.Dir)
	}
	// 斜向（西南）→ Y 被挡，X 分量滑动通过
	q := &Entity{EID: 2, Kind: KindPlayer, X: 105, Y: 121.4, speed: 4.0, Dir: 5}
	m.entities[q.EID] = q
	x0 := q.X
	for i := 0; i < 10; i++ {
		m.tryStep(q, dirDX[q.Dir]*q.speed/20.0, dirDY[q.Dir]*q.speed/20.0)
	}
	if !(q.X < x0) {
		t.Fatalf("斜向贴墙应沿 X 滑动：x %.3f→%.3f", x0, q.X)
	}
	if q.Y < 121 {
		t.Fatalf("滑动不得穿墙：y=%.3f", q.Y)
	}
}

// TestFreeSpotNear 锚点在墙里 → 重采/螺旋退到可走格（掉落、刷怪、复活共用）。
func TestFreeSpotNear(t *testing.T) {
	m := testMap(t, block(1, 126, 126, 5, 5)) // 中心 5×5 实心块
	for i := 0; i < 50; i++ {
		x, y := m.freeSpotNear(128, 128, 1.5)
		if !m.walkable(x, y) {
			t.Fatalf("freeSpotNear 返回阻挡格 (%.2f,%.2f)", x, y)
		}
		if d := dist2(128, 128, x, y); d > 6 {
			t.Fatalf("退让过远：d=%.2f", d)
		}
	}
	// 全图阻塞（超出螺旋半径）→ 原样返回并记 warn，不 panic
	tight := testMap(t, block(1, 0, 0, 256, 256))
	if x, y := tight.freeSpotNear(128, 128, 2); x != 128 || y != 128 {
		t.Fatalf("全阻应回退原坐标，得 (%.2f,%.2f)", x, y)
	}
}

func dist2(ax, ay, bx, by float64) float64 {
	return math.Hypot(ax-bx, ay-by)
}

// TestMobBlockedByWall 墙隔断：玩家隔墙站桩，怪追不上（"有城有林"的机制证明）。
func TestMobBlockedByWall(t *testing.T) {
	m := testMap(t, block(1, 120, 124, 12, 10)) // x120..131 × y124..133 厚墙（无门洞）
	p := &Entity{EID: 1, Kind: KindPlayer, X: 126, Y: 120, speed: 4.0, Dir: 8,
		HP: 500, MaxHP: 500, Level: 100}
	mu := &dataspec.Monster{ID: 2001, Name: "挡墙测试怪", AI: "melee", HP: 100, Level: 5}
	mo := &Entity{EID: 2, Kind: KindMonster, X: 126, Y: 138, speed: 2.8, Dir: 8,
		HP: 100, MaxHP: 100, mob: &MobData{spec: mu, homeX: 126, homeY: 138, respawnS: 15}}
	m.entities[p.EID] = p
	m.entities[mo.EID] = mo
	m.order = []uint32{p.EID, mo.EID}
	for tick := int64(1); tick <= 400; tick++ { // 20s @20Hz
		m.mobAI(tick)
	}
	if mo.Y <= 133 { // 墙南边界：覆盖 y124..133（右上开）
		t.Fatalf("怪穿过阻挡墙：y=%.3f", mo.Y)
	}
	if d := dist(mo, p); d < 6 {
		t.Fatalf("怪应被墙隔断无法贴脸：d=%.2f", d)
	}
}

// TestSpawnAndDropLandWalkable 刷怪锚点与掉落实体必须落在可走格。
// B6-6：锚点从 spawnPoint(ring,boss) 改成按布点带取点（bandPoint），断言口径不变。
func TestSpawnAndDropLandWalkable(t *testing.T) {
	m := testMap(t, block(1, 130, 126, 20, 20))
	for i := 0; i < 200; i++ {
		x, y := m.bandPoint(dataspec.Spawn{BandMin: 8, BandMax: 28})
		if !m.walkable(x, y) {
			t.Fatalf("刷怪锚点落在墙里 (%.2f,%.2f)", x, y)
		}
	}
	x, y := m.spawnPointNear(135, 135, 2) // 锚点在墙中心
	if !m.walkable(x, y) {
		t.Fatalf("复活点落在阻挡格 (%.2f,%.2f)", x, y)
	}
	d := m.spawnDrop(135, 135, 4001, 0, 0, 1, nil) // 掉落锚点在墙中心
	if d == nil {
		t.Fatal("spawnDrop 失败（items 表缺 4001？）")
	}
	if !m.walkable(d.X, d.Y) {
		t.Fatalf("掉落在阻挡格：(%.2f,%.2f)", d.X, d.Y)
	}
}

// TestCellsAreAuthority 逐格是可走性唯一权威：矩形说挡但逐格开门 → 可走；
// 逐格在矩形外精修一格 → 不可走。矩形只当外观层。
func TestCellsAreAuthority(t *testing.T) {
	m := testMap(t)
	g := &dataspec.TerrainGrid{Map: "test", W: 256, H: 256, Blocked: make([]bool, 256*256)}
	g.Blocked[130*256+120] = true // 矩形外的单格障碍（逐格层才表达得出）
	rect := block(7, 122, 131, 4, 2)
	for x := 122; x < 126; x++ { // 同矩形在逐格里开一道门（x123 放行）
		for y := 131; y < 133; y++ {
			if x != 123 {
				g.Blocked[y*256+x] = true
			}
		}
	}
	m.terr = NewTerrainFromGrid(g, []dataspec.Structure{rect})
	if m.terr.FromCells() != true {
		t.Fatal("应标记为逐格来源")
	}
	if m.walkable(120.5, 130.5) {
		t.Fatal("逐格精修的单格障碍必须生效")
	}
	if !m.walkable(123.5, 131.5) {
		t.Fatal("逐格开门应覆盖矩形的阻挡（矩形=外观层）")
	}
	if m.walkable(122.5, 131.5) || m.walkable(125.5, 131.5) {
		t.Fatal("矩形其余格在逐格里仍是阻挡")
	}
	if got := len(m.terr.CellRuns()); got != 5 { // 单格 1 段 + y131/132 各被门洞劈成 2 段
		t.Fatalf("CellRuns=%d want 5（map_cells 下发段数）", got)
	}
	if ns, nc := m.StructLayerMsgs(); ns != 1 || nc != 5 {
		t.Fatalf("map_info 哨兵 n_struct=%d n_cell=%d want 1/5", ns, nc)
	}
	// 回退路径：无逐格表时矩形栅格生效（老数据目录仍可用）
	m2 := testMap(t, rect)
	if m2.terr.FromCells() {
		t.Fatal("矩形回退不应标记 cells")
	}
	if m2.walkable(122.5, 131.5) || !m2.walkable(120.5, 130.5) {
		t.Fatal("回退栅格应按矩形全挡")
	}
}

// TestRepoStructuresWalkable 真实表自检：5 图结构生效且出生点可走（防"表改了没生效"）。
func TestRepoStructuresWalkable(t *testing.T) {
	snap := loadRepoSpec(t).Get()
	if snap.Structures == nil || len(snap.Structures.Structure) < 50 {
		t.Fatalf("structures 表未加载：%v", snap.Structures)
	}
	if len(snap.Terrain) < 5 {
		t.Fatalf("terrain 逐格表未加载：%d 图（跑 server/cmd/terraingen -gen）", len(snap.Terrain))
	}
	for _, key := range []string{"royalia", "grassland", "cave", "frostvalley", "elfwood"} {
		mp := snap.MapByKey(key)
		if mp == nil {
			t.Fatalf("maps 缺 %s", key)
		}
		rs := snap.StructuresFor(key)
		if len(rs) == 0 {
			t.Fatalf("%s 无结构（摆位未生效？）", key)
		}
		g := snap.TerrainFor(key)
		if g == nil {
			t.Fatalf("%s 无逐格地形表", key)
		}
		tr := NewTerrainFromGrid(g, rs)
		if tr.Count() == 0 {
			t.Fatalf("%s 栅格为空", key)
		}
		if tr.Blocked(mp.BirthX, mp.BirthY) {
			t.Fatalf("%s 出生点 (%d,%d) 落在阻挡格", key, mp.BirthX, mp.BirthY)
		}
		if len(tr.CellRuns()) == 0 {
			t.Fatalf("%s 阻挡 run 为空（map_cells 无数据可下发）", key)
		}
		if ns, nc := len(tr.Rects()), len(tr.CellRuns()); ns == 0 || nc > 512 {
			t.Fatalf("%s 世界层帧数失衡 n_struct=%d n_cell=%d（首包预算 ≤512 段）", key, ns, nc)
		}
	}
}
