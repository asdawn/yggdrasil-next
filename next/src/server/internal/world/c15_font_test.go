package world

// P6 C1-5 跨端字库闸门：中文字体必须自带，且自带的那份必须真的覆盖仓库里所有文案。
//
// 为什么写成测试而不是"这次配好了就行"：客户端此前一个字体文件都没带，屏幕上能出中文
// 纯粹是 Godot 在 Windows 上回落系统字体。这种"在我机器上好好的"缺陷，只有换台机器才暴露，
// 而换机器不是 CI——所以把两件事钉在这里：
//
//	① 资源在位：godot/assets/fonts/reliquia_ui.otf（子集）+ ui_theme.tres + OFL 许可 +
//	   .otf.import（导出包要带 sidecar）+ project.godot 引了那个 Theme。
//	② 覆盖成立：扫 godot/**/*.gd *.tscn *.tres、dataspec/*.toml、scripts/*.lua 里的
//	   每一个非 ASCII 码点，都要在字体 cmap 里查得到。缺一个就是玩家屏幕上的一块豆腐。
//
// ②的口径与 tools/godot/mkfont.py 有意**不对称**：脚本按"整份文件文本"造子集（连注释都收，
// 偏大），本测试按"整份文件文本"复查（同一批文件）。两边都宽，宁可字库多几百个字形，
// 也不能漏一个玩家看得见的字。**改了中文文案没重跑 mkfont.py，这里就红。**
//
// cmap 解析只读表头与映射段，不渲染、不依赖 fontTools，也不要求 Godot 在跑。

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"unicode"

	"reliquia/server/internal/repo"
	"reliquia/server/internal/testrepo"
)

const (
	c15FontPath   = "src/godot/assets/fonts/reliquia_ui.otf"
	c15ThemePath  = "src/godot/assets/fonts/ui_theme.tres"
	c15OflPath    = "src/godot/assets/fonts/OFL-NotoSansCJK.txt"
	c15ImportPath = "src/godot/assets/fonts/reliquia_ui.otf.import"
	c15ProjPath   = "src/godot/project.godot"
)

// c15FontMaxKB：子集应在几百 KB。超过这个数说明有人把 16MB 整包 Noto 直接塞进来了——
// 那会成倍撑大客户端下载，是要被打回去重新切子集的。
const c15FontMaxKB = 4096

// c15Scan 与 mkfont.py 的 SCAN 表同源（改了这边要改那边）。
var c15Scan = map[string][]string{
	"src/godot":         {".gd", ".tscn", ".tres", ".cfg"},
	"settings/dataspec": {".toml"},
	"src/scripts":       {".lua"},
}

// TestC15BundledFontCoversRepoStrings 是 C1-5 的判据本体。
func TestC15BundledFontCoversRepoStrings(t *testing.T) {
	root := testrepo.Client(t)
	raw := c15Read(t, filepath.Join(root, c15FontPath))
	if len(raw)/1024 > c15FontMaxKB {
		t.Fatalf("%s %d KB，超过子集上限 %d KB：整包 Noto 不许入库，跑 tools/godot/mkfont.py 重切",
			c15FontPath, len(raw)/1024, c15FontMaxKB)
	}
	if len(raw) < 40*1024 {
		t.Fatalf("%s 只有 %d B，不像一份真字库（子集切坏了？）", c15FontPath, len(raw))
	}
	cmap, err := c15ParseCmap(raw)
	if err != nil {
		t.Fatalf("解析 %s 的 cmap：%v", c15FontPath, err)
	}
	if len(cmap) < 800 {
		t.Fatalf("%s cmap 只有 %d 码点，覆盖不了游戏文案（正常约 1500+）", c15FontPath, len(cmap))
	}

	want := c15RepoCodepoints(t, root)
	var missing []rune
	for r := range want {
		if !cmap[r] {
			missing = append(missing, r)
		}
	}
	if len(missing) > 0 {
		sort.Slice(missing, func(i, j int) bool { return missing[i] < missing[j] })
		preview := missing
		if len(preview) > 24 {
			preview = preview[:24]
		}
		var sb strings.Builder
		for _, r := range preview {
			fmt.Fprintf(&sb, "%s(U+%04X) ", string(r), r)
		}
		t.Errorf("字库缺 %d/%d 个仓库里出现过的码点：%s——跑 `python tools/godot/mkfont.py` 重切子集（缺的多半是新增文案）",
			len(missing), len(want), strings.TrimSpace(sb.String()))
	}
}

// TestC15ClientWiredToBundledFont 钉"资源在位且真被引用"：
// 光有 .otf 不引 Theme，等于没做——那还是系统字体在画字。
func TestC15ClientWiredToBundledFont(t *testing.T) {
	root := testrepo.Client(t)
	for _, rel := range []string{c15FontPath, c15ThemePath, c15OflPath, c15ImportPath} {
		if _, err := os.Stat(filepath.Join(root, rel)); err != nil {
			t.Errorf("%s 不可用：%v（OFL 许可必须随字体分发；.import 由 `godot --import` 生成，导出包要带）", rel, err)
		}
	}
	ofl := string(c15Read(t, filepath.Join(root, c15OflPath)))
	if !strings.Contains(ofl, "SIL OPEN FONT LICENSE") {
		t.Errorf("%s 不像 OFL 全文（找不到标题行）", c15OflPath)
	}
	proj := string(c15Read(t, filepath.Join(root, c15ProjPath)))
	if !strings.Contains(proj, `theme/custom="res://assets/fonts/ui_theme.tres"`) {
		t.Fatal("project.godot 没引 gui/theme/custom——客户端仍在靠系统字体画中文，换台机器就缺字")
	}
	if strings.Contains(proj, "theme/custom") && !strings.Contains(proj, "[gui]") {
		t.Error("project.godot 有 theme/custom 却没有 [gui] 节（ConfigFile 会静默丢掉这行）")
	}

	// 导出包这一头也得钉住：pck 里没字体 = 玩家下到的包照样缺字，而本地跑 Godot 永远发现不了。
	// ① export_presets.cfg 的 include_filter 要收 assets/fonts/*.txt（OFL 许可不是"资源"，
	//    all_resources 模式默认不打包它）；② 发布脚本要把许可原文复制到 zip 根目录。
	presets := string(c15Read(t, filepath.Join(root, "src", "godot", "export_presets.cfg")))
	if got := strings.Count(presets, `include_filter="assets/fonts/*.txt"`); got != 2 {
		t.Errorf(`export_presets.cfg 里 include_filter="assets/fonts/*.txt" 出现 %d 次（应 2 次：Win+Linux 两个预设）`+
			"——OFL 许可文件不是 Godot 资源，all_resources 模式不会自动带进 pck", got)
	}
	if !strings.Contains(presets, `export_filter="all_resources"`) {
		t.Error(`export_presets.cfg 没有 export_filter="all_resources"（include_filter 只在它之上做加法）`)
	}
	rel := string(c15Read(t, filepath.Join(root, "src", "tools", "release", "export.mjs")))
	if !strings.Contains(rel, `OFL-NotoSansCJK.txt`) {
		t.Error("tools/release/export.mjs 没把字库许可复制进分发包——OFL 要求随字体分发，zip 里要有一份人眼可读的")
	}

	// draw_string 不查 Theme：留一处 ThemeDB.fallback_font，那处文字就还是系统字体。
	// 扫描时剔掉整行注释（ui_font.gd 的注释里就在讲这个旧写法，不能算违规）。
	var hits []string
	err := filepath.WalkDir(filepath.Join(root, "src", "godot"), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if filepath.Ext(p) != ".gd" || strings.Contains(p, string(os.PathSeparator)+".godot"+string(os.PathSeparator)) {
			return nil
		}
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(src), "\n") {
			if strings.Contains(c15StripComment(line), "ThemeDB.fallback_font") {
				rel, _ := filepath.Rel(root, p)
				hits = append(hits, fmt.Sprintf("%s:%d", filepath.ToSlash(rel), i+1))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("扫 godot/：%v", err)
	}
	if len(hits) > 0 {
		t.Errorf("还有 %d 处用系统回落字体画字：%v——世界层一律走 res://ui_font.gd 的 UIF.FONT", len(hits), hits)
	}
}

// c15RepoCodepoints 收集"可能需要显示"的码点（与 mkfont.py 同一批文件）。
func c15RepoCodepoints(t *testing.T, root string) map[rune]bool {
	t.Helper()
	set := map[rune]bool{}
	for top, exts := range c15Scan {
		base := filepath.Join(repo.Root(), top)
		if top == "src/godot" {
			base = filepath.Join(root, top)
		}
		if _, err := os.Stat(base); err != nil {
			t.Fatalf("扫不到 %s（目录改名了？mkfont.py 的 SCAN 也要跟着改）", top)
		}
		err := filepath.WalkDir(base, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			if !contains(exts, filepath.Ext(p)) {
				return nil
			}
			for _, part := range strings.Split(p, string(os.PathSeparator)) {
				if part == ".godot" || part == ".import" {
					return nil
				}
			}
			src, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			for _, r := range string(src) {
				if r > 0x7F && unicode.IsGraphic(r) {
					set[r] = true
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("遍历 %s：%v", top, err)
		}
	}
	return set
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

// c15StripComment 去掉 GDScript 的整行注释（粗略：第一个 # 之后丢弃，
// 不管字符串里的 #——本函数只用于"有没有残留 fallback_font"这一条模式匹配）。
func c15StripComment(line string) string {
	if i := strings.Index(line, "#"); i >= 0 {
		return line[:i]
	}
	return line
}

// ── sfnt / cmap 解析（够用即可，不追求覆盖所有 OpenType 写法）────────────────

func c15Read(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读 %s：%v", filepath.ToSlash(path), err)
	}
	return b
}

// c15ParseCmap 返回"字体自带的码点集合"。支持 format 4（BMP）与 format 12（全 Unicode），
// 两者在同一份 cmap 里共存时取并集——缺一个就会出现"中文有字、emoji 豆腐"这种半残子集。
func c15ParseCmap(f []byte) (map[rune]bool, error) {
	if len(f) < 12 {
		return nil, fmt.Errorf("文件太短，不是 sfnt")
	}
	numTables := int(binary.BigEndian.Uint16(f[4:6]))
	if 12+numTables*16 > len(f) {
		return nil, fmt.Errorf("表目录越界 numTables=%d", numTables)
	}
	var cmapOff, cmapLen int
	for i := 0; i < numTables; i++ {
		rec := f[12+i*16:]
		if string(rec[0:4]) == "cmap" {
			cmapOff = int(binary.BigEndian.Uint32(rec[8:12]))
			cmapLen = int(binary.BigEndian.Uint32(rec[12:16]))
			break
		}
	}
	if cmapLen == 0 {
		return nil, fmt.Errorf("没有 cmap 表")
	}
	if cmapOff+cmapLen > len(f) {
		return nil, fmt.Errorf("cmap 表越界")
	}
	cm := f[cmapOff : cmapOff+cmapLen]
	if len(cm) < 4 {
		return nil, fmt.Errorf("cmap 头太短")
	}
	n := int(binary.BigEndian.Uint16(cm[2:4]))
	set := map[rune]bool{}
	found := 0
	for i := 0; i < n; i++ {
		off := 4 + i*8
		if off+8 > len(cm) {
			return nil, fmt.Errorf("cmap 编码记录越界")
		}
		// 平台/编码只认真正在用的两种：(3,1) Windows BMP、(3,10) Windows full、(0,*) Unicode。
		pid := binary.BigEndian.Uint16(cm[off : off+2])
		eid := binary.BigEndian.Uint16(cm[off+2 : off+4])
		sub := int(binary.BigEndian.Uint32(cm[off+4 : off+8]))
		if !(pid == 3 && (eid == 1 || eid == 10)) && !(pid == 0) {
			continue
		}
		if sub+2 > len(cm) {
			continue
		}
		switch binary.BigEndian.Uint16(cm[sub : sub+2]) {
		case 4:
			if err := c15Cmap4(cm[sub:], set); err != nil {
				return nil, fmt.Errorf("format4: %w", err)
			}
			found++
		case 12:
			if err := c15Cmap12(cm[sub:], set); err != nil {
				return nil, fmt.Errorf("format12: %w", err)
			}
			found++
		}
	}
	if found == 0 {
		return nil, fmt.Errorf("cmap 里没有 format4/format12 子表（found=0）")
	}
	return set, nil
}

func c15Cmap4(s []byte, set map[rune]bool) error {
	if len(s) < 14 {
		return fmt.Errorf("短")
	}
	segX2 := int(binary.BigEndian.Uint16(s[6:8]))
	seg := segX2 / 2
	endAt, startAt := 14, 16+segX2
	deltaAt := startAt + segX2
	rangeAt := deltaAt + segX2
	glyphAt := rangeAt + segX2
	if glyphAt > len(s) {
		return fmt.Errorf("段表越界")
	}
	for i := 0; i < seg; i++ {
		end := int(binary.BigEndian.Uint16(s[endAt+i*2:]))
		start := int(binary.BigEndian.Uint16(s[startAt+i*2:]))
		delta := int(int16(binary.BigEndian.Uint16(s[deltaAt+i*2:])))
		ro := int(int16(binary.BigEndian.Uint16(s[rangeAt+i*2:])))
		if start == 0xFFFF {
			continue
		}
		for c := start; c <= end && c <= 0xFFFF; c++ {
			g := 0
			switch {
			case ro == 0:
				g = (c + delta) & 0xFFFF
			default:
				at := rangeAt + i*2 + ro + (c-start)*2
				if at+2 > len(s) {
					continue
				}
				g = int(binary.BigEndian.Uint16(s[at:]))
				if g != 0 {
					g = (g + delta) & 0xFFFF
				}
			}
			if g != 0 {
				set[rune(c)] = true
			}
		}
	}
	return nil
}

func c15Cmap12(s []byte, set map[rune]bool) error {
	if len(s) < 16 {
		return fmt.Errorf("短")
	}
	groups := int(binary.BigEndian.Uint32(s[12:16]))
	if 16+groups*12 > len(s) {
		return fmt.Errorf("分组表越界 groups=%d", groups)
	}
	for i := 0; i < groups; i++ {
		g := s[16+i*12:]
		start := binary.BigEndian.Uint32(g[0:4])
		end := binary.BigEndian.Uint32(g[4:8])
		gid := binary.BigEndian.Uint32(g[8:12])
		if gid == 0 || end < start || end-start > 0x10000 {
			continue
		}
		for c := start; c <= end; c++ {
			set[rune(c)] = true
		}
	}
	return nil
}
