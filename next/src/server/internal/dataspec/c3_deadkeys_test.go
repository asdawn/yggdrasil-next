package dataspec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestC3DeadKeysStayDeleted C3 死键裁决（TODO 上线版 line 187 / 数值 04 §5）：表里声明却零 Go 消费者的键，
// 删掉后要"删得干净、不许复活"——沿 TestB64RealTables 钉 newbie_buff_enabled 的范式，读原始 TOML 断言这些键
// 不再被**定义**。判据只认非注释行的表头 / 键赋值（`# 原 X 已删…` 的面包屑提及不算定义，否则注释就没法写缘由）。
// 裁决口径（这批全删，设计原文留在 数值 文档，功能落地时再随消费者加回）：
//   - [[ir_tier]]：主池 IR 唯一真源是每怪 monsters.toml ir_permil（drop.go:197 读、spawn.go 校验 100..300 / 400..1500），分层表从没被读过。
//   - [excellent_rate] + [post_roll].excellent_pool/excellent_count_pct：服务端无卓越装机制（grep 卓越/Excellent 零命中），卓越装是 02 §9 待办。
//   - [gem_economy]（shard_combine/harmony_weekly_cap/decompose_refund_pct）：碎片合成 / 谐音周上限 / 分解返还均未实现。
//   - [ml_pool]：散文规则表（沿 [boss_drop_rules] 先例）；ML 口径在 04 §3.1 + Monster.ml 字段（载入校验、EquipPoolDrop 现算不用）。
//   - experience_rate / item_drop_rate：[map_global] 只读 view_range（dataspec.go:427 → AoiRadiusTile），两个 =100 no-op 倍率没人读。
func TestC3DeadKeysStayDeleted(t *testing.T) {
	root := repoRoot(t)
	read := func(name string) string {
		raw, err := os.ReadFile(filepath.Join(root, "settings", "dataspec", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	// definesKey 报告 raw 里是否有**非注释行**以 prefix 开头（= 真定义，而非 # 面包屑里的提及）。
	definesKey := func(raw, prefix string) bool {
		for _, ln := range strings.Split(raw, "\n") {
			ln = strings.TrimSpace(ln)
			if ln == "" || strings.HasPrefix(ln, "#") {
				continue
			}
			if strings.HasPrefix(ln, prefix) {
				return true
			}
		}
		return false
	}

	drops := read("drops.toml")
	for _, dead := range []string{
		"[[ir_tier]]", "[excellent_rate]", "[gem_economy]", "[ml_pool]",
		"excellent_pool", "excellent_count_pct",
		"shard_combine", "harmony_weekly_cap", "decompose_refund_pct",
	} {
		if definesKey(drops, dead) {
			t.Errorf("drops.toml 仍定义死键 %q（C3 裁决已删，勿复活；缘由请写在 # 注释里）", dead)
		}
	}
	// experience_rate / item_drop_rate 在 config.toml [map_global] 与 maps.toml [map_meta] 两处都是死 no-op。
	for _, name := range []string{"config.toml", "maps.toml"} {
		raw := read(name)
		for _, dead := range []string{"experience_rate", "item_drop_rate"} {
			if definesKey(raw, dead) {
				t.Errorf("%s 仍定义死键 %q（[map_global]/[map_meta] 只 view_range 被读，勿复活）", name, dead)
			}
		}
	}

	// 反向锚：删死键不能误伤活配置——view_range（AOI 半径真源，dataspec.go:427）与
	// luck_pct（吉兆多掉一件，drop.go:207）必须还在，否则说明删过头了。
	if !definesKey(read("config.toml"), "view_range") {
		t.Error("config.toml view_range 被误删（MapGlobal 唯一活字段，AOI 半径真源）")
	}
	if !definesKey(drops, "luck_pct") {
		t.Error("drops.toml luck_pct 被误删（post_roll 唯一活字段，吉兆多掉一件）")
	}
}
