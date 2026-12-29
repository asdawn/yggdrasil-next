package world

// P6 C1-6 跨端地表闸门：biome 必须真的驱动地表，且玩家看到的是图名不是 biome 键。
//
// 起因是霜鸣谷的截图：HUD 写 `snow 256x256`、地面画的是草原绿——biome 早就随 map_info
// 下发了，客户端只拿它拼了句调试文案。这类"字段通了但表现没接"的缺口没有测试就永远
// 靠玩家截图发现，所以钉三件事：
//
//	① dataspec/maps.toml 里每个 biome，在 map_view.gd 都有一套地表色板（_pal 的一行）
//	   和一段点缀分支（_deco 的 match 一支）——加图不加地表，这里红。
//	② 转表产物 ui_data.gd 的 MAPS 与 dataspec 逐图对账（id/key/name/biome 全同），
//	   图名是 HUD/雷达唯一该显示的东西，转表漏了名字玩家就看到 biome 键回落。
//	③ main.gd 不许再把 biome 键拼进 map_label（C1-6 之前的写法）。
//
// 只读文本做模式匹配，不渲染、不需要 Godot 在跑。

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"reliquia/server/internal/repo"
	"reliquia/server/internal/testrepo"
)

type c16Map struct {
	id    string
	key   string
	name  string
	biome string
}

// c16ReadMaps 解析 dataspec/maps.toml 的 [[map]] 段（只取本测试需要的四列）。
func c16ReadMaps(t *testing.T, root string) []c16Map {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, "settings", "dataspec", "maps.toml"))
	if err != nil {
		t.Fatalf("读 dataspec/maps.toml：%v", err)
	}
	var out []c16Map
	cur := c16Map{}
	flush := func() {
		if cur.id != "" {
			out = append(out, cur)
		}
		cur = c16Map{}
	}
	for _, ln := range strings.Split(string(raw), "\n") {
		ln = strings.TrimSpace(ln)
		switch {
		case strings.HasPrefix(ln, "[[map]]"):
			flush()
		case strings.HasPrefix(ln, "id = "):
			cur.id = strings.TrimPrefix(ln, "id = ")
		case strings.HasPrefix(ln, "key = "):
			cur.key = c16Unquote(strings.TrimPrefix(ln, "key = "))
		case strings.HasPrefix(ln, "name = "):
			cur.name = c16Unquote(strings.TrimPrefix(ln, "name = "))
		case strings.HasPrefix(ln, "biome = "):
			cur.biome = c16Unquote(strings.TrimPrefix(ln, "biome = "))
		}
	}
	flush()
	if len(out) == 0 {
		t.Fatal("dataspec/maps.toml 里一个 [[map]] 都没解析到（格式改了？本测试要跟着改）")
	}
	return out
}

func c16Unquote(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, " #"); i >= 0 { // 行尾注释
		s = strings.TrimSpace(s[:i])
	}
	return strings.Trim(s, `"`)
}

func TestC16EveryBiomeHasGroundAndDeco(t *testing.T) {
	root := repo.Root()
	mv, err := os.ReadFile(filepath.Join(testrepo.Client(t), "src", "godot", "world", "map_view.gd"))
	if err != nil {
		t.Fatalf("读 map_view.gd：%v", err)
	}
	src := string(mv)
	seen := map[string]bool{}
	for _, m := range c16ReadMaps(t, root) {
		if m.biome == "" {
			t.Errorf("图 %s(%s) 在 maps.toml 里没有 biome 列", m.key, m.id)
			continue
		}
		seen[m.biome] = true
		pal := regexp.MustCompile(`(?m)^\t"` + regexp.QuoteMeta(m.biome) + `": \[Color8\(`)
		if !pal.MatchString(src) {
			t.Errorf("biome %q（图 %s）在 map_view.gd 的 _pal 里没有地表色板——地表还是默认草原绿", m.biome, m.key)
		}
		deco := regexp.MustCompile(`(?m)^\t\t"` + regexp.QuoteMeta(m.biome) + `":$`)
		if !deco.MatchString(src) {
			t.Errorf("biome %q（图 %s）在 map_view.gd 的 _deco 里没有点缀分支——光换色不换景，biome 辨识度不够", m.biome, m.key)
		}
	}
	// 反向：色板里不许有 maps.toml 不认的 biome（抄错的键=永远走不到的死代码）
	for _, ln := range strings.Split(src, "\n") {
		if !strings.HasPrefix(ln, "\t\"") || !strings.Contains(ln, "\": [Color8(") {
			continue
		}
		k := strings.Trim(strings.SplitN(strings.TrimPrefix(ln, "\t"), "\":", 2)[0], `"`)
		if !seen[k] {
			t.Errorf("map_view.gd 的 _pal 有 maps.toml 不存在的 biome %q（死色板，删掉或改表）", k)
		}
	}
}

func TestC16MapNamesSurviveTranspile(t *testing.T) {
	root := repo.Root()
	ud, err := os.ReadFile(filepath.Join(testrepo.Client(t), "src", "godot", "ui_data.gd"))
	if err != nil {
		t.Fatalf("读 ui_data.gd：%v", err)
	}
	src := string(ud)
	for _, m := range c16ReadMaps(t, root) {
		want := m.id + `: {key="` + m.key + `", name="` + m.name + `", biome="` + m.biome + `"`
		if !strings.Contains(src, want) {
			t.Errorf("ui_data.gd 的 MAPS 缺 %s（期望片段 %s）——转表漏了图名/biome，跑 node tools/godot/uidata2gd.mjs", m.key, want)
		}
		if m.name == "" {
			t.Errorf("图 %s 在 maps.toml 里 name 为空——HUD/雷达没东西可显示", m.key)
		}
	}
	main, err := os.ReadFile(filepath.Join(testrepo.Client(t), "src", "godot", "main.gd"))
	if err != nil {
		t.Fatalf("读 main.gd：%v", err)
	}
	if strings.Contains(string(main), `map_label = "%s %dx%d"`) {
		t.Error(`main.gd 又把 biome 键拼进 map_label 了（C1-6 判据：HUD/雷达显示图名）`)
	}
}
