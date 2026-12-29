// c14d_art_test.go — C1-4d 跨端门：三职业 T1/T3 纸娃娃**表、图、锚点**三位一体。
//
// 为什么要有这道门：纸娃娃的命中裁决在客户端 `entity_view.gd`（item id → 套件目录），
// 图在 `godot/assets/pd/`，id 的权威在 `dataspec/items.toml`——三处任何一处改了另外两处
// 没跟上，游戏里的表现都是**静默降级**（缺层=跳过该层、错 id=整套退回占位色块）。
// 和 C1-4c 同理：这类"不报错的难看"只能靠断言挡。
//
// 断言面：
//  1. entity_view.gd 的 PD_CLASS_NAMES × PD_WEAPONS × PD_TIER_SHARED 拼出 6 个套件目录；
//  2. 每个套件目录：body/armor/helm/glow_front 四层必须在盘（weapon/wings_back 允许缺——
//     法师母版无武器件、翅膀只有战士形态，缺了客户端本来就会跳过）；
//  3. 每层 PNG：96×128 定画布、非占位（字节数+剪影覆盖率双阈值）、body/armor 必须有像素
//     踩到脚基线（y≥120）——锚点漂了六套之间就会"忽长忽短"；
//  4. 表里的 12 个武器 id 与 5×2 个共用件 id 必须真在 items.toml（键名后缀 _t1/_t3 对档）；
//  5. 反向：assets/pd/ 下不允许出现表里没有的孤儿目录。
package world

import (
	"fmt"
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
	c14dCanvasW = 96
	c14dCanvasH = 128
	c14dFootY   = 120 // 脚基线容差下界（切片锚 y=126，留 6px 抗边缘羽化）
)

// 各层最低剪影覆盖率：整图套(armor/body)最高，光晕是描边所以最低。
var c14dCover = map[string]float64{
	"body": 0.06, "armor": 0.06, "helm": 0.015, "weapon": 0.01,
	"wings_back": 0.03, "glow_front": 0.008,
}

func TestC14dPaperdollSetsCoverClasses(t *testing.T) {
	gd, err := os.ReadFile(filepath.Join(testrepo.Client(t), "src", "godot", "world", "entity_view.gd"))
	if err != nil {
		t.Fatalf("读 entity_view.gd：%v", err)
	}
	src := string(gd)

	// 1) 解析三张 const 表（格式由本文件钉死，改写法=改契约，必须同步改这里）
	classes := map[int]string{}
	if m := regexp.MustCompile(`(?s)const PD_CLASS_NAMES := \{(.*?)\}`).FindStringSubmatch(src); m != nil {
		for _, p := range regexp.MustCompile(`(\d+)\s*:\s*"([a-z_]+)"`).FindAllStringSubmatch(m[1], -1) {
			var id int
			fmt.Sscanf(p[1], "%d", &id)
			classes[id] = p[2]
		}
	}
	if len(classes) != 3 {
		t.Fatalf("PD_CLASS_NAMES 解析出 %d 个职业，应为 3（表写法变了？）", len(classes))
	}
	weapons := map[int]int{} // C11：PD_WPN_KEYS item id → 叠层名（武器不再按职业整套判定）
	wpnNames := map[string]bool{}
	if m := regexp.MustCompile(`(?s)const PD_WPN_KEYS := \{(.*?)\n\}`).FindStringSubmatch(src); m != nil {
		for _, pm := range regexp.MustCompile(`(\d+)\s*:\s*"([a-z0-9_]+)"`).FindAllStringSubmatch(m[1], -1) {
			var id int
			fmt.Sscanf(pm[1], "%d", &id)
			weapons[id] = 1
			wpnNames[pm[2]] = true
		}
	}
	if len(weapons) != 12 {
		t.Fatalf("PD_WPN_KEYS 解析出 %d 件，应为 12（三职业×四档；表写法变了？）", len(weapons))
	}
	wings := map[int]string{}
	if m := regexp.MustCompile(`(?s)const PD_WING_KEYS := \{(.*?)\}`).FindStringSubmatch(src); m != nil {
		for _, pm := range regexp.MustCompile(`(\d+)\s*:\s*"([a-z0-9_]+)"`).FindAllStringSubmatch(m[1], -1) {
			var id int
			fmt.Sscanf(pm[1], "%d", &id)
			wings[id] = pm[2]
		}
	}
	if len(wings) != 3 {
		t.Fatalf("PD_WING_KEYS 解析出 %d 件，应为 3（8101-8103）", len(wings))
	}
	shared := map[int][]int{}
	if m := regexp.MustCompile(`(?s)const PD_TIER_SHARED := \{(.*?)\n\}`).FindStringSubmatch(src); m != nil {
		for _, tm := range regexp.MustCompile(`(\d+)\s*:\s*\[([0-9,\s]+)\]`).FindAllStringSubmatch(m[1], -1) {
			var tier int
			fmt.Sscanf(tm[1], "%d", &tier)
			for _, n := range strings.Split(tm[2], ",") {
				n = strings.TrimSpace(n)
				if n == "" {
					continue
				}
				var id int
				fmt.Sscanf(n, "%d", &id)
				shared[tier] = append(shared[tier], id)
			}
		}
	}
	for tier := range shared {
		if len(shared[tier]) != 5 {
			t.Errorf("PD_TIER_SHARED[%d] 有 %d 件，应为 5（盔甲裤手套靴）", tier, len(shared[tier]))
		}
	}

	// 2)+3) 套件目录与层（C11：目录由 职业×PD_TIER_SHARED 档位拼，武器独立成叠层文件）
	dir := filepath.Join(testrepo.Client(t), "src", "godot", "assets", "pd")
	need := map[string]bool{}
	for _, name := range classes {
		for tier := range shared {
			need[name+"_t"+fmt.Sprint(tier)] = true
		}
	}
	if len(need) != 6 {
		t.Fatalf("拼出 %d 个套件目录，应为 6", len(need))
	}
	layers := []string{"body", "armor", "helm", "glow_front", "weapon", "wings_back"}
	for set := range need {
		for _, nm := range layers {
			path := filepath.Join(dir, set, nm+".png")
			f, err := os.Open(path)
			if err != nil {
				if nm == "weapon" || nm == "wings_back" {
					continue // 允许缺：母版没有该职业该件的正视素材（见 mkpd.py 头注）
				}
				t.Errorf("%s/%s.png 不在盘（跑 tools/godot/mkpd.py）", set, nm)
				continue
			}
			img, err := png.Decode(f)
			f.Close()
			if err != nil {
				t.Errorf("%s/%s.png 不是合法 PNG：%v", set, nm, err)
				continue
			}
			w, h := img.Bounds().Dx(), img.Bounds().Dy()
			if w != c14dCanvasW || h != c14dCanvasH {
				t.Errorf("%s/%s.png 画布 %d×%d，应为 96×128（14 号 §3 统一画布）", set, nm, w, h)
				continue
			}
			if st, err := os.Stat(path); err == nil && st.Size() < 300 {
				t.Errorf("%s/%s.png 仅 %d 字节，疑似占位", set, nm, st.Size())
			}
			// 光晕是半透明描边层（生成上限 alpha≈190），"不透明"口径对它放宽到 90/255；
			// 其余层维持 200/255 的硬剪影口径。
			cut := uint32(200)
			if nm == "glow_front" {
				cut = 90
			}
			opaque, foot := 0, 0
			for y := 0; y < h; y++ {
				for x := 0; x < w; x++ {
					if _, _, _, a := img.At(x, y).RGBA(); a > cut*257 {
						opaque++
						if y >= c14dFootY {
							foot++
						}
					}
				}
			}
			if cover := float64(opaque) / float64(w*h); cover < c14dCover[nm] {
				t.Errorf("%s/%s.png 剪影覆盖率 %.1f%% < %.1f%%（占位/空层）", set, nm, cover*100, c14dCover[nm]*100)
			}
			if (nm == "body" || nm == "armor") && foot == 0 {
				t.Errorf("%s/%s.png 没有像素踩到脚基线（锚点漂了，六套之间会忽长忽短）", set, nm)
			}
		}
	}

	// 4) 表里的 id 必须真在 dataspec，且键名后缀对档；C11 叠层文件必须在盘、画布统一
	snap := loadRepoSpec(t).Get()
	byID := map[int]string{}
	for _, it := range snap.Items.Item {
		byID[it.ID] = it.Key
	}
	c14dOverlay := func(name string) {
		path := filepath.Join(dir, name+".png")
		f, e := os.Open(path)
		if e != nil {
			t.Errorf("%s.png 不在盘（跑 tools/godot/mkgear.py）", name)
			return
		}
		pngImg, e := png.Decode(f)
		f.Close()
		if e != nil {
			t.Errorf("%s.png 不是合法 PNG：%v", name, e)
			return
		}
		if pngImg.Bounds().Dx() != c14dCanvasW || pngImg.Bounds().Dy() != c14dCanvasH {
			t.Errorf("%s.png 画布 %d×%d，应为 96×128", name, pngImg.Bounds().Dx(), pngImg.Bounds().Dy())
		}
	}
	for id := range weapons {
		key, ok := byID[id]
		if !ok {
			t.Errorf("PD_WPN_KEYS 的 %d 不在 items.toml", id)
			continue
		}
		if !regexp.MustCompile(`_t[1-4]$`).MatchString(key) {
			t.Errorf("PD_WPN_KEYS[%d] 指到 %s（键名应带 _tN 档位后缀）", id, key)
		}
	}
	for _, nm := range []string{"wpn_war_sword_t1", "wpn_war_sword_t2", "wpn_war_sword_t3", "wpn_war_sword_t4",
		"wpn_mage_staff_t1", "wpn_mage_staff_t2", "wpn_mage_staff_t3", "wpn_mage_staff_t4",
		"wpn_arch_bow_t1", "wpn_arch_bow_t2", "wpn_arch_bow_t3", "wpn_arch_bow_t4"} {
		if !wpnNames[nm] {
			t.Errorf("PD_WPN_KEYS 缺叠层 %s（表与文件脱钩）", nm)
		}
		c14dOverlay(nm)
	}
	for id, nm := range wings {
		key, ok := byID[id]
		if !ok {
			t.Errorf("PD_WING_KEYS 的 %d 不在 items.toml", id)
			continue
		}
		if !strings.HasPrefix(key, "wing_") {
			t.Errorf("PD_WING_KEYS[%d] 指到 %s（应为 wing_* 键）", id, key)
		}
		c14dOverlay(nm)
	}
	for tier, ids := range shared {
		for _, id := range ids {
			key, ok := byID[id]
			if !ok {
				t.Errorf("PD_TIER_SHARED[%d] 的 %d 不在 items.toml", tier, id)
				continue
			}
			if !strings.HasSuffix(key, fmt.Sprintf("_t%d", tier)) {
				t.Errorf("PD_TIER_SHARED[%d] 指到 %s（档位不符）", tier, key)
			}
		}
	}

	// 5) 反向孤儿目录
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("读 %s：%v", dir, err)
	}
	var orphans []string
	for _, e := range entries {
		if e.IsDir() && !need[e.Name()] {
			orphans = append(orphans, e.Name())
		}
	}
	if len(orphans) > 0 {
		sort.Strings(orphans)
		t.Errorf("孤儿套件目录（表里没有）：%s", strings.Join(orphans, ", "))
	}
}
