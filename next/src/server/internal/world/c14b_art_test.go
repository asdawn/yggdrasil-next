package world

// C1-4b 跨端美术契约：47 只怪 = 47 张专属贴图。
//
// 为什么写成测试而不是"这次切完了就行"：B6-6 的做法是 10 张原皮喂 47 只怪，靠色相偏移
// 和体量档区分——可玩，但截图里冰晶女王和暮施者是同一张皮换了个颜色，不能对外发布。
// 本批把每只怪切成独立 PNG（tools/godot/mkmobs.py），从此加怪必须同时补图，否则这里就红。
// 校验只吃"仓库里的表 + PNG 文件头"，不起 Godot、不解码像素。
//
// 尺寸口径（三方一致，任一方改了另两方要跟着改）：
//
//	mkmobs.py        BASE_H=46 × HD=2 + MOBS 表的 scale → PNG 像素高 = round(46 × scale) × 2
//	entity_view.gd   _draw_sprite(mtex, 46.0 * MOB_SCALE[id], …) → 绘制高（世界口径，跨端常量）
//	本测试            读 PNG 头，断 h ≈ want（贴图=世界高×HD；差多了就是表忘了同步）

import (
	"bytes"
	"fmt"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"reliquia/server/internal/testrepo"
)

var (
	c14bKeysRe  = regexp.MustCompile(`(?s)const MON_KEYS := \{(.*?)\n\}`)
	c14bScaleRe = regexp.MustCompile(`(?s)const MOB_SCALE := \{(.*?)\n\}`)
	c14bPairRe  = regexp.MustCompile(`(?m)^\s*(\d+):\s*"([a-z0-9_]+)"`)
	c14bNumRe   = regexp.MustCompile(`(\d+):\s*([\d.]+)`)
)

const (
	c14bBaseH    = 46.0 // 与 entity_view.gd 的 46.0、mkmobs.py 的 BASE_H 同值
	c14bHd       = 2.0  // C10：mkmobs.py 的 HD 烘焙倍率（PNG 高=round(46×scale)×2，绘制世界高仍是 46×scale）
	c14bMaxTolPx = 0.6  // 允许四舍五入的 ±0.5 半像素之差，再多就是真错
)

// c14bMobArt 是解析出来的客户端怪美术表。
type c14bMobArt struct {
	skins  map[int]string  // monster id → sprite slug（mon_<slug>.png）
	scales map[int]float64 // monster id → 体量档
	dir    string          // sprites 目录
}

// c14bLoadClientArt 解析 entity_view.gd 的 MON_KEYS / MOB_SCALE 两张表。
func c14bLoadClientArt(t *testing.T) *c14bMobArt {
	t.Helper()
	root := testrepo.Client(t)
	src, err := os.ReadFile(filepath.Join(root, "src", "godot", "world", "entity_view.gd"))
	if err != nil {
		t.Fatalf("读 entity_view.gd：%v", err)
	}
	kb := c14bKeysRe.FindSubmatch(src)
	if kb == nil {
		t.Fatal("entity_view.gd 里找不到 const MON_KEYS（改名了？客户端和测试得一起改）")
	}
	sb := c14bScaleRe.FindSubmatch(src)
	if sb == nil {
		t.Fatal("entity_view.gd 里找不到 const MOB_SCALE（C1-4b 起体量表是 const，旧名 var _mob_scale 已作废）")
	}
	a := &c14bMobArt{
		skins:  map[int]string{},
		scales: map[int]float64{},
		dir:    filepath.Join(root, "src", "godot", "assets", "sprites"),
	}
	for _, m := range c14bPairRe.FindAllSubmatch(kb[1], -1) {
		var id int
		fmt.Sscanf(string(m[1]), "%d", &id)
		a.skins[id] = string(m[2])
	}
	for _, m := range c14bNumRe.FindAllSubmatch(sb[1], -1) {
		var id int
		var sc float64
		fmt.Sscanf(string(m[1]), "%d", &id)
		fmt.Sscanf(string(m[2]), "%f", &sc)
		a.scales[id] = sc
	}
	if len(a.skins) == 0 || len(a.scales) == 0 {
		t.Fatalf("表解析为空：MON_KEYS %d 条 / MOB_SCALE %d 条（正则和 GDScript 写法脱节了）",
			len(a.skins), len(a.scales))
	}
	return a
}

// c14bPNGSize 只读文件头，拿到宽高。
func c14bPNGSize(path string) (w, h int, err error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, 0, err
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return 0, 0, err
	}
	return cfg.Width, cfg.Height, nil
}

// TestC14bEveryMobHasOwnArt 是 C1-4b 的收口判据：47/47 有映射、slug 互不重复、
// PNG 真在仓库里，且像素高 = 46 × 体量档 × HD(2)。
func TestC14bEveryMobHasOwnArt(t *testing.T) {
	art := c14bLoadClientArt(t)
	snap := loadRepoSpec(t).Get()

	roster := map[int]bool{}
	for _, mo := range snap.Monsters.Monster {
		roster[mo.ID] = true
	}
	if len(art.skins) != len(roster) {
		t.Errorf("MON_KEYS %d 条，monsters.toml %d 只——一怪一图之后两边必须同增同减", len(art.skins), len(roster))
	}
	referenced := map[string]bool{}
	for _, mo := range snap.Monsters.Monster {
		slug, ok := art.skins[mo.ID]
		if !ok {
			t.Errorf("怪 %d %s（%s Lv%d）没有 MON_KEYS 映射 → 客户端画菱形占位", mo.ID, mo.Key, mo.Map, mo.Level)
			continue
		}
		if referenced[slug] {
			t.Errorf("怪 %d %s 和别人共用 mon_%s.png：C1-4b 之后借皮即失败，去 sheet 切一张专属图", mo.ID, mo.Key, slug)
			continue
		}
		referenced[slug] = true

		w, h, err := c14bPNGSize(filepath.Join(art.dir, "mon_"+slug+".png"))
		if err != nil {
			t.Errorf("怪 %d %s 的贴图不可用：%v", mo.ID, mo.Key, err)
			continue
		}
		sc, ok := art.scales[mo.ID]
		if !ok {
			t.Errorf("怪 %d %s 没进 MOB_SCALE → 客户端按 1.0 画，切图时的目标高度对不上", mo.ID, mo.Key)
			continue
		}
		if want := math.Round(c14bBaseH*sc) * c14bHd; math.Abs(float64(h)-want) > c14bMaxTolPx {
			t.Errorf("mon_%s.png 高 %d，MOB_SCALE %.2f 要求 %.1f：进引擎会被拉伸。改表就重跑 mkmobs.py，改图就同步表",
				slug, h, sc, want)
		}
		// sheet 没切开 / MANUAL 矩形画歪，最先露馅的是宽高比。阈值给到 3 倍：
		// 沙背甲虫这类贴地爬行者本来就有 2:1 的横剪影，整条 sheet 漏切才会到 4:1 以上。
		if w > 3*h {
			t.Errorf("mon_%s.png %dx%d 过扁：像横带不像怪，检查 mkmobs.py 的 MANUAL 矩形", slug, w, h)
		}
	}
	for id := range art.skins {
		if !roster[id] {
			t.Errorf("MON_KEYS 有 id %d，monsters.toml 里没有（映射表过期）", id)
		}
	}
	// 盘上不该有"没人引用的怪图"：改 slug 会留孤儿，白占包体
	pngs, err := filepath.Glob(filepath.Join(art.dir, "mon_*.png"))
	if err != nil {
		t.Fatalf("枚举 sprites 目录：%v", err)
	}
	var orphans []string
	for _, p := range pngs {
		slug := filenameNoExt(p)
		if !referenced[strings.TrimPrefix(slug, "mon_")] {
			orphans = append(orphans, slug)
		}
	}
	if len(orphans) > 0 {
		sort.Strings(orphans)
		t.Errorf("mon_*.png 有 %d 张没被任何怪引用：%v（删掉或把表指回来）", len(orphans), orphans)
	}
}

// TestC14bMobScaleReadsAsSizeOrdering 体量档的可读性下限：
// Boss 要比本图任何普通怪都大一圈，精英要比同图普通怪的中位数大。
// 玩家不看名字就知道"这只得跑 / 这只值得打"，靠的是这个序，不是数值。
func TestC14bMobScaleReadsAsSizeOrdering(t *testing.T) {
	art := c14bLoadClientArt(t)
	snap := loadRepoSpec(t).Get()
	for _, id := range c14bSortedInts(art.scales) {
		sc := art.scales[id]
		if sc < 0.5 || sc > 2.2 {
			t.Errorf("怪 %d 体量档 %.2f 越界（合理区间 0.5~2.2，对应贴图高 %.0f~%.0fpx）",
				id, sc, c14bBaseH*0.5, c14bBaseH*2.2)
		}
	}
	type bucket struct{ normal, elite, boss []float64 }
	maps := map[string]*bucket{}
	for _, mo := range snap.Monsters.Monster {
		sc, ok := art.scales[mo.ID]
		if !ok {
			continue // 缺档在上面的测试里已经报过
		}
		b := maps[mo.Map]
		if b == nil {
			b = &bucket{}
			maps[mo.Map] = b
		}
		switch {
		case mo.Boss:
			b.boss = append(b.boss, sc)
		case mo.Elite:
			b.elite = append(b.elite, sc)
		default:
			b.normal = append(b.normal, sc)
		}
	}
	names := make([]string, 0, len(maps))
	for n := range maps {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		b := maps[name]
		if len(b.normal) == 0 {
			continue
		}
		sort.Float64s(b.normal)
		n := len(b.normal)
		maxNormal := b.normal[n-1]
		median := b.normal[n/2]
		if n%2 == 0 {
			median = (b.normal[n/2-1] + b.normal[n/2]) / 2
		}
		for _, el := range b.elite {
			if el <= median {
				t.Errorf("%s 精英体量 %.2f ≤ 同图普通怪中位 %.2f：精英混在怪堆里认不出来", name, el, median)
			}
		}
		for _, bs := range b.boss {
			if bs <= maxNormal {
				t.Errorf("%s Boss 体量 %.2f ≤ 同图最大普通怪 %.2f：Boss 靠剪影就该压住全场", name, bs, maxNormal)
			}
			if bs < 1.5 {
				t.Errorf("%s Boss 体量 %.2f < 1.5：区域 Boss 画得跟精英一般大", name, bs)
			}
		}
	}
}

func filenameNoExt(p string) string {
	base := filepath.Base(p)
	return base[:len(base)-len(filepath.Ext(base))]
}

func c14bSortedInts(m map[int]float64) []int {
	out := make([]int, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Ints(out)
	return out
}
