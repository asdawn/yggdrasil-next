package dataspec

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Wild sectors are 2x2 W01 cells. Towns and the tower camp keep the old footprint.
const (
	FieldWidth  = 192
	FieldHeight = 128
	EastCamp    = FieldWidth - 9
)

func PublicMapSize(key string) (w, h int, ok bool) {
	switch key {
	case "royalia", "tower", "arcana", "sylvan":
		return 96, 64, true
	case "greenmarch", "shadowmoor":
		return FieldWidth, FieldHeight, true
	case "grassland", "cave", "frostvalley", "elfwood":
		return 3 * FieldWidth, FieldHeight, true
	case "sands":
		return 4 * FieldWidth, FieldHeight, true
	case "wasteland":
		return 5 * FieldWidth, FieldHeight, true
	default:
		return 0, 0, false
	}
}

func Town(key string) bool { return key == "royalia" || key == "sylvan" || key == "arcana" }

// PublicBirth 城用初生点，其余公共图退避到首块西营。
func PublicBirth(key string) (x, y int, ok bool) {
	if _, _, known := PublicMapSize(key); !known {
		return 0, 0, false
	}
	if Town(key) {
		return 48, 28, true
	}
	return 8, 32, true
}

type fieldShape struct {
	u, d, main, branch, room, k int
}

func fieldShapes() map[string]fieldShape {
	return map[string]fieldShape{
		"田": {48, 16, 4, 2, 6, 0},
		"谷": {50, 14, 2, 2, 5, 5},
		"井": {49, 15, 1, 1, 5, 0},
		"岔": {51, 13, 2, 1, 5, -5},
		"坛": {50, 14, 3, 2, 7, 0},
		"岩": {48, 16, 2, 1, 5, 4},
		"林": {50, 14, 3, 1, 6, -4},
		"潮": {50, 14, 2, 2, 5, 0},
		"垒": {51, 13, 2, 2, 6, 5},
	}
}

type fieldSlot struct {
	Key     string
	Display string
	Shape   string
	Gallery bool
}

type fieldMap struct {
	Key   string
	Slots []fieldSlot
}

func fieldMaps() []fieldMap {
	return []fieldMap{
		{Key: "grassland", Slots: []fieldSlot{
			{"grassland.farm", "阿尔戈斯·农田", "田", false},
			{"grassland.ravine", "阿尔戈斯·狼谷", "谷", false},
			{"grassland.quarry", "阿尔戈斯·废矿场", "岩", false},
		}},
		{Key: "cave", Slots: []fieldSlot{
			{"cave.well", "西井", "井", false},
			{"cave.gallery", "克诺索斯·回廊", "岔", true},
			{"cave.horn", "克诺索斯·牛首厅", "坛", false},
		}},
		{Key: "frostvalley", Slots: []fieldSlot{
			{"frostvalley.foot", "帕尔纳索斯·山脚", "田", false},
			{"frostvalley.drift", "帕尔纳索斯·雪原", "岩", false},
			{"frostvalley.grotto", "帕尔纳索斯·冰窟", "坛", false},
		}},
		{Key: "elfwood", Slots: []fieldSlot{
			{"elfwood.post", "阿卡狄亚·哨所外围", "林", false},
			{"elfwood.grove", "阿卡狄亚·古树林", "林", false},
			{"elfwood.blight", "阿卡狄亚·腐化林地", "岔", false},
		}},
		{Key: "sands", Slots: []fieldSlot{
			{"sands.shoal", "亚特兰蒂斯·浅海遗迹", "潮", false},
			{"sands.coral", "亚特兰蒂斯·珊瑚城区", "岔", false},
			{"sands.rift", "亚特兰蒂斯·深海裂谷", "潮", false},
			{"sands.temple", "亚特兰蒂斯·沉没神殿", "坛", false},
		}},
		{Key: "wasteland", Slots: []fieldSlot{
			{"wasteland.camp", "塔尔塔罗斯·外营", "垒", false},
			{"wasteland.lava", "塔尔塔罗斯·熔岩区", "岩", false},
			{"wasteland.prison", "塔尔塔罗斯·地下监牢", "岔", false},
			{"wasteland.citadel", "塔尔塔罗斯·中央要塞", "垒", false},
			{"wasteland.throne", "塔尔塔罗斯·王座厅", "坛", false},
		}},
		{Key: "greenmarch", Slots: []fieldSlot{{"greenmarch.trail", "荆棘林地", "田", false}}},
		{Key: "shadowmoor", Slots: []fieldSlot{{"shadowmoor.trail", "暮影荒原", "田", false}}},
	}
}

// ZoneDisplay 是区域展示名。西井保持专名；塔内十层和王都中心另列。
func ZoneDisplay(key string) (string, bool) {
	switch key {
	case "arcana.center":
		return "奥瑟兰", true
	case "sylvan.center":
		return "艾露森", true
	case "royalia.center":
		return "迈锡尼", true
	case "tower.f01":
		return "德尔斐·断桥", true
	case "tower.f02":
		return "德尔斐·回廊", true
	case "tower.f03":
		return "德尔斐·双卫", true
	case "tower.f04":
		return "德尔斐·镜室", true
	case "tower.f05":
		return "德尔斐·浮阶", true
	case "tower.f06":
		return "德尔斐·石阵", true
	case "tower.f07":
		return "德尔斐·风廊", true
	case "tower.f08":
		return "德尔斐·断援", true
	case "tower.f09":
		return "德尔斐·熔炉", true
	case "tower.f10":
		return "德尔斐·塔心", true
	}
	for _, m := range fieldMaps() {
		for _, s := range m.Slots {
			if s.Key == key {
				return s.Display, true
			}
		}
	}
	return "", false
}

type cellGrid struct {
	w, h    int
	blocked []bool
}

func newGrid(w, h int) *cellGrid {
	g := &cellGrid{w: w, h: h, blocked: make([]bool, w*h)}
	for i := range g.blocked {
		g.blocked[i] = true
	}
	return g
}

func (g *cellGrid) set(x, y int, wall bool) error {
	if x < 0 || y < 0 || x >= g.w || y >= g.h {
		return fmt.Errorf("越界 (%d,%d) 图 %dx%d", x, y, g.w, g.h)
	}
	g.blocked[y*g.w+x] = wall
	return nil
}

func (g *cellGrid) digCheb(cx, cy, r int) error {
	for y := cy - r; y <= cy+r; y++ {
		for x := cx - r; x <= cx+r; x++ {
			if err := g.set(x, y, false); err != nil {
				return err
			}
		}
	}
	return nil
}

func (g *cellGrid) digRect(x0, y0, x1, y1 int) error {
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if err := g.set(x, y, false); err != nil {
				return err
			}
		}
	}
	return nil
}

func (g *cellGrid) sealRect(x0, y0, x1, y1 int) error {
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if err := g.set(x, y, true); err != nil {
				return err
			}
		}
	}
	return nil
}

func (g *cellGrid) digSeg(x0, y0, x1, y1, r int) error {
	if x0 != x1 && y0 != y1 {
		return fmt.Errorf("斜段 (%d,%d)-(%d,%d)", x0, y0, x1, y1)
	}
	dx, dy := 0, 0
	if x1 > x0 {
		dx = 1
	} else if x1 < x0 {
		dx = -1
	}
	if y1 > y0 {
		dy = 1
	} else if y1 < y0 {
		dy = -1
	}
	x, y := x0, y0
	for {
		if err := g.digCheb(x, y, r); err != nil {
			return err
		}
		if x == x1 && y == y1 {
			return nil
		}
		x += dx
		y += dy
	}
}

func (g *cellGrid) digPoly(r int, pts [][2]int) error {
	for i := 1; i < len(pts); i++ {
		if err := g.digSeg(pts[i-1][0], pts[i-1][1], pts[i][0], pts[i][1], r); err != nil {
			return err
		}
	}
	return nil
}

// 王都建筑和人车按 fixtures.txt 的实际占地阻挡，街区之间留路。
func BuildRoyalia() (*cellGrid, error) {
	g := newGrid(96, 64)
	return g, g.digRect(1, 1, 95, 58)
}

func buildSlot(g *cellGrid, ox int, sl fieldSlot) error {
	sh, ok := fieldShapes()[sl.Shape]
	if !ok {
		return fmt.Errorf("未知形码 %s", sl.Shape)
	}
	h := [2]int{ox + 8, 32}
	j := [2]int{ox + 87, 32}
	a := [2]int{ox + 24, 32}
	b := [2]int{ox + 48, 32}
	c := [2]int{ox + 72, 32}
	u := [2]int{ox + 48, sh.u}
	d := [2]int{ox + 48, sh.d}
	if err := g.digCheb(h[0], h[1], 5); err != nil {
		return err
	}
	if err := g.digCheb(j[0], j[1], 5); err != nil {
		return err
	}
	main := [][2]int{
		h, a,
		{ox + 36, 32},
		{ox + 36, 32 + sh.k},
		{ox + 48, 32 + sh.k},
		b, c, j,
	}
	if err := g.digPoly(sh.main, main); err != nil {
		return err
	}
	north := [][2]int{a, {ox + 24, sh.u}, u}
	if sl.Gallery {
		north = append(north, [2]int{ox + 48, 43}, [2]int{ox + 72, 43}, [2]int{ox + 72, sh.u}, c)
	} else {
		north = append(north, [2]int{ox + 72, sh.u}, c)
	}
	if err := g.digPoly(sh.branch, north); err != nil {
		return err
	}
	south := [][2]int{a, {ox + 24, sh.d}, d, {ox + 72, sh.d}, c}
	if err := g.digPoly(sh.branch, south); err != nil {
		return err
	}
	for _, p := range [][2]int{a, b, c, u, d} {
		if err := g.digCheb(p[0], p[1], sh.room); err != nil {
			return err
		}
	}
	if sl.Shape == "井" {
		if err := g.sealRect(ox+33, 30, ox+36, 35); err != nil {
			return err
		}
		if err := g.digRect(ox+33, 31, ox+36, 34); err != nil {
			return err
		}
	}
	if sl.Gallery {
		if err := g.digRect(ox+55, 47, ox+65, 56); err != nil {
			return err
		}
		if err := g.digRect(ox+52, 50, ox+56, 53); err != nil {
			return err
		}
		if err := g.sealRect(ox+54, 50, ox+55, 53); err != nil {
			return err
		}
	}
	return nil
}

// Preserve the old south-west cell, including the well and the gallery door.
// Reflected wings meet along a central road and two north-south passages.
// Only the southern road joins neighbouring sectors.
func buildField(m fieldMap) (*cellGrid, error) {
	w, h, ok := PublicMapSize(m.Key)
	if !ok || w != FieldWidth*len(m.Slots) {
		return nil, fmt.Errorf("%s 图幅与块数不符", m.Key)
	}
	g := newGrid(w, h)
	if m.Key == "grassland" || m.Key == "greenmarch" || m.Key == "shadowmoor" {
		return g, g.digRect(3, 2, w-3, h-2)
	}
	for i, sl := range m.Slots {
		ox := i * FieldWidth
		if sl.Key == "cave.well" {
			if err := g.digRect(ox+3, 2, ox+FieldWidth-3, h-2); err != nil {
				return nil, err
			}
			for _, x := range []int{34, 62, 129, 157} {
				for _, y := range []int{21, 34, 84, 97} {
					if err := g.sealRect(ox+x, y, ox+x+1, y+10); err != nil {
						return nil, err
					}
				}
			}
		} else {
			cell := newGrid(FieldWidth/2, FieldHeight/2)
			if err := buildSlot(cell, 0, sl); err != nil {
				return nil, fmt.Errorf("%s: %w", sl.Key, err)
			}
			for y := 0; y < h; y++ {
				for x := 0; x < FieldWidth; x++ {
					sx, sy := min(x, FieldWidth-1-x), min(y, h-1-y)
					g.blocked[y*w+ox+x] = cell.blocked[sy*cell.w+sx]
				}
			}
			for _, road := range [][4]int{{85, 30, 107, 35}, {85, 93, 107, 98}, {22, 45, 27, 83}, {165, 45, 170, 83}} {
				if err := g.digRect(ox+road[0], road[1], ox+road[2], road[3]); err != nil {
					return nil, err
				}
			}
		}
		if i > 0 {
			if err := g.digRect(ox-4, 30, ox+4, 35); err != nil {
				return nil, err
			}
		}
	}
	return g, nil
}

func buildTowerCamp() (*cellGrid, error) {
	g := newGrid(96, 64)
	if err := g.digRect(3, 19, 93, 46); err != nil {
		return nil, err
	}
	if err := g.digCheb(8, 32, 5); err != nil {
		return nil, err
	}
	if err := g.digCheb(87, 32, 5); err != nil {
		return nil, err
	}
	return g, nil
}

// BuildPublicTerrain 生成除已有王都文件以外的公共地形。王都用 BuildRoyalia。
func BuildPublicTerrain() (map[string]*cellGrid, error) {
	out := map[string]*cellGrid{}
	roy, err := BuildRoyalia()
	if err != nil {
		return nil, err
	}
	out["royalia"] = roy
	for _, key := range []string{"arcana", "sylvan"} {
		g, err := BuildRoyalia()
		if err != nil {
			return nil, err
		}
		out[key] = g
	}
	for _, m := range fieldMaps() {
		g, err := buildField(m)
		if err != nil {
			return nil, err
		}
		out[m.Key] = g
	}
	tw, err := buildTowerCamp()
	if err != nil {
		return nil, err
	}
	out["tower"] = tw
	return out, nil
}

func terrainText(key string, g *cellGrid) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# reliquia terrain v1\n# map=%s w=%d h=%d next W01\n", key, g.w, g.h)
	for _, row := range EncodeTerrain(g.w, g.h, g.blocked) {
		b.WriteString(row)
		b.WriteByte('\n')
	}
	return b.String()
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

// RenderSites 写出安全区与商人。路径是折返点，不出所在安全区。
func RenderSites() string {
	var b strings.Builder
	b.WriteString("# 安全区与商人。迈锡尼的可走格都安全。其余公共图每块有西营和东岗，切比雪夫半径 5。\n")
	b.WriteString("# 商人可以走动，折返点不出所在安全区。塔内十层是私场，不在这里。熔岩区与地下监牢之间的接缝仍是墙。\n")
	writeSafe := func(key, mapKey string, whole bool, cx, cy, r int) {
		fmt.Fprintf(&b, "\n[[safe]]\nkey = %q\nmap = %q\n", key, mapKey)
		if whole {
			b.WriteString("whole = true\n")
			return
		}
		fmt.Fprintf(&b, "cx = %d\ncy = %d\nr = %d\n", cx, cy, r)
	}
	writeMerch := func(key, name, mapKey, safe string, path []int) {
		fmt.Fprintf(&b, "\n[[merchant]]\nkey = %q\nname = %q\nmap = %q\nsafe = %q\nmoves = true\npath = [", key, name, mapKey, safe)
		for i, n := range path {
			if i > 0 {
				b.WriteString(", ")
			}
			fmt.Fprintf(&b, "%d", n)
		}
		b.WriteString("]\n")
	}
	writeSafe("royalia.city", "royalia", true, 0, 0, 0)
	writeMerch("royalia.potion", "迈锡尼药商", "royalia", "royalia.city", []int{56, 30, 58, 30, 58, 28, 56, 28})
	writeMerch("royalia.smith", "迈锡尼铁匠", "royalia", "royalia.city", []int{26, 36, 28, 36, 28, 34, 26, 34})
	writeMerch("royalia.market", "迈锡尼集市", "royalia", "royalia.city", []int{69, 20, 67, 20, 67, 18, 69, 18})
	for _, city := range []struct{ k, n string }{{"sylvan", "精灵"}, {"arcana", "魔法"}} {
		key := city.k
		writeSafe(key+".city", key, true, 0, 0, 0)
		writeMerch(key+".potion", city.n+"药商", key, key+".city", []int{57, 29, 58, 29})
		writeMerch(key+".smith", city.n+"铁匠", key, key+".city", []int{27, 35, 28, 35})
	}
	camp := func(mapKey, zone, display string, slot int) {
		west := zone + ".west"
		east := zone + ".east"
		ox := slot * FieldWidth
		eastX := ox + EastCamp
		if mapKey == "tower" {
			eastX = 87
		}
		writeSafe(west, mapKey, false, ox+8, 32, 5)
		writeMerch(west+".vendor", display+"药商", mapKey, west, []int{ox + 8, 35, ox + 10, 35, ox + 10, 33, ox + 8, 33})
		writeSafe(east, mapKey, false, eastX, 32, 5)
		writeMerch(east+".vendor", display+"行商", mapKey, east, []int{eastX, 34, eastX - 2, 34, eastX - 2, 32, eastX, 32})
	}
	for _, m := range fieldMaps() {
		for i, sl := range m.Slots {
			camp(m.Key, sl.Key, sl.Display, i)
		}
	}
	camp("tower", "tower.camp", "德尔斐营地", 0)
	return b.String()
}

// WritePublicFiles 把公共地形和商人表写进 dataspec_next，并给客户端一份同内容的可读副本。不改王都地形文件。
func WritePublicFiles(root string) error {
	grids, err := BuildPublicTerrain()
	if err != nil {
		return err
	}
	for key, g := range grids {
		if key == "royalia" {
			continue
		}
		path := filepath.Join(root, "terrain", key+".terrain")
		if err := os.WriteFile(path, []byte(terrainText(key, g)), 0o644); err != nil {
			return err
		}
	}
	sites := RenderSites()
	if err := os.WriteFile(filepath.Join(root, "maps", "sites.toml"), []byte(sites), 0o644); err != nil {
		return err
	}
	client := filepath.Join(root, "..", "maps")
	if err := os.MkdirAll(client, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(client, "sites.txt"), []byte(sites), 0o644); err != nil {
		return err
	}
	for key := range grids {
		var raw []byte
		if key == "royalia" {
			raw, err = os.ReadFile(filepath.Join(root, "terrain", "royalia.terrain"))
		} else {
			raw, err = os.ReadFile(filepath.Join(root, "terrain", key+".terrain"))
		}
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(client, key+".txt"), raw, 0o644); err != nil {
			return err
		}
	}
	return nil
}
