// c14c_art_test.go — C1-4c 跨端门：外观表里的每个建筑键都必须有**非占位**贴图。
package world

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reliquia/server/internal/testrepo"
)

// 为什么要有这道门（而不是"跑起来看一眼"）：
//
//	godot/world/map_view.gd::Building.setup 的兜底是 `ResourceLoader.exists(path)` 为假时
//	退回 GDScript 纯色块。也就是说**少一张图不会报错、不会崩**，只会让那座建筑变回一块
//	灰砖——正是"上线版最不该带出去"的静默降级。缺图只能靠断言挡。
//
// 契约（与《客户端详细设计》§1.3 资产 registry 同构：路径由 id 拼，代码里不写死文件名）：
//
//	路径 = godot/assets/buildings/<key>.png
//	宽   = w*32（水平铺满占地，不外扩——外扩会被画布裁平，生成器 tools/godot/mkbuild.py 已踩）
//	高   >= h*32（俯视占地 + 南缘挤出；客户端按**自然尺寸**贴在占地南缘）
//	剪影 = 不透明像素 >= 12%（挡"生成了但基本是空的"这类假通过）
//
// 反向：目录里不允许出现表里没有的键（换图/改名残留的孤儿文件会让首发体积只增不减）。
// PNG 只解码 alpha 通道，147 张合计约 26MB 像素，本地跑 <1s。

const (
	c14cTile     = 32
	c14cMinCover = 0.12
)

func TestC14cBuildingTexturesCoverStructures(t *testing.T) {
	snap := loadRepoSpec(t).Get()
	if snap.Structures == nil || len(snap.Structures.Structure) == 0 {
		t.Fatal("structures.toml 没解析出任何行")
	}
	dir := filepath.Join(testrepo.Client(t), "src", "godot", "assets", "buildings")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("建筑贴图目录缺失（C1-4c 未完成）：%v", err)
	}
	have := map[string]bool{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".png") {
			continue
		}
		have[strings.TrimSuffix(e.Name(), ".png")] = true
	}

	seen := map[string]bool{}
	for _, s := range snap.Structures.Structure {
		if s.Key == "" {
			t.Errorf("structure id=%d map=%s 没有 key（外观层无法寻址）", s.ID, s.Map)
			continue
		}
		if seen[s.Key] {
			continue // 同键多处摆位是允许的（复用贴图）
		}
		seen[s.Key] = true
		path := filepath.Join(dir, s.Key+".png")
		if !have[s.Key] {
			t.Errorf("缺建筑贴图 %s.png（kind=%s，客户端会静默退灰块）", s.Key, s.Kind)
			continue
		}
		f, err := os.Open(path)
		if err != nil {
			t.Errorf("%s.png 打开：%v", s.Key, err)
			continue
		}
		img, err := png.Decode(f)
		f.Close()
		if err != nil {
			t.Errorf("%s.png 不是合法 PNG：%v", s.Key, err)
			continue
		}
		w, h := img.Bounds().Dx(), img.Bounds().Dy()
		// 有机件（树冠/乱石/晶簇）允许向**东**溢出至多 16px：贴图按占地西缘锚定，
		// 树冠压在可行走的邻格上比把树挤成 32px 一粒更耐看。硬体件（墙/房/塔）必须齐宽。
		pad := 0
		switch s.Kind {
		case "tree", "rock", "crystal":
			pad = 16
		}
		if want := s.W * c14cTile; w < want || w > want+pad {
			t.Errorf("%s.png 宽=%d，应为 %d..%d（kind=%s，贴图按占地西缘锚定）", s.Key, w, want, want+pad, s.Kind)
		}
		if want := s.H * c14cTile; h < want {
			t.Errorf("%s.png 高=%d，应 >= h*32=%d（俯视占地 + 南缘挤出）", s.Key, h, want)
		}
		if st, err := os.Stat(path); err != nil {
			t.Errorf("%s.png stat：%v", s.Key, err)
		} else if st.Size() < 300 {
			t.Errorf("%s.png 仅 %d 字节，疑似空图/占位", s.Key, st.Size())
		}
		opaque := 0
		total := 0
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				total++
				if _, _, _, a := img.At(x, y).RGBA(); a > 200*257 {
					opaque++
				}
			}
		}
		if cover := float64(opaque) / float64(total); cover < c14cMinCover {
			t.Errorf("%s.png 剪影覆盖率 %.1f%% < %.0f%%（占位/空图）", s.Key, cover*100, c14cMinCover*100)
		}
	}
	if len(seen) < 100 {
		t.Fatalf("structures.toml 只解析出 %d 个键，疑似表被截断", len(seen))
	}

	// 反向孤儿：目录里不该有表已删键的残留
	for k := range have {
		if !seen[k] {
			t.Errorf("孤儿贴图 %s.png：structures.toml 里没有这个 key（换图/改名后请一并删除）", k)
		}
	}
}
