// terrain.go — P5 逐格地形（可走性权威数据）。
//
// 数据形态：dataspec/terrain/<map>.terrain（文本 RLE，原创摆位，非 0.97k .att 转换物）。
//
//	# reliquia terrain v1
//	# map=royalia w=256 h=256
//	<y> <len:state> ...     state 0=可走 1=阻挡；同 run 内状态必须交替（行首可为阻挡）；
//	                        未列出的 y 行 = 全可走；行尾 "!! hand" = 人工精修标记（解析忽略）
//
// 纪律：
//   - **逐格是可走性的唯一权威**；structures.toml 的矩形降级为"外观/占位绘制/遮挡"层，
//     加载期只做漂移报告（不 fatal），这样门洞、单格障碍可手工精修而不必回改矩形。
//   - 坐标系：x 右正、y 北正（与服务端 entity 坐标同系）；行内长度合计必须 == w。
//   - 三端同源：Go 服务端栅格化、Godot 客户端、ESP32 固件共用本格式与解析约定。
package dataspec

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// TerrainDirName 逐格地形子目录（dataspec/terrain/<map>.terrain）。
const TerrainDirName = "terrain"

// TerrainFiles 列出 dir/terrain 下的地形文件（按名排序，保证 digest 确定性）。
func TerrainFiles(dir string) ([]string, error) {
	ents, err := os.ReadDir(filepath.Join(dir, TerrainDirName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("terrain: %w", err)
	}
	var out []string
	for _, e := range ents {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".terrain") {
			out = append(out, filepath.Join(dir, TerrainDirName, e.Name()))
		}
	}
	sort.Strings(out)
	return out, nil
}

// LoadTerrain 解析全部地形文件；文件必须对应 maps 表里的图，且行宽与图幅严格一致。
// 无 terrain/ 目录（P5 之前的旧数据目录/单测）→ 返回空切片，可走性回退矩形栅格。
func LoadTerrain(dir string, mp *Maps) ([]*TerrainGrid, error) {
	files, err := TerrainFiles(dir)
	if err != nil {
		return nil, err
	}
	var out []*TerrainGrid
	for _, p := range files {
		key := strings.TrimSuffix(filepath.Base(p), ".terrain")
		var m *Map
		for i := range mp.Map {
			if mp.Map[i].Key == key {
				m = &mp.Map[i]
				break
			}
		}
		if m == nil {
			return nil, fmt.Errorf("terrain/%s.terrain: maps 表无此图", key)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, fmt.Errorf("terrain/%s.terrain: %w", key, err)
		}
		first := strings.TrimSpace(strings.SplitN(string(b), "\n", 2)[0])
		if first != TerrainMagic {
			return nil, fmt.Errorf("terrain/%s.terrain: 首行应为 %q（格式版本不符）", key, TerrainMagic)
		}
		g, err := ParseTerrain(key, string(b), m.W, m.H)
		if err != nil {
			return nil, err
		}
		g.Src = filepath.Base(p)
		out = append(out, g)
	}
	return out, nil
}

// TerrainFor 图的逐格权威（nil = 该图未落盘，全可走）。
func (s *Snapshot) TerrainFor(mapKey string) *TerrainGrid {
	if s == nil || s.TerrainBy == nil {
		return nil
	}
	return s.TerrainBy[mapKey]
}

// LinkTerrain 装载 terrain/、校验功能点、与 structures 做漂移对账。
// 调用位置：Load 内所有表解码之后、validateStructures 之后。
//
// 规则（决策 D1 修订：逐格为权威，矩形降级为外观层）：
//   - terrain/ 不存在（旧数据目录）→ 跳过，服务端回退矩形栅格；
//   - terrain/ 存在：**凡有阻挡矩形的图必须有同名地形文件**（防"生成一半就提交"）；
//   - 功能点（出生点/NPC/传送口/传送落点）在逐格表里必须可走，否则 fatal；
//   - 逐格与矩形不一致只记 note（门洞、单格障碍是逐格的正当精修用途），服务端启动日志打印。
func LinkTerrain(s *Snapshot, dir string) error {
	tdir := filepath.Join(dir, TerrainDirName)
	if _, err := os.Stat(tdir); err != nil {
		return nil // 无 terrain/ 目录（P5 前数据目录）→ 可走性回退矩形栅格
	}
	grids, err := LoadTerrain(dir, s.Maps)
	if err != nil {
		return err
	}
	by := map[string]*TerrainGrid{}
	for _, g := range grids {
		if by[g.Map] != nil {
			return fmt.Errorf("terrain: 图 %s 重复落盘", g.Map)
		}
		by[g.Map] = g
	}
	// 阻挡矩形所在图必须有逐格文件
	need := map[string]bool{}
	for i := range s.Structures.Structure {
		st := &s.Structures.Structure[i]
		if st.Block {
			need[st.Map] = true
		}
	}
	for k := range need {
		if by[k] == nil {
			return fmt.Errorf("terrain: 图 %q 有阻挡矩形但缺 terrain/%s.terrain（跑 server/cmd/terraingen -gen）", k, k)
		}
	}
	// 功能点可走性（逐格口径）
	check := func(what, mapKey string, x, y int) error {
		g := by[mapKey]
		if g == nil {
			return nil
		}
		if g.BlockedAt(x, y) {
			return fmt.Errorf("%s (%s @%d,%d) 落在 terrain 阻挡格（逐格是可走性权威）", what, mapKey, x, y)
		}
		return nil
	}
	for i := range s.Maps.Map {
		m := &s.Maps.Map[i]
		if err := check("map birth", m.Key, m.BirthX, m.BirthY); err != nil {
			return err
		}
	}
	for i := range s.Npcs.Npc {
		n := &s.Npcs.Npc[i]
		if err := check(fmt.Sprintf("npc %s", n.Key), n.Map, n.X, n.Y); err != nil {
			return err
		}
	}
	for i := range s.Portals.Portal {
		p := &s.Portals.Portal[i]
		if err := check(fmt.Sprintf("portal %s", p.Key), p.Map, p.X, p.Y); err != nil {
			return err
		}
		if err := check(fmt.Sprintf("portal %s 落点", p.Key), p.To, p.ToX, p.ToY); err != nil {
			return err
		}
	}
	// 漂移对账（不 fatal，供 B3 摆位复核）
	for _, g := range grids {
		sts := s.StructuresFor(g.Map)
		structBlocked := make([]bool, g.W*g.H)
		for i := range sts {
			st := &sts[i]
			if !st.Block {
				continue
			}
			for x := st.X; x < st.X+st.W && x < g.W; x++ {
				for y := st.Y; y < st.Y+st.H && y < g.H; y++ {
					if x >= 0 && y >= 0 {
						structBlocked[y*g.W+x] = true
					}
				}
			}
		}
		extra, gated := 0, 0
		for i := range g.Blocked {
			if g.Blocked[i] && !structBlocked[i] {
				extra++
			}
			if structBlocked[i] && !g.Blocked[i] {
				gated++
			}
		}
		if extra > 0 || gated > 0 {
			s.TerrainNotes = append(s.TerrainNotes, fmt.Sprintf(
				"%s: 逐格阻挡 %d 格；矩形外精修 +%d / 门洞放行 -%d", g.Map, g.Count(), extra, gated))
		}
	}
	sort.Slice(grids, func(i, j int) bool { return grids[i].Map < grids[j].Map })
	s.Terrain = grids
	s.TerrainBy = by
	return nil
}

// TerrainMagic 文件首行标识（换格式时递增，加载期校验）。
const TerrainMagic = "# reliquia terrain v1"

// TerrainGrid 单图逐格阻挡。Blocked 行优先，索引 = y*w + x。
type TerrainGrid struct {
	Map      string
	W, H     int
	Blocked  []bool
	occupied []bool // Footprints are separate from generated terrain and its checksums.
	Src      string // 来源文件名（日志/校验报错定位）
}

// BlockedAt 越界视为阻挡（边界裁剪由调用方负责）。
func (g *TerrainGrid) BlockedAt(x, y int) bool {
	if g == nil || x < 0 || y < 0 || x >= g.W || y >= g.H {
		return true
	}
	i := y*g.W + x
	return g.Blocked[i] || (g.occupied != nil && g.occupied[i])
}

// Count 阻挡格数。
func (g *TerrainGrid) Count() int {
	if g == nil {
		return 0
	}
	n := 0
	for _, v := range g.Blocked {
		if v {
			n++
		}
	}
	return n
}

// EncodeTerrain 栅格 → RLE 行（仅输出含阻挡的行）。与 ParseTerrain 严格互逆（-check 依赖）。
// 行的首个 run 即该行首格状态（可为阻挡），其后必须交替。
func EncodeTerrain(w, h int, blocked []bool) []string {
	var rows []string
	for y := 0; y < h; y++ {
		line := blocked[y*w : (y+1)*w]
		any := false
		for _, v := range line {
			if v {
				any = true
				break
			}
		}
		if !any {
			continue
		}
		var sb strings.Builder
		fmt.Fprintf(&sb, "%d", y)
		for start := 0; start < w; {
			state := line[start]
			n := 0
			for start+n < w && line[start+n] == state {
				n++
			}
			v := 0
			if state {
				v = 1
			}
			fmt.Fprintf(&sb, " %d:%d", n, v)
			start += n
		}
		rows = append(rows, sb.String())
	}
	return rows
}

// ParseTerrain 解析 <map>.terrain 文本。w/h 由调用方从 maps 表给定（防"表改尺寸忘重生成"）。
func ParseTerrain(key, text string, w, h int) (*TerrainGrid, error) {
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("terrain %s: 非法图幅 %dx%d", key, w, h)
	}
	g := &TerrainGrid{Map: key, W: w, H: h, Blocked: make([]bool, w*h)}
	for ln, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if i := strings.Index(line, "!! hand"); i >= 0 {
			line = strings.TrimSpace(line[:i]) // 行尾人工标记不参与解析（供 -gen 跳过覆盖）
		}
		f := strings.Fields(line)
		if len(f) < 2 {
			return nil, fmt.Errorf("terrain %s 行 %d: 列过少 %q", key, ln+1, line)
		}
		y, err := strconv.Atoi(f[0])
		if err != nil || y < 0 || y >= h {
			return nil, fmt.Errorf("terrain %s 行 %d: y=%q 越界（0..%d）", key, ln+1, f[0], h-1)
		}
		x := 0
		have := false
		prev := false
		for _, r := range f[1:] {
			nv := strings.SplitN(r, ":", 2)
			if len(nv) != 2 {
				return nil, fmt.Errorf("terrain %s 行 %d: run %q 非 n:v", key, ln+1, r)
			}
			nn, e1 := strconv.Atoi(nv[0])
			vv, e2 := strconv.Atoi(nv[1])
			if e1 != nil || e2 != nil || nn <= 0 || (vv != 0 && vv != 1) {
				return nil, fmt.Errorf("terrain %s 行 %d: run %q 非法", key, ln+1, r)
			}
			cur := vv == 1
			if have && cur == prev {
				return nil, fmt.Errorf("terrain %s 行 %d: run %q 状态未交替（%d 重复）", key, ln+1, r, vv)
			}
			if x+nn > w {
				return nil, fmt.Errorf("terrain %s 行 %d: 行宽 %d 超过 w=%d", key, ln+1, x+nn, w)
			}
			for i := 0; i < nn; i++ {
				g.Blocked[y*w+x+i] = cur
			}
			x += nn
			prev = cur
			have = true
		}
		if x != w {
			return nil, fmt.Errorf("terrain %s 行 %d: run 合计 %d ≠ w=%d", key, ln+1, x, w)
		}
	}
	return g, nil
}

func b2i(v bool) int {
	if v {
		return 1
	}
	return 0
}

// HasHandEdits 数据行是否带 !! hand 手工标记（注释行不算，-gen 据此决定是否覆盖）。
func HasHandEdits(text string) bool {
	for _, line := range strings.Split(text, "\n") {
		s := strings.TrimSpace(line)
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		if strings.Contains(s, "!! hand") {
			return true
		}
	}
	return false
}
