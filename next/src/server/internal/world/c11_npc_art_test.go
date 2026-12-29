// c11_npc_art_test.go — C11 装备美工批（NPC 段）跨端门：NPC **表、键、图**三位一体。
//
// 为什么要有这道门：NPC 从 P1 起一直是 entity_view.gd 里的一块纯色矩形（_npc_colors），
// 客户端"能跑"、服务端"没错"，但玩家一眼看穿商店是个蓝方块。C11 换成真立绘之后，
// 风险从"难看"变成"静默退回难看"：npcs.toml 加了新职能、NPC_KEYS 忘了补一行，
// 或者图没跑 mknpc.py / 没 --import——三种情况在运行时都只是"这块又是色块"，
// 不报错、不崩溃、截图批也不红。和 C1-4c/C1-4d 同理，只能靠断言挡。
//
// 断言面：
//  1. npcs.toml 里出现过的每个 model 都必须在 entity_view.gd 的 NPC_KEYS 有键（反之亦然，
//     防孤儿：NPC_KEYS 写了 3105 这种传送口光环就是拼错）；
//  2. 每个键对应的 godot/assets/sprites/npc_<key>.png 必须在盘、是合法 PNG；
//  3. 尺寸口径：高 = NPC_DRAW_H × HD（HD=2 是 C10 多端分层的烘焙倍率），宽不得离谱；
//  4. 内容阈值：剪影覆盖率、脚底一行有墨（锚点没漂）、颜色数足够（不是纯色占位块）。
package world

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"reliquia/server/internal/testrepo"
)

const (
	c11NpcHD    = 2    // 贴图烘焙倍率，与 tools/godot/mknpc.py 的 HD 同一个数
	c11NpcCover = 0.15 // 紧裁立绘的最低剪影覆盖率（色块占位是 1.0，但宽度会被 3 号断言卡死）
	c11NpcHues  = 24   // 最低不同色数：程序化/AI 立绘远超它，纯色矩形只有 1
)

func TestC11NpcSpritesCoverModels(t *testing.T) {
	root := testrepo.Client(t)
	gd, err := os.ReadFile(filepath.Join(root, "src", "godot", "world", "entity_view.gd"))
	if err != nil {
		t.Fatalf("读 entity_view.gd：%v", err)
	}
	src := string(gd)

	// 1) 解析 NPC_KEYS（表写法由本文件钉死，改写法=改契约，同步改这里）
	keys := map[int]string{}
	if m := regexp.MustCompile(`(?s)const NPC_KEYS := \{(.*?)\}`).FindStringSubmatch(src); m != nil {
		for _, p := range regexp.MustCompile(`(\d+)\s*:\s*"([a-z_]+)"`).FindAllStringSubmatch(m[1], -1) {
			var id int
			fmt.Sscanf(p[1], "%d", &id)
			keys[id] = p[2]
		}
	}
	if len(keys) == 0 {
		t.Fatalf("NPC_KEYS 解析出 0 条（表写法变了？）")
	}
	drawH := 0.0
	if m := regexp.MustCompile(`const NPC_DRAW_H := ([0-9.]+)`).FindStringSubmatch(src); m != nil {
		fmt.Sscanf(m[1], "%f", &drawH)
	}
	if drawH <= 0 {
		t.Fatalf("没解析到 NPC_DRAW_H（绘制高口径丢了）")
	}
	wantH := int(drawH) * c11NpcHD

	// 2) dataspec 权威：npcs.toml 里布点用到的 model 全集
	snap := loadRepoSpec(t).Get()
	inSpec := map[int]bool{}
	for _, n := range snap.Npcs.Npc {
		if n.Model > 0 {
			inSpec[n.Model] = true
		}
	}
	var missing []string
	for m := range inSpec {
		if _, ok := keys[m]; !ok {
			missing = append(missing, fmt.Sprintf("%d", m))
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("npcs.toml 有 model 无立绘键：%s（补 NPC_KEYS + 母版 + 跑 tools/godot/mknpc.py）", strings.Join(missing, ", "))
	}
	var orphan []string
	for m, k := range keys {
		if !inSpec[m] {
			orphan = append(orphan, fmt.Sprintf("%d(%s)", m, k))
		}
	}
	sort.Strings(orphan)
	if len(orphan) > 0 {
		t.Errorf("NPC_KEYS 有 dataspec 里没布点的 model（孤儿/拼错，3105 是传送口光环不是 NPC）：%s", strings.Join(orphan, ", "))
	}

	// 3+4) 图必须在盘、口径对、内容不是占位
	dir := filepath.Join(root, "src", "godot", "assets", "sprites")
	for _, m := range c11SortedModels(keys) {
		name := "npc_" + keys[m]
		f, e := os.Open(filepath.Join(dir, name+".png"))
		if e != nil {
			t.Errorf("%s.png 不在盘（跑 tools/godot/mknpc.py 并 --import）：%v", name, e)
			continue
		}
		img, e := png.Decode(f)
		f.Close()
		if e != nil {
			t.Errorf("%s.png 不是合法 PNG：%v", name, e)
			continue
		}
		w, h := img.Bounds().Dx(), img.Bounds().Dy()
		if h != wantH {
			t.Errorf("%s.png 高 %d，应为 NPC_DRAW_H %v × HD %d = %d（绘制口径漂了）", name, h, drawH, c11NpcHD, wantH)
		}
		if w < wantH/4 || w > wantH*2 {
			t.Errorf("%s.png 宽 %d 离谱（高 %d）：抠图吃进了背景或水印", name, w, h)
		}
		opaque, foot, hues := c11NpcInk(img)
		if cover := float64(opaque) / float64(w*h); cover < c11NpcCover {
			t.Errorf("%s.png 剪影覆盖率 %.1f%% < %.1f%%（空层/占位）", name, cover*100, c11NpcCover*100)
		}
		if foot == 0 {
			t.Errorf("%s.png 脚底一行没像素（锚点漂了，NPC 会悬空）", name)
		}
		if hues < c11NpcHues {
			t.Errorf("%s.png 只有 %d 种颜色（<%d，这是色块不是立绘）", name, hues, c11NpcHues)
		}
	}
}

// c11NpcInk 统计不透明像素数、最底行不透明像素数、不同颜色数（alpha>127 才算墨）。
func c11NpcInk(img image.Image) (opaque, foot, hues int) {
	b := img.Bounds()
	seen := map[color.RGBA]bool{}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, a := img.At(x, y).RGBA()
			if a>>8 < 128 {
				continue
			}
			opaque++
			seen[color.RGBA{uint8(r >> 8), uint8(g >> 8), uint8(bl >> 8), 255}] = true
			if y == b.Max.Y-1 {
				foot++
			}
		}
	}
	return opaque, foot, len(seen)
}

func c11SortedModels(m map[int]string) []int {
	out := make([]int, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Ints(out)
	return out
}
