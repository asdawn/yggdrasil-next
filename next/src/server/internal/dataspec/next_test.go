package dataspec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reliquia/server/internal/repo"
)

func TestNextCompileRealPack(t *testing.T) {
	root := filepath.Join(repo.Root(), "settings", "dataspec_next")
	pack, err := CompileNext(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(pack.Classes) != 5 || pack.Classes[3].Key != "priest" || !pack.Classes[3].Open || !pack.Classes[4].Open || pack.Classes[3].Name != "神官" || pack.Classes[4].Name != "刺客" {
		t.Fatalf("classes=%+v", pack.Classes)
	}
	if pack.Runes.Rule.Sockets != 2 || len(pack.Runes.Rune) != 6 {
		t.Fatalf("runes=%+v", pack.Runes.Rule)
	}
	if coin := (pack.Runes.Socket[0].CoinBase + pack.Runes.Socket[0].CoinPerLv*40) * 2; coin != 2600 {
		t.Fatalf("透脊长弓两孔费用=%d", coin)
	}
	note, err := os.ReadFile(filepath.Join(repo.Root(), "settings", "dataspec_next", "runes", "刻纹.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(note), "风痕→空鸣") || !strings.Contains(string(note), "2600") {
		t.Fatal("刻纹.md 缺正序或两孔费用")
	}
	if pack.RulesDigest != "8acfa4409c7eba393b712b944444bdb3e2653adcadb67d327067412228e2bcfd" {
		t.Fatalf("rules digest=%s", pack.RulesDigest)
	}
	if pack.SpawnMap != "royalia" {
		t.Fatalf("spawn=%s", pack.SpawnMap)
	}
	m, ok := pack.Maps["royalia"]
	if !ok || m.Name != "迈锡尼" || m.W != 96 || m.H != 64 {
		t.Fatalf("map=%+v", m)
	}
	if pack.World.BagCap != 48 || pack.World.EquipN != 11 {
		t.Fatalf("world=%+v", pack.World)
	}
	var well bool
	for _, pl := range pack.Places {
		if pl.Key == "cave.well" && pl.Name == "西井" && pl.Open && pl.Parent == "cave" {
			well = true
		}
	}
	if !well || len(pack.Maps) != 1 {
		t.Fatalf("places=%d maps=%d well=%v", len(pack.Places), len(pack.Maps), well)
	}
	openZ := map[string]bool{}
	for _, z := range pack.Zones {
		if z.Open {
			openZ[z.Key] = true
		}
	}
	for _, key := range []string{"royalia.center", "grassland.farm", "grassland.ravine", "grassland.quarry", "cave.well"} {
		if !openZ[key] {
			t.Fatalf("区域 %s 应开放", key)
		}
	}
	if !openZ["cave.gallery"] || len(openZ) != 26 {
		t.Fatalf("开放区域 %+v", openZ)
	}
	g := pack.Terrain["royalia"]
	if g == nil || g.Blocked[m.BirthY*m.W+m.BirthX] {
		t.Fatal("出生点不可走")
	}
}

func TestPublicMapsNamesCampsAndMerchants(t *testing.T) {
	pack, err := CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	if len(pack.Maps) != 1 {
		t.Fatalf("构造集 %d", len(pack.Maps))
	}
	if _, ok := pack.Maps["cave"]; ok {
		t.Fatal("未开放地图不应进入构造集")
	}
	if len(pack.Atlas) != 12 || len(pack.Zones) != 36 {
		t.Fatalf("atlas=%d zones=%d", len(pack.Atlas), len(pack.Zones))
	}
	want := map[string]string{}
	for _, key := range []string{"royalia", "grassland", "cave", "frostvalley", "elfwood", "tower", "sands", "wasteland", "greenmarch", "sylvan", "arcana", "shadowmoor"} {
		for _, pl := range pack.Places {
			if pl.Key == key {
				want[key] = pl.Name
			}
		}
	}
	for _, m := range pack.Atlas {
		if m.Name != want[m.Key] {
			t.Fatalf("图名 %s %q", m.Key, m.Name)
		}
	}
	seen := map[string]string{}
	for _, z := range pack.Zones {
		if prev := seen[z.Name]; prev != "" {
			t.Fatalf("重名 %s %s %s", z.Name, prev, z.Key)
		}
		seen[z.Name] = z.Key
		if z.Key == "cave.gallery" && z.Name != "克诺索斯·回廊" {
			t.Fatal(z.Name)
		}
		if z.Key == "tower.f02" && z.Name != "德尔斐·回廊" {
			t.Fatal(z.Name)
		}
	}
	grids, err := BuildPublicTerrain()
	if err != nil {
		t.Fatal(err)
	}
	for key, g := range grids {
		disk := pack.Terrain[key]
		if disk.W != g.w || disk.H != g.h {
			t.Fatalf("%s 尺寸", key)
		}
		for i, wall := range g.blocked {
			if disk.Blocked[i] != wall {
				t.Fatalf("%s 地形与生成器不一致，格 %d", key, i)
			}
		}
	}
	if !reach(pack.Terrain["cave"], 8, 32, EastCamp, 32) {
		t.Fatal("西井西营到不了东岗")
	}
	if !reach(pack.Terrain["grassland"], EastCamp, 32, FieldWidth+8, 32) {
		t.Fatal("农田到不了狼谷")
	}
	if !reach(pack.Terrain["wasteland"], FieldWidth+EastCamp, 32, 2*FieldWidth+8, 32) {
		t.Fatal("熔岩区到不了地下监牢")
	}
	well := pack.Terrain["cave"]
	if well.Blocked[32*well.W+34] || !well.Blocked[30*well.W+34] {
		t.Fatal("西井窄门")
	}
	if pack.Terrain["cave"].Blocked[51*well.W+(FieldWidth+54)] == false {
		t.Fatal("回廊谜门应是墙")
	}
	for _, mer := range pack.Merchants {
		if !mer.Moves || len(mer.Path) < 4 {
			t.Fatalf("商人 %s", mer.Key)
		}
	}
	body, err := os.ReadFile(filepath.Join(repo.Root(), "settings", "dataspec_next", "maps", "sites.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != RenderSites() {
		t.Fatal("sites.toml 与生成器不一致")
	}
}

func reach(g *TerrainGrid, x0, y0, x1, y1 int) bool {
	if g.Blocked[y0*g.W+x0] || g.Blocked[y1*g.W+x1] {
		return false
	}
	seen := map[[2]int]bool{{x0, y0}: true}
	q := [][2]int{{x0, y0}}
	for len(q) > 0 {
		p := q[0]
		q = q[1:]
		if p[0] == x1 && p[1] == y1 {
			return true
		}
		for _, d := range [][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			x, y := p[0]+d[0], p[1]+d[1]
			if x < 0 || y < 0 || x >= g.W || y >= g.H || g.Blocked[y*g.W+x] || seen[[2]int{x, y}] {
				continue
			}
			seen[[2]int{x, y}] = true
			q = append(q, [2]int{x, y})
		}
	}
	return false
}

func TestNextCompileRejectsBadHash(t *testing.T) {
	root := repo.Root()
	src := filepath.Join(root, "settings", "dataspec_next")
	tmp := t.TempDir()
	// 拷贝最小失败：只改一份文件字节
	copyTree(t, src, tmp)
	cfg := filepath.Join(tmp, "world", "config.toml")
	b, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, append(b, []byte("\n# drift\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = CompileNext(tmp)
	if err == nil {
		t.Fatal("哈希漂移应失败")
	}
}

func TestLegacyDigestUnchangedByNextPack(t *testing.T) {
	root := repo.Root()
	var st Store
	if err := st.Load(filepath.Join(root, "settings", "dataspec")); err != nil {
		t.Fatal(err)
	}
	got := st.Get().Digest
	// GitHub 公开版清理了 6 个旧表来源注释中的本机路径。解析结果相同，原始字节摘要随之更新。
	if got != "530cc9131ee3e1c6" {
		t.Fatalf("旧表摘要漂移：%s（改 next 表不得影响旧摘要；若旧表本身变更请更新本金样）", got)
	}
	// 触碰 next 编译确保存在且独立
	if _, err := CompileNext(filepath.Join(root, "settings", "dataspec_next")); err != nil {
		t.Fatal(err)
	}
	var st2 Store
	if err := st2.Load(filepath.Join(root, "settings", "dataspec")); err != nil {
		t.Fatal(err)
	}
	if st2.Get().Digest != got {
		t.Fatal("编译 next 后旧摘要变化")
	}
}

func TestNextItemCatalog(t *testing.T) {
	pack, err := CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	if len(pack.Items) != 7884 {
		t.Fatalf("物品行数=%d", len(pack.Items))
	}
	byID := map[int]NextItem{}
	kinds := map[int]int{}
	for _, it := range pack.Items {
		byID[it.ID] = it
		kinds[it.Kind]++
	}
	checks := []NextItem{
		{ID: 2000051, Key: "treasure.map", Name: "野外藏宝图"},
		{ID: 2000052, Key: "treasure.gold", Name: "金币"},
		{ID: 2000001, Key: "m1", Name: "祝福宝石"},
		{ID: 2100001, Key: "pot.hp.1", Name: "小生命药"},
		{ID: 2100021, Key: "pot.warm", Name: "温热药"},
		{ID: 2200022, Key: "book.2.2", Name: "弓手第2书", Job: 3, Skill: 302},
		{ID: 1001001, Key: "gear.1.1", Name: "单剑·1", Job: 1},
		{ID: 1002001, Key: "gear.2.1", Name: "猎弓·1", Job: 3},
		{ID: 1072001, Key: "gear.72.1", Name: "猎证·走动更稳"},
		{ID: 1090001, Key: "hero16.blade", Name: "诺文.长剑", Slot: 1},
	}
	for _, c := range checks {
		it, ok := byID[c.ID]
		if !ok || it.Key != c.Key || it.Name != c.Name {
			t.Fatalf("id %d → %+v", c.ID, it)
		}
		if c.Job != 0 && it.Job != c.Job {
			t.Fatalf("id %d job=%d", c.ID, it.Job)
		}
		if c.Skill != 0 && it.Skill != c.Skill {
			t.Fatalf("id %d skill=%d", c.ID, it.Skill)
		}
		if c.Slot != 0 && it.Slot != c.Slot {
			t.Fatalf("id %d slot=%d", c.ID, it.Slot)
		}
	}
	if _, ok := byID[2100022]; ok {
		t.Fatal("未开放的增益药 2100022 不应入表")
	}
	wantKinds := map[int]int{1: 7801, 2: 8, 3: 47, 4: 6, 5: 18, 6: 3, 7: 1}
	for k, n := range wantKinds {
		if kinds[k] != n {
			t.Fatalf("kind %d = %d，期望 %d", k, kinds[k], n)
		}
	}
	note, err := os.ReadFile(filepath.Join(repo.Root(), "settings", "dataspec_next", "items", "物品表.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(note), "7884") {
		t.Fatal("物品表.md 未写行数 7884")
	}
}

func TestExportNextDisplay(t *testing.T) {
	pack, err := CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	if err := ExportNextDisplay(pack, out); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(out, "display_index.txt"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, p := range []string{"rules=", "map id=1 key=royalia", "迈锡尼"} {
		if !strings.Contains(s, p) {
			t.Fatalf("export 缺 %q：%s", p, s)
		}
	}
}

func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}
