// terrain.go — P5 世界实体感第一支柱：逐格可走性 + 建筑外观层。
//
// 数据分层（决策 D1 修订版：逐格为权威，但不照抄原版）：
//   - dataspec/terrain/<map>.terrain ＝ **逐格阻挡**（可走性唯一权威），文本 RLE，原创摆位；
//     不是 0.97k TerrainNN.att 的转换产物（同语义、不同数据），5 图合计 5.8KB 文本。
//   - dataspec/structures.toml ＝ 建筑**外观层**（贴图键/占地/遮挡高度/雷达描边），
//     仅在 terrain/ 缺失时回退充当可走性来源（老数据目录兼容）。
//
// 三端同源纪律：
//   - 服务端：启动期把逐格表装成位图（256×256 bit = 8KB/图），walkable O(1)；
//   - 客户端：进场收 map_struct（外观）+ map_cells（阻挡 run）建同一张位图，预测同规则；
//   - 固件：不建位图（省 8KB RAM），直接按 map_cells 的 run 数组线性查（≤512 段 × 6B）。
package world

import (
	"math"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/gen"
)

// CellRun 同行连续的阻挡段（map_cells 下发单元）。
type CellRun struct {
	Y, X, N int
}

// Terrain 单图阻挡栅格（建图期一次性构造，运行期只读 → 无需加锁）。
type Terrain struct {
	W, H  int // 格数（与 Map.W/H 同源，向下取整）
	bits  []uint64
	count int // 阻挡格数（启动日志/校验）
	cells bool
	runs  []CellRun
	rects []dataspec.Structure
}

// NewTerrainFromGrid 由逐格表构造（P5 权威路径）。
func NewTerrainFromGrid(g *dataspec.TerrainGrid, rects []dataspec.Structure) *Terrain {
	t := &Terrain{W: g.W, H: g.H, bits: make([]uint64, (g.W*g.H+63)/64), rects: rects, cells: true}
	for i, v := range g.Blocked {
		if v {
			t.bits[i>>6] |= 1 << (uint(i) & 63)
			t.count++
		}
	}
	t.buildRuns()
	return t
}

// NewTerrain 矩形栅格化回退（terrain/ 未落盘时）。覆盖格 = [x,x+w)×[y,y+h)（左下闭右上开）。
func NewTerrain(w, h int, rects []dataspec.Structure) *Terrain {
	if w <= 0 {
		w = 256
	}
	if h <= 0 {
		h = 256
	}
	t := &Terrain{W: w, H: h, bits: make([]uint64, (w*h+63)/64), rects: rects}
	for i := range rects {
		s := &rects[i]
		if !s.Block {
			continue
		}
		for ix := s.X; ix < s.X+s.W; ix++ {
			if ix < 0 || ix >= w {
				continue
			}
			for iy := s.Y; iy < s.Y+s.H; iy++ {
				if iy < 0 || iy >= h {
					continue
				}
				b := iy*w + ix
				if t.bits[b>>6]&(1<<(uint(b)&63)) != 0 {
					continue // 重叠只计一次
				}
				t.bits[b>>6] |= 1 << (uint(b) & 63)
				t.count++
			}
		}
	}
	t.buildRuns()
	return t
}

// buildRuns 扫描阻挡 run（下发用；建图期一次，O(W·H)）。
func (t *Terrain) buildRuns() {
	for y := 0; y < t.H; y++ {
		for x := 0; x < t.W; {
			if !t.Blocked(x, y) {
				x++
				continue
			}
			n := 0
			for x+n < t.W && t.Blocked(x+n, y) {
				n++
			}
			t.runs = append(t.runs, CellRun{Y: y, X: x, N: n})
			x += n
		}
	}
}

// FromCells 位图是否来自逐格表（false = 矩形回退，说明 terrain/ 缺失）。
func (t *Terrain) FromCells() bool { return t != nil && t.cells }

// Blocked 格坐标（整数）是否阻挡。越界视为阻挡（图内边界由 clampTile 负责）。
func (t *Terrain) Blocked(ix, iy int) bool {
	if t == nil || ix < 0 || iy < 0 || ix >= t.W || iy >= t.H {
		return true
	}
	b := iy*t.W + ix
	return t.bits[b>>6]&(1<<(uint(b)&63)) != 0
}

// Count 阻挡格数。
func (t *Terrain) Count() int {
	if t == nil {
		return 0
	}
	return t.count
}

// Rects 外观层矩形（下发顺序 = 表内顺序，保证三端确定性）。
func (t *Terrain) Rects() []dataspec.Structure {
	if t == nil {
		return nil
	}
	return t.rects
}

// CellRuns 阻挡 run 列表（可走格不下发）。
func (t *Terrain) CellRuns() []CellRun {
	if t == nil {
		return nil
	}
	return t.runs
}

// buildTerrain 逐格表优先（权威），缺文件/尺寸不符时按矩形回退。
func buildTerrain(snap *dataspec.Snapshot, key string, w, h int) *Terrain {
	if g := snap.TerrainFor(key); g != nil && g.W == w && g.H == h {
		return NewTerrainFromGrid(g, snap.StructuresFor(key))
	}
	return NewTerrain(w, h, snap.StructuresFor(key))
}

// tileFloor 连续 tile 坐标 → 所在格（y 北正，与 entity 坐标同系）。
func tileFloor(v float64) int {
	if math.IsNaN(v) || v < 0 {
		return 0
	}
	return int(math.Floor(v))
}

// walkable 实体中心所在格可走。nil 栅格（空表/单图测试）= 全可走，兼容 P0~P4 行为。
func (m *Map) walkable(x, y float64) bool {
	if m.terr == nil {
		return true
	}
	return !m.terr.Blocked(tileFloor(x), tileFloor(y))
}

// tryStep 权威位移裁决：整步可走 → 落子；否则斜向贴墙滑动（先 X 后 Y）；都不行原地停。
// 返回是否发生位移。保留 e.Dir（客户端可播转身），避免撞墙时方向乱跳。
func (m *Map) tryStep(e *Entity, dx, dy float64) bool {
	ox, oy := e.X, e.Y
	nx := clampTile(ox+dx, m.W)
	ny := clampTile(oy+dy, m.H)
	if m.walkable(nx, ny) {
		e.X, e.Y = nx, ny
		return nx != ox || ny != oy
	}
	if dx != 0 && m.walkable(nx, oy) {
		e.X = nx
		return e.X != ox
	}
	if dy != 0 && m.walkable(ox, ny) {
		e.Y = ny
		return e.Y != oy
	}
	return false
}

// freeSpotNear 在 (x,y) 半径 r 内取可走格：锚点优先 → 随机重采 24 次 → 螺旋最近可走格。
// 用途：出生/复活、刷怪锚点、掉落实体、传送落点。绝不落进墙里（掉落进墙=死账）。
func (m *Map) freeSpotNear(x, y, r float64) (float64, float64) {
	x = clampTile(x, m.W)
	y = clampTile(y, m.H)
	if m.walkable(x, y) {
		return x, y
	}
	if r <= 0 {
		r = 1
	}
	for i := 0; i < 24; i++ {
		nx := clampTile(x+(m.rng.Float64()*2-1)*r, m.W)
		ny := clampTile(y+(m.rng.Float64()*2-1)*r, m.H)
		if m.walkable(nx, ny) {
			return nx, ny
		}
	}
	if sx, sy, ok := m.nearestWalkable(x, y); ok {
		if m.log != nil {
			m.log.Printf("map %s freeSpotNear fallback (%.0f,%.0f)→(%.0f,%.0f): anchor blocked", m.Key, x, y, sx, sy)
		}
		return sx, sy
	}
	return x, y // 全图阻塞（不应发生，加载期已校验）
}

// nearestWalkable 由内向外逐格环搜最近可走格（半径上限 32，够避让任何单体建筑）。
func (m *Map) nearestWalkable(x, y float64) (float64, float64, bool) {
	cx, cy := tileFloor(x), tileFloor(y)
	const maxR = 32
	for r := 1; r <= maxR; r++ {
		for dy := -r; dy <= r; dy++ {
			for dx := -r; dx <= r; dx++ {
				if abs(dx) != r && abs(dy) != r {
					continue // 只扫本圈周长
				}
				ix, iy := cx+dx, cy+dy
				if ix < 0 || iy < 0 || float64(ix) >= m.W || float64(iy) >= m.H {
					continue
				}
				if m.walkable(float64(ix)+0.5, float64(iy)+0.5) {
					return float64(ix) + 0.5, float64(iy) + 0.5, true
				}
			}
		}
	}
	return 0, 0, false
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// StructLayerMsgs 进场下发的建筑外观帧数与阻挡 run 数（填 map_info 的 n_struct/n_cell 哨兵）。
func (m *Map) StructLayerMsgs() (nStruct, nCell int) {
	return len(m.terr.Rects()), len(m.terr.CellRuns())
}

// SendStructLayer 进场/接管统一下发世界层：先 map_struct（外观），后 map_cells（阻挡 run）。
// 顺序即纪律：条数由 map_info.n_struct/n_cell 预先声明，客户端按计数建图，收到即渲染，不等齐。
// 可走格不下发 → royalia 最重图也只有 64 行/约 90 段，首包增量 <1KB。
func (m *Map) SendStructLayer(e *Entity) {
	if e == nil || e.sink == nil || m.terr == nil {
		return
	}
	rs := m.terr.Rects()
	for i := range rs {
		s := &rs[i]
		var flags uint8
		if s.Block {
			flags = 1 // 仅参考位：可走性由 map_cells 裁决
		}
		e.sink.Send(gen.MsgMapStruct, enc(&gen.MapStruct{
			Id: u16b(s.ID), Kind: s.KindID(), Key: s.Key,
			X: u16b(s.X), Y: u16b(s.Y), W: u16b(s.W), H: u16b(s.H),
			Height: u16b(s.Height), Flags: flags,
		}))
	}
	for _, r := range m.terr.CellRuns() {
		e.sink.Send(gen.MsgMapCells, enc(&gen.MapCells{
			Y: u16b(r.Y), X: u16b(r.X), Run: u16b(r.N), Kind: 1, // 1=阻挡
		}))
	}
}

// SendMapInfoLayer map_info（含 n_struct/n_cell 哨兵）+ 紧随其后的世界层帧。
// 进场序列中"map_info 之后、char_info 之前"是固定插入点：客户端收到 enter_scene 已清场，
// 收到 map_info 即知随后有多少外观帧/阻挡帧，可先建位图再收实体，不必等齐才开始渲染。
func (m *Map) SendMapInfoLayer(e *Entity) {
	if e == nil || e.sink == nil {
		return
	}
	w, h, biome, safe := m.Dims()
	ns, nc := m.StructLayerMsgs()
	e.sink.Send(gen.MsgMapInfo, enc(&gen.MapInfo{
		MapId: m.ID, W: w, H: h, Biome: biome, Safe: u8b(safe),
		NStruct: u16b(ns), NCell: u16b(nc),
	}))
	m.SendStructLayer(e)
}

// u16b 负数/溢出裁断（表内坐标本应非负，此处防脏表把下发打崩）。
func u16b(v int) uint16 {
	if v <= 0 {
		return 0
	}
	if v > math.MaxUint16 {
		return math.MaxUint16
	}
	return uint16(v)
}
