// P5 逐格地形（可走性权威）单测：格式互逆、拒绝脏数据、真实表自检、功能点校验。
package dataspec

import (
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTerrainEncodeParseInverse(t *testing.T) {
	w, h := 64, 48
	rnd := rand.New(rand.NewSource(5))
	for round := 0; round < 20; round++ {
		b := make([]bool, w*h)
		for i := range b {
			b[i] = rnd.Intn(6) == 0
		}
		text := TerrainMagic + "\n# map=t w=64 h=48\n" + strings.Join(EncodeTerrain(w, h, b), "\n") + "\n"
		g, err := ParseTerrain("t", text, w, h)
		if err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		for i := range b {
			if g.Blocked[i] != b[i] {
				t.Fatalf("round %d 格 %d 互逆失败", round, i)
			}
		}
		// 空行（全可走图）应产出零行、解析回零阻挡
		if strings.Contains(text, "\n \n") {
			t.Fatal("不应输出空白行")
		}
	}
	empty, err := ParseTerrain("t", TerrainMagic+"\n", w, h)
	if err != nil || empty.Count() != 0 {
		t.Fatalf("空文件应=全可走，得 %v / %v", empty.Count(), err)
	}
}

func TestTerrainParseRejects(t *testing.T) {
	cases := []struct{ name, text, want string }{
		{"状态重复", "0 5:0 5:0 30:1\n", "状态未交替"},
		{"行宽不足", "0 3:0 3:1\n", "≠ w"},
		{"行宽超出", "0 40:0 20:1\n", "超过 w"},
		{"y 越界", "50 20:0 20:1\n", "越界"},
		{"run 非法", "0 0:0 40:1\n", "非法"},
		{"列过少", "0\n", "列过少"},
	}
	for _, c := range cases {
		if _, err := ParseTerrain("t", c.text, 40, 40); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err=%v want contains %q", c.name, err, c.want)
		}
	}
	// 合法行尾的 !! hand 标记不参与解析
	if _, err := ParseTerrain("t", "0 20:0 20:1 !! hand\n", 40, 40); err != nil {
		t.Errorf("!! hand 注释应被容忍: %v", err)
	}
}

func TestRealTerrainAuthoritative(t *testing.T) {
	var s Store
	if err := s.Load(filepath.Join(repoRoot(t), "settings", "dataspec")); err != nil {
		t.Fatalf("load: %v", err)
	}
	snap := s.Get()
	if len(snap.Terrain) < 5 {
		t.Fatalf("terrain 落盘图数=%d want >=5（跑 server/cmd/terraingen -gen）", len(snap.Terrain))
	}
	for _, m := range snap.Maps.Map {
		sts := snap.StructuresFor(m.Key)
		g := snap.TerrainFor(m.Key)
		if len(sts) == 0 {
			continue
		}
		if g == nil {
			t.Fatalf("%s 有 %d 块结构但无逐格表", m.Key, len(sts))
		}
		if g.W != m.W || g.H != m.H {
			t.Fatalf("%s 逐格尺寸 %dx%d ≠ maps %dx%d", m.Key, g.W, g.H, m.W, m.H)
		}
		if g.Count() == 0 {
			t.Fatalf("%s 逐格全可走（结构未生效？）", m.Key)
		}
		if g.BlockedAt(m.BirthX, m.BirthY) {
			t.Fatalf("%s 出生点落在阻挡格", m.Key)
		}
	}
	// 罗兰斯王都：60×60 城墙（厚 2）≈ 472 格 + 建筑，总量级应在千格档
	if g := snap.TerrainFor("royalia"); g == nil || g.Count() < 900 || g.Count() > 2000 {
		t.Errorf("royalia 阻挡格数异常：%v", g)
	}
}

// TestTerrainBlocksFunctionalPoint 复制真实表到临时目录，把王都出生点改成阻挡 → Load 必须 fatal。
func TestTerrainBlocksFunctionalPoint(t *testing.T) {
	src := filepath.Join(repoRoot(t), "settings", "dataspec")
	dst := t.TempDir()
	ents, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if e.IsDir() {
			if e.Name() != TerrainDirName {
				continue
			}
			if err := os.MkdirAll(filepath.Join(dst, TerrainDirName), 0o755); err != nil {
				t.Fatal(err)
			}
			td, _ := os.ReadDir(filepath.Join(src, TerrainDirName))
			for _, f := range td {
				b, _ := os.ReadFile(filepath.Join(src, TerrainDirName, f.Name()))
				if err := os.WriteFile(filepath.Join(dst, TerrainDirName, f.Name()), b, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			continue
		}
		b, err := os.ReadFile(filepath.Join(src, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dst, e.Name()), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	p := filepath.Join(dst, TerrainDirName, "royalia.terrain")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	// y=128 行整行阻挡 → 覆盖出生点 (128,128)
	bad := string(b) + "128 256:1\n"
	if err := os.WriteFile(p, []byte(bad), 0o644); err != nil {
		t.Fatal(err)
	}
	var s Store
	if err := s.Load(dst); err == nil || !strings.Contains(err.Error(), "map birth") {
		t.Fatalf("逐格阻挡出生点应 fatal，得 %v", err)
	}
	// 行宽与图幅不符（手改 run 漏配 w）→ fatal
	if err := os.WriteFile(p, []byte(TerrainMagic+"\n0 10:0 5:1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var s2 Store
	if err := s2.Load(dst); err == nil || !strings.Contains(err.Error(), "≠ w") {
		t.Fatalf("行宽与图幅不符应 fatal，得 %v", err)
	}
}

// TestTerrainRequiredWhenDirExists 有 terrain/ 目录却缺某图 → fatal（防"生成一半就提交"）；
// 完全没有 terrain/ 目录（P5 前数据目录）→ 允许，可走性回退矩形栅格。
func TestTerrainRequiredWhenDirExists(t *testing.T) {
	src := filepath.Join(repoRoot(t), "settings", "dataspec")
	dst := t.TempDir()
	ents, _ := os.ReadDir(src)
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		b, _ := os.ReadFile(filepath.Join(src, e.Name()))
		if err := os.WriteFile(filepath.Join(dst, e.Name()), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var s Store
	if err := s.Load(dst); err != nil {
		t.Fatalf("无 terrain/ 目录应回退矩形栅格，得 %v", err)
	}
	if s.Get().TerrainFor("royalia") != nil {
		t.Fatal("回退路径不应有逐格表")
	}
	// 目录存在但只有 1 图 → 其余 4 图缺表 fatal
	if err := os.MkdirAll(filepath.Join(dst, TerrainDirName), 0o755); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(src, TerrainDirName, "royalia.terrain"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dst, TerrainDirName, "royalia.terrain"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	var s2 Store
	if err := s2.Load(dst); err == nil || !strings.Contains(err.Error(), "缺 terrain/") {
		t.Fatalf("部分图缺逐格表应 fatal，得 %v", err)
	}
	// 首行版本标记缺失 → fatal
	bad := append([]byte{}, b...)
	if err := os.WriteFile(filepath.Join(dst, TerrainDirName, "royalia.terrain"),
		[]byte(strings.Replace(string(bad), TerrainMagic, "# something else", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	var s3 Store
	if err := s3.Load(dst); err == nil || !strings.Contains(err.Error(), "首行") {
		t.Fatalf("格式版本不符应 fatal，得 %v", err)
	}
}
