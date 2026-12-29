// Command terraingen — P5 逐格地形（可走性权威数据）的生成与校验工具。
//
// 格式与解析唯一实现＝server/internal/dataspec/terrain.go（三端同源纪律），本工具只做编排：
//
//	# reliquia terrain v1
//	# map=royalia w=256 h=256
//	# 每行：y run...  run = 连续格数:状态（0 可走 / 1 阻挡），状态从 0 交替；未列出的 y 行 = 全可走
//
// 纪律：terrain 是**我们原创摆位的逐格数据**（数值/03 号分区 + structures.toml 的 58 块建筑），
//
//	不是 0.97k TerrainNN.att 的转换产物——同语义（逐格阻挡），不照抄原版。
//
// 用法（在 server/cmd/terraingen 目录）：
//
//	go run . -gen              # 由 structures.toml 生成 ../../../dataspec/terrain/<map>.terrain
//	go run . -check            # 报告 terrain/ 与结构矩形的漂移（门洞/精修属逐格层的正当能力）
//	go run . -dump grassland   # 打印出生点周边 ASCII 概览（摆位肉眼复核）
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/repo"
)

func main() {
	ds := flag.String("dataspec", filepath.Join(repo.Root(), "settings", "dataspec"), "dataspec 目录")
	gen := flag.Bool("gen", false, "由 structures.toml 生成 terrain/*.terrain")
	check := flag.Bool("check", false, "校验 terrain/ 与结构矩形一致")
	dump := flag.String("dump", "", "打印某图阻挡概览")
	force := flag.Bool("f", false, "-gen 时覆盖带 !! hand 标记的文件")
	flag.Parse()

	var store dataspec.Store
	if err := store.Load(*ds); err != nil {
		fail("%v", err)
	}
	snap := store.Get()

	switch {
	case *dump != "":
		dumpMap(snap, *dump)
	case *gen:
		n, err := generate(snap, *ds, !*force)
		if err != nil {
			fail("%v", err)
		}
		fmt.Printf("terraingen: 生成 %d 图 → %s\n", n, filepath.Join(*ds, dataspec.TerrainDirName))
	case *check:
		if err := compare(snap, *ds); err != nil {
			fail("%v", err)
		}
		fmt.Println("terraingen: terrain 与 structures 一致")
	default:
		flag.Usage()
		os.Exit(2)
	}
}

func fail(f string, a ...any) {
	fmt.Fprintf(os.Stderr, "terraingen: "+f+"\n", a...)
	os.Exit(1)
}

func mapsWithStructures(snap *dataspec.Snapshot) []dataspec.Map {
	var out []dataspec.Map
	for _, m := range snap.Maps.Map {
		if len(snap.StructuresFor(m.Key)) > 0 {
			out = append(out, m)
		}
	}
	return out
}

// raster 与 world.NewTerrain 同定义：覆盖格集合 = [x,x+w) × [y,y+h)（左下闭、右上开）。
func raster(w, h int, sts []dataspec.Structure) []bool {
	b := make([]bool, w*h)
	for i := range sts {
		s := &sts[i]
		if !s.Block {
			continue
		}
		for x := s.X; x < s.X+s.W; x++ {
			if x < 0 || x >= w {
				continue
			}
			for y := s.Y; y < s.Y+s.H; y++ {
				if y < 0 || y >= h {
					continue
				}
				b[y*w+x] = true
			}
		}
	}
	return b
}

func generate(snap *dataspec.Snapshot, ds string, keepHand bool) (int, error) {
	dir := filepath.Join(ds, dataspec.TerrainDirName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, err
	}
	n := 0
	for _, m := range mapsWithStructures(snap) {
		p := filepath.Join(dir, m.Key+".terrain")
		if keepHand {
			if old, err := os.ReadFile(p); err == nil && dataspec.HasHandEdits(string(old)) {
				fmt.Printf("  %s: 含 !! hand 手工行，跳过（-f 覆盖）\n", m.Key)
				continue
			}
		}
		blocked := raster(m.W, m.H, snap.StructuresFor(m.Key))
		rows := dataspec.EncodeTerrain(m.W, m.H, blocked)
		var sb strings.Builder
		sb.WriteString(dataspec.TerrainMagic)
		sb.WriteByte('\n')
		fmt.Fprintf(&sb, "# map=%s w=%d h=%d\n", m.Key, m.W, m.H)
		sb.WriteString("# server/cmd/terraingen -gen 生成；手工精修的行尾加 \"!! hand\" 可免被覆盖\n")
		for _, r := range rows {
			sb.WriteString(r)
			sb.WriteByte('\n')
		}
		if err := os.WriteFile(p, []byte(sb.String()), 0o644); err != nil {
			return n, err
		}
		fmt.Printf("  %s: %d 行有阻挡 / %d 格 (%.2f%%)\n", m.Key, len(rows), countTrue(blocked),
			100*float64(countTrue(blocked))/float64(m.W*m.H))
		n++
	}
	return n, nil
}

func compare(snap *dataspec.Snapshot, ds string) error {
	for _, m := range mapsWithStructures(snap) {
		p := filepath.Join(ds, dataspec.TerrainDirName, m.Key+".terrain")
		b, err := os.ReadFile(p)
		if err != nil {
			return fmt.Errorf("%s: %w（先跑 -gen）", m.Key, err)
		}
		got, err := dataspec.ParseTerrain(m.Key, string(b), m.W, m.H)
		if err != nil {
			return err
		}
		want := raster(m.W, m.H, snap.StructuresFor(m.Key))
		var extra, gated int
		var sample []string
		for i := range want {
			if got.Blocked[i] && !want[i] {
				extra++
			}
			if want[i] && !got.Blocked[i] {
				gated++
				if len(sample) < 4 {
					sample = append(sample, fmt.Sprintf("(%d,%d)", i%m.W, i/m.W))
				}
			}
		}
		if extra > 0 || gated > 0 {
			fmt.Printf("  %s: 漂移！矩形外精修 +%d 格，门洞放行 -%d 格 例 %s\n",
				m.Key, extra, gated, strings.Join(sample, " "))
			continue // 漂移是逐格层的正当能力，-check 只报告不失败
		}
		fmt.Printf("  %s: 一致（%d 阻挡格）\n", m.Key, got.Count())
	}
	return nil
}

func countTrue(b []bool) int {
	n := 0
	for _, v := range b {
		if v {
			n++
		}
	}
	return n
}

// dumpMap 出生点周边 64×40 概览（# = 阻挡，@ = 出生点）——摆位肉眼复核。
func dumpMap(snap *dataspec.Snapshot, key string) {
	mp := snap.MapByKey(key)
	if mp == nil {
		fail("no map %s", key)
	}
	sts := snap.StructuresFor(key)
	if g := snap.TerrainFor(key); g != nil {
		for y := mp.BirthY + 19; y >= mp.BirthY-20; y-- {
			var sb strings.Builder
			for x := mp.BirthX - 32; x < mp.BirthX+32; x++ {
				switch {
				case x == mp.BirthX && y == mp.BirthY:
					sb.WriteByte('@')
				case x < 0 || y < 0 || x >= mp.W || y >= mp.H:
					sb.WriteByte(' ')
				case g.BlockedAt(x, y):
					sb.WriteByte('#')
				default:
					sb.WriteByte('.')
				}
			}
			fmt.Printf("%3d %s\n", y, sb.String())
		}
		fmt.Printf("%s: terrain 阻挡 %d/%d 格\n", key, g.Count(), mp.W*mp.H)
		return
	}
	b := raster(mp.W, mp.H, sts)
	fmt.Printf("%s: 无 terrain 文件，按矩形推算阻挡 %d 格\n", key, countTrue(b))
}
