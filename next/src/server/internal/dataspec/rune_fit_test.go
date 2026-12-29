package dataspec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reliquia/server/internal/repo"
	"reliquia/server/internal/testrepo"
)

func TestRuneSettingsFitAndPrice(t *testing.T) {
	pack, err := CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	rules := pack.Runes
	c1, ok := rules.SocketCoin(601, 40)
	c2, ok2 := rules.SocketCoin(602, 40)
	if !ok || !ok2 || c1+c2 != 2600 {
		t.Fatalf("两孔费用 %d+%d ok=%v %v", c1, c2, ok, ok2)
	}
	strip, ok := rules.SocketCoin(603, 40)
	if !ok || strip != 500 || rules.Socket[2].ReturnRune {
		t.Fatalf("拆孔 %d return=%v", strip, rules.Socket[2].ReturnRune)
	}
	if _, ok := rules.SocketCoin(600, 1); ok {
		t.Fatal("未知选项不应有价")
	}

	fwd, ok := rules.Fit(23, []int{2000031, 2000032})
	if !ok || fwd.Combo != "wind_echo" || fwd.Group != "bow" || fwd.Stats["haste_bp"] != 100 || fwd.Stats["hit_bp"] != 100 {
		t.Fatalf("正序 %+v ok=%v", fwd, ok)
	}
	rev, ok := rules.Fit(74, []int{2000032, 2000031})
	if !ok || rev.Combo != "" || rev.Stats["haste_bp"] != 100 {
		t.Fatalf("反序只有基础 %+v", rev)
	}
	plain, ok := rules.Fit(2, []int{2000031, 2000032})
	if !ok || plain.Combo != "" || plain.Group != "bow" {
		t.Fatalf("短弓同组但无组合 %+v", plain)
	}
	if _, ok := rules.Fit(23, []int{2000031, 2000033}); ok {
		t.Fatal("弓不该接受岩脊")
	}
	if _, ok := rules.Fit(11, []int{2000035}); ok {
		t.Fatal("盾不该接受潮息")
	}
	free, ok := rules.Fit(1, []int{2000035, 2000036})
	if !ok || free.Group != "focus" || free.Combo != "" {
		t.Fatalf("非限定基底只有基础、无组合 %+v ok=%v", free, ok)
	}
	tide, ok := rules.Fit(13, []int{2000035, 2000036})
	if !ok || tide.Combo != "tide_frost" {
		t.Fatalf("法器正序 %+v", tide)
	}
	if _, ok := rules.Fit(1, []int{2000031, 2000031}); ok {
		t.Fatal("同一片不能占两孔")
	}
}

func TestRunePairMatrix(t *testing.T) {
	pack, err := CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	rules := pack.Runes
	groups := map[int]string{2: "bow", 22: "bow", 23: "bow", 74: "bow", 11: "shield", 13: "focus"}
	for base := 1; base <= 90; base++ {
		locked := groups[base]
		empty, ok := rules.Fit(base, nil)
		if !ok || empty.Stats == nil || empty.Group != locked || empty.Combo != "" {
			t.Fatal("empty", base, empty)
		}
		for _, a := range rules.Rune {
			valid := locked == "" || locked == a.Group
			one, ok := rules.Fit(base, []int{a.ID})
			if ok != valid || ok && (one.Group != a.Group || one.Stats[a.Stat] != a.Value || one.Combo != "") {
				t.Fatal("one", base, a.ID, ok, one)
			}
			for _, b := range rules.Rune {
				want := valid && a.Group == b.Group && a.ID != b.ID
				pair, ok := rules.Fit(base, []int{a.ID, b.ID})
				if ok != want || ok && (pair.Group != a.Group || pair.Stats[a.Stat] != a.Value || pair.Stats[b.Stat] != b.Value) {
					t.Fatal("pair", base, a.ID, b.ID, ok, pair)
				}
				if ok {
					pair.Stats[a.Stat] = -1
				}
			}
			if valid && one.Stats[a.Stat] != a.Value {
				t.Fatal("shared stats", a.ID)
			}
		}
	}
	for _, ids := range [][]int{{0}, {-1}, {2000030}, {2000037}, {2000031, FirstElven}, {FirstElven, 2000032}, {2000031, 2000032, 2000031}} {
		if _, ok := rules.Fit(90, ids); ok {
			t.Fatal("invalid", ids)
		}
	}
}

func BenchmarkRunePair(b *testing.B) {
	pack, err := CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		result, ok := pack.Runes.Fit(90, []int{2000035, 2000036})
		if !ok || result.Stats["mp"] != 12 {
			b.Fatal("pair", result)
		}
	}
}

func TestRuneSettingsExportMatchesTable(t *testing.T) {
	pack, err := CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	text := ExportRuneSettings(pack.Runes)
	path := filepath.Join(testrepo.Client(t), "src", "client", "settings", "runes_data.gd")
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.ReplaceAll(string(got), "\r\n", "\n") != text {
		t.Fatal("客户端设置与 runes.toml 导出不一致")
	}
	for _, needle := range []string{
		`2000031: {key="r1", name="风痕", group="bow", stat="haste_bp", value=100}`,
		`key="wind_echo"`,
		`601: {hole=1, powder=1, coin_base=500, coin_per_lv=20, coin=0, return_rune=0}`,
		`603: {hole=0, powder=1, coin_base=0, coin_per_lv=0, coin=500, return_rune=0}`,
		`{id=521, coupon=2000021, powder=2, coin=3000, out=[2000031, 2000032]}`,
		"class_name NextRuneSettings",
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("导出缺 %s", needle)
		}
	}
}
