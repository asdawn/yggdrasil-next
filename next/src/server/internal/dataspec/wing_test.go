// wing_test.go — P6 B6-5 翅膀配方的表侧验收。
//
// 这批判据是**不留死表**，所以锚分两层：
//  1. 真表正向：三代解析出来、数值确实注入 items 行（不是"读到了但没人用"）、
//     赛季闸门与概率曲线按表走；
//  2. 合成表负例：每一种"看着像配置其实是笔误"的写法都必须在 validateWings 炸掉——
//     直接构造结构体调用校验器，比复制一份坏 TOML 更准（错误定位在同一条规则上）。
package dataspec

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"reliquia/server/internal/testrepo"
)

// wingFixture 两代的最小可过表：1 代吃"本职业 +9 武器"，2 代吃 1 代翅膀。
func wingFixture() (*Enhances, *Items, *Shops, *Drops) {
	items := &Items{Item: []Item{
		{ID: 1001, Key: "war_sword_t1", Name: "铁脊短剑", Slot: 1, Cls: 1, Level: 1, Dur: 60, Price: 350},
		{ID: 5004, Key: "gem_harmony", Name: "谐音石", Slot: 0, Cls: 0, Level: 1, Stack: 99, Price: 300000},
		{ID: 5006, Key: "falcon_feather", Name: "隼羽", Slot: 0, Cls: 0, Level: 1, Stack: 99, Price: 200000},
		{ID: 5007, Key: "frost_feather", Name: "霜羽", Slot: 0, Cls: 0, Level: 1, Stack: 99, Price: 400000},
		{ID: 8101, Key: "wing_falcon", Name: "隼翼", Slot: SlotWing, Cls: 0, Price: 1200000},
		{ID: 8102, Key: "wing_frost", Name: "霜翼", Slot: SlotWing, Cls: 0, Price: 3600000},
	}}
	shops := &Shops{Shop: []Shop{{Npc: "ry_shop", Items: []string{"gem_harmony", "falcon_feather", "frost_feather"}}}}
	drops := &Drops{Roll: []DropRoll{{Key: "falcon_feather", RateWan: 15}, {Key: "frost_feather", EliteRateWan: 300}}}
	w := &Enhances{
		WingMeta: WingMeta{DefenseBase: 45, DefensePerWingLev: 2, AttackBase: 32, AttackPerWingLev: 1, WingPlusCap: 15},
		Wing: []WingRow{
			{Gen: 1, Name: "隼翼", Out: "wing_falcon",
				Materials: []WingMat{
					{Gem: "harmony", N: 1},
					{NeedSlot: 1, NeedCls: true, NeedPlus: 9, RatePlus: true, OnFail: WingFailKeep},
					{Gem: "falcon_feather", N: 2},
				},
				RateBase: 55, RateMax: 85, RatePlusBonus: 3, Season: 1, WearLevel: 60},
			{Gen: 2, Name: "霜翼", Out: "wing_frost",
				Materials: []WingMat{
					{Item: "wing_falcon", N: 1, RatePlus: true, OnFail: WingFailReset0},
					{Gem: "frost_feather", N: 1},
					{Gem: "harmony", N: 1},
				},
				RateBase: 45, RateMax: 80, RatePlusBonus: 6, Season: 2, WearLevel: 120},
		},
	}
	return w, items, shops, drops
}

// validate 跑一遍基础夹具（mut 在每个负例里就地改一处）。
func validate(t *testing.T, mut func(*Enhances, *Items, *Shops, *Drops)) error {
	t.Helper()
	w, items, shops, drops := wingFixture()
	if mut != nil {
		mut(w, items, shops, drops)
	}
	return validateWings(w, items, shops, drops)
}

// TestB65WingFixturePasses 夹具本身必须过——否则下面所有负例都是"因为别的规则炸的"假绿。
func TestB65WingFixturePasses(t *testing.T) {
	if err := validate(t, nil); err != nil {
		t.Fatalf("合法表被拒: %v", err)
	}
	w, items, _, _ := wingFixture()
	if err := validateWings(w, items, &Shops{}, &Drops{}); err == nil {
		t.Fatal("材料无获取途径仍放行（应为死表）")
	}
	// 注入：out 件的需求等级/攻防来自表，不是 items.toml
	if err := validateWings(w, items, &Shops{Shop: []Shop{{Npc: "s", Items: []string{"gem_harmony", "falcon_feather", "frost_feather"}}}}, &Drops{}); err != nil {
		t.Fatalf("货架齐了仍拒: %v", err)
	}
	for _, it := range items.Item {
		if it.ID == 8101 && (it.Level != 60 || it.Def != 45 || it.PlusDef != 2 || it.DmgMin != 32 || it.PlusAtk != 1) {
			t.Fatalf("1 代翅膀注入后的行不对: %+v", it)
		}
		if it.ID == 8102 && it.Level != 120 {
			t.Fatalf("2 代需求等级注入不对: %+v", it)
		}
	}
}

// TestB65WingValidationRejects 每类笔误都要在载入期炸，并给出能定位到行的文案。
func TestB65WingValidationRejects(t *testing.T) {
	cases := []struct {
		name string
		mut  func(*Enhances, *Items, *Shops, *Drops)
		want string
	}{
		{"翅膀上货架", func(_ *Enhances, _ *Items, sh *Shops, _ *Drops) {
			sh.Shop = append(sh.Shop, Shop{Npc: "bad", Items: []string{"wing_falcon"}})
		}, "出现在货架"},
		{"翅膀进掉落池", func(_ *Enhances, _ *Items, _ *Shops, dr *Drops) {
			dr.Roll = append(dr.Roll, DropRoll{Key: "wing_frost", RateWan: 1})
		}, "出现在掉落池"},
		{"材料无从获得", func(_ *Enhances, _ *Items, sh *Shops, dr *Drops) {
			sh.Shop[0].Items = []string{"gem_harmony"}
			dr.Roll = nil
		}, "既不上货架也不掉落"},
		{"首行不是 1 代", func(w *Enhances, _ *Items, _ *Shops, _ *Drops) { w.Wing[0].Gen = 2 }, "从 1 起"},
		{"代数不连续", func(w *Enhances, _ *Items, _ *Shops, _ *Drops) { w.Wing[1].Gen = 4 }, "gen 不连续"},
		{"同一产出件写两代", func(w *Enhances, _ *Items, _ *Shops, _ *Drops) { w.Wing[1].Out = "wing_falcon" }, "duplicate wing out"},
		{"产出件不在 items", func(w *Enhances, _ *Items, _ *Shops, _ *Drops) { w.Wing[0].Out = "wing_none" }, "not in items.toml"},
		{"产出件槽位不是 7", func(_ *Enhances, it *Items, _ *Shops, _ *Drops) { it.Item[4].Slot = 3 }, "must use slot 7"},
		{"items 行夹带需求等级", func(_ *Enhances, it *Items, _ *Shops, _ *Drops) { it.Item[4].Level = 30 }, "只许写一次"},
		{"赛季越界", func(w *Enhances, _ *Items, _ *Shops, _ *Drops) { w.Wing[0].Season = 9 }, "bad season"},
		{"穿戴等级为 0", func(w *Enhances, _ *Items, _ *Shops, _ *Drops) { w.Wing[0].WearLevel = 0 }, "bad wear_level"},
		{"上界低于基础概率", func(w *Enhances, _ *Items, _ *Shops, _ *Drops) { w.Wing[0].RateMax = 10 }, "bad rate_max"},
		{"有上浮却没关键件", func(w *Enhances, _ *Items, _ *Shops, _ *Drops) {
			w.Wing[0].Materials[1].RatePlus = false
		}, "no material has rate_plus"},
		{"标了关键件却没上浮", func(w *Enhances, _ *Items, _ *Shops, _ *Drops) {
			w.Wing[0].RatePlusBonus = 0
		}, "rate_plus_bonus=0"},
		{"两个关键件", func(w *Enhances, _ *Items, _ *Shops, _ *Drops) {
			w.Wing[1].Materials[1].RatePlus = true
		}, "个 rate_plus 关键件"},
		{"二代不吃一代翅膀", func(w *Enhances, _ *Items, _ *Shops, _ *Drops) {
			w.Wing[1].Materials[0] = WingMat{Gem: "falcon_feather", N: 1}
			w.Wing[1].RatePlusBonus, w.Wing[1].RateMax = 0, w.Wing[1].RateBase
		}, "必须消耗上一代"},
		{"穿戴门槛不倒挂", func(w *Enhances, _ *Items, _ *Shops, _ *Drops) {
			w.Wing[1].WearLevel = 40
		}, "必须高于上一代"},
		{"高代赛季更早", func(w *Enhances, _ *Items, _ *Shops, _ *Drops) {
			w.Wing[1].Season = 1
			w.Wing[0].Season = 2
		}, "早于上一代"},
		{"指名件与谓词件同填", func(w *Enhances, _ *Items, _ *Shops, _ *Drops) {
			w.Wing[0].Materials[0].NeedSlot = 4
		}, "只能二选一"},
		{"空材料行", func(w *Enhances, _ *Items, _ *Shops, _ *Drops) {
			w.Wing[0].Materials = append(w.Wing[0].Materials, WingMat{})
		}, "只能二选一"},
		{"need_cls 落在指名件", func(w *Enhances, _ *Items, _ *Shops, _ *Drops) {
			w.Wing[0].Materials[2].NeedCls = true
		}, "need_cls 只对谓词件"},
		{"谓词件够到翅膀槽", func(w *Enhances, _ *Items, _ *Shops, _ *Drops) {
			w.Wing[0].Materials[1] = WingMat{NeedSlot: SlotWing, RatePlus: true}
		}, "拿翅膀当谓词件"},
		{"宝石当关键件", func(w *Enhances, _ *Items, _ *Shops, _ *Drops) {
			w.Wing[0].Materials[1].RatePlus = false
			w.Wing[0].Materials[2].RatePlus = true
			w.Wing[0].Materials[2].NeedPlus = 0
		}, "rate_plus 得落在装备件上"},
		{"未知 on_fail", func(w *Enhances, _ *Items, _ *Shops, _ *Drops) {
			w.Wing[0].Materials[0].OnFail = "explode"
		}, "bad on_fail"},
		{"宝石失败还保留", func(w *Enhances, _ *Items, _ *Shops, _ *Drops) {
			w.Wing[0].Materials[0].OnFail = WingFailKeep
		}, "只适用于装备件"},
		{"保全件数量大于 1", func(w *Enhances, _ *Items, _ *Shops, _ *Drops) {
			w.Wing[0].Materials[1] = WingMat{NeedSlot: 1, NeedCls: true, NeedPlus: 9, N: 2, RatePlus: true, OnFail: WingFailKeep}
		}, "保全语义只能对单件"},
		{"槽 7 吸收超上限", func(w *Enhances, _ *Items, _ *Shops, _ *Drops) {
			w.Wing[1].DamageAbsorbBase = 90
		}, "超 80"},
		{"翼级上限越界", func(w *Enhances, _ *Items, _ *Shops, _ *Drops) {
			w.WingMeta.WingPlusCap = 99
		}, "wing_plus_cap"},
		{"翼级属性帧全空", func(w *Enhances, _ *Items, _ *Shops, _ *Drops) {
			w.WingMeta = WingMeta{}
		}, "no stats"},
		{"材料 key 不存在", func(w *Enhances, _ *Items, _ *Shops, _ *Drops) {
			w.Wing[0].Materials[0].Gem = "moon_stone"
		}, "unknown"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := validate(t, c.mut)
			if err == nil {
				t.Fatalf("坏表被放行，期望含 %q", c.want)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("报错不含 %q：%v", c.want, err)
			}
		})
	}
}

// TestB65WingRateAndAbsorbCurves 概率与吸收的算法口径（面板/菜单/结算三处共用，必须可预测）。
func TestB65WingRateAndAbsorbCurves(t *testing.T) {
	var s Store
	if err := s.Load(filepath.Join(repoRoot(t), "settings", "dataspec")); err != nil {
		t.Fatalf("load: %v", err)
	}
	snap := s.Get()
	g1 := snap.WingByGen(1)
	if g1 == nil {
		t.Fatal("[[wing]] gen1 没解析")
	}
	if got := g1.RateAt(0); got != g1.RateBase {
		t.Errorf("+0 关键件概率 %d ≠ rate_base %d", got, g1.RateBase)
	}
	if got, want := g1.RateAt(5), g1.RateBase+5*g1.RatePlusBonus; got != want {
		t.Errorf("+5 概率 %d，期望 %d（每级 +%d 个百分点）", got, want, g1.RatePlusBonus)
	}
	if got := g1.RateAt(40); got != g1.RateMax {
		t.Errorf("高强化未夹住：rate=%d，期望上限 %d（必成的赌没有赌）", got, g1.RateMax)
	}
	if g1.KeyMat() < 0 || !g1.Materials[g1.KeyMat()].RatePlus {
		t.Errorf("KeyMat 指错：%d", g1.KeyMat())
	}
	// 吸收：无吸收代恒 0；有吸收代随翼级线性升，且到上限也不破 80
	g3 := snap.WingByGen(3)
	if g3 == nil {
		t.Fatal("gen3 配方丢失（伤害吸收的唯一来源）")
	}
	if g3.AbsorbAt(0) != g3.DamageAbsorbBase {
		t.Errorf("翼级 0 吸收 %d ≠ base %d", g3.AbsorbAt(0), g3.DamageAbsorbBase)
	}
	if g3.AbsorbAt(9) != g3.DamageAbsorbBase+9*g3.DamageAbsorbPerWingLev {
		t.Errorf("翼级 9 吸收不按线性：%d", g3.AbsorbAt(9))
	}
	if a := g3.AbsorbAt(9999); a > 80 {
		t.Errorf("吸收未夹到 80：%d", a)
	}
	if pcap := snap.Enhance.WingPlusCap(); pcap != 15 {
		t.Errorf("wing_plus_cap=%d，期望 15", pcap)
	}
}

// TestB65WingSeasonGate 赛季闸门与 +12~+15 强化档同口径：season>config.season 的代不开，
// 但行照样解析（面板要灰显，不能凭空少一行）。
func TestB65WingSeasonGate(t *testing.T) {
	var s Store
	if err := s.Load(filepath.Join(repoRoot(t), "settings", "dataspec")); err != nil {
		t.Fatalf("load: %v", err)
	}
	snap := s.Get()
	rows := snap.WingRows()
	if len(rows) < 3 {
		t.Fatalf("配方行数 %d（[[wing]] 至少三代）", len(rows))
	}
	season := snap.Config.Season
	for _, r := range rows {
		if got, want := snap.WingOpen(r), r.Season <= season; got != want {
			t.Errorf("gen%d season%d @cfg%d 开放=%v，期望 %v", r.Gen, r.Season, season, got, want)
		}
	}
	if !snap.WingOpen(snap.WingByGen(1)) {
		t.Error("1 代翅膀在当前赛季就是关的（首发内容不该锁）")
	}
}

// TestB65WingItemsIdentityOnly items.toml 的翅膀行只写身份：数值全在 [[wing]]，
// 两处都写=改表必然漏一处（面板与配方说明从此长期不一致）。
func TestB65WingItemsIdentityOnly(t *testing.T) {
	var s Store
	if err := s.Load(filepath.Join(repoRoot(t), "settings", "dataspec")); err != nil {
		t.Fatalf("load: %v", err)
	}
	snap := s.Get()
	n := 0
	for i := range snap.Items.Item {
		it := &snap.Items.Item[i]
		if it.Slot != SlotWing {
			continue
		}
		n++
		if it.Dur != 0 {
			t.Errorf("%s 带耐久 %d（翅膀不吃磨损，也不该进修理清单）", it.Key, it.Dur)
		}
		if it.Stack != 0 {
			t.Errorf("%s 可堆叠 %d（翅膀是单件）", it.Key, it.Stack)
		}
		if it.Price <= 0 {
			t.Errorf("%s 无售价（卖出兜底与商店文案要用）", it.Key)
		}
		owner := false
		for _, r := range snap.WingRows() {
			if r.OutItemID == it.ID {
				owner = true
			}
		}
		if !owner {
			t.Errorf("槽 7 的 %s 没有任何 [[wing]] 行产出（合不出也买不到 = 死件）", it.Key)
		}
	}
	if n < 3 {
		t.Fatalf("槽 7 翅膀件只有 %d 件，期望 ≥3", n)
	}
}

// TestB65WingMatTextable 每条材料都能被人话描述（服务端账单与客户端面板共用，
// 谓词件没有 item id，最容易在文案里显示成空串）。
func TestB65WingMatTextable(t *testing.T) {
	var s Store
	if err := s.Load(filepath.Join(repoRoot(t), "settings", "dataspec")); err != nil {
		t.Fatalf("load: %v", err)
	}
	for _, r := range s.Get().WingRows() {
		for j := range r.Materials {
			mt := &r.Materials[j]
			if !mt.IsEquip() && mt.OnFail != WingFailLose {
				t.Errorf("gen%d 材料 %d：宝石却带 %s 保全语义", r.Gen, j, mt.OnFail)
			}
			if mt.NeedSlot > 0 {
				if mt.ItemName != "" || mt.ItemID != 0 {
					t.Errorf("gen%d 谓词材料被解析成了指名件 id=%d", r.Gen, mt.ItemID)
				}
				continue
			}
			if mt.ItemID == 0 {
				t.Errorf("gen%d 材料 %s 未解析出 item id", r.Gen, mt.Gem+mt.Item)
			}
			if strings.TrimSpace(mt.NameHint()) == "" {
				t.Errorf("gen%d 材料 %s 展示名为空（账单会读成「消耗 」）", r.Gen, mt.Gem+mt.Item)
			}
		}
	}
}

// ---------- 跨语言对账：godot/items_data.gd 的翅膀表必须跟 enhance.toml 一致 ----------

var (
	gdWingBlock = regexp.MustCompile(`(?s)const WINGS := \[(.*?)\n\]`)
	gdWingRow   = regexp.MustCompile(`(?m)^\s*\{gen=\d+.*\},?$`) // 行间由转写器以 ",\n" 相连，末列可能带逗号
	gdWingMats  = regexp.MustCompile(`(?s)mats=\[(.*)\]\}`)
	gdWingMat   = regexp.MustCompile(`\{[^}]*\}`)
	gdWingMeta  = regexp.MustCompile(`(?m)^const WING_META := \{(.*)\}$`)
)

// gdNum 取一个键的整数值；缺键返回 ok=false（转写器每条都写全，缺键=表旧了）。
func gdNum(t *testing.T, src, key string) (int, bool) {
	t.Helper()
	m := regexp.MustCompile(`(?:^|[ ,{])` + key + `=(-?\d+)`).FindStringSubmatch(src)
	if m == nil {
		return 0, false
	}
	v, err := strconv.Atoi(m[1])
	if err != nil {
		t.Fatalf("%s=%q 不是整数", key, m[1])
	}
	return v, true
}

// gdStr 取一个字符串键（on_fail 这类枚举）。
func gdStr(t *testing.T, src, key string) (string, bool) {
	t.Helper()
	m := regexp.MustCompile(`(?:^|[ ,{])` + key + `="([^"]*)"`).FindStringSubmatch(src)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// TestB65ClientWingsMatchServer 翅膀面板的唯一依据是这张转写表：数值对不上，
// 玩家看到"55%~85%"而服务端按另一套掷骰，就是骗人。表改了没跑 items2gd → 本锚红。
func TestB65ClientWingsMatchServer(t *testing.T) {
	src, err := os.ReadFile(filepath.Clean(filepath.Join(testrepo.Client(t), "src", "godot", "items_data.gd")))
	if err != nil {
		t.Fatalf("读 items_data.gd 失败: %v", err)
	}
	text := string(src)
	blk := gdWingBlock.FindStringSubmatch(text)
	if blk == nil {
		t.Fatal("items_data.gd 里没有 const WINGS：跑 node tools/godot/items2gd.mjs")
	}
	var s Store
	if err := s.Load(filepath.Join(repoRoot(t), "settings", "dataspec")); err != nil {
		t.Fatalf("load: %v", err)
	}
	snap := s.Get()

	// [wing_meta] 属性帧
	metaLine := gdWingMeta.FindStringSubmatch(text)
	if metaLine == nil {
		t.Fatal("items_data.gd 里没有 const WING_META：跑 items2gd")
	}
	meta := snap.Enhance.WingMeta
	for _, c := range []struct {
		key  string
		want int
	}{
		{"defense_base", meta.DefenseBase}, {"defense_per_wing_lev", meta.DefensePerWingLev},
		{"attack_base", meta.AttackBase}, {"attack_per_wing_lev", meta.AttackPerWingLev},
		{"wing_plus_cap", snap.Enhance.WingPlusCap()}, // 用方法值：表里省略时客户端写 15、字段是 0
	} {
		got, ok := gdNum(t, metaLine[1], c.key)
		if !ok {
			t.Fatalf("客户端 WING_META 缺键 %s", c.key)
		}
		if got != c.want {
			t.Fatalf("客户端 %s=%d，表内 %d（转写过期，跑 items2gd）", c.key, got, c.want)
		}
	}

	rows := gdWingRow.FindAllString(blk[1], -1)
	want := snap.WingRows()
	if len(rows) != len(want) {
		t.Fatalf("客户端 %d 条配方，表内 %d 条", len(rows), len(want))
	}
	for i, r := range want {
		line := rows[i]
		for _, c := range []struct {
			key  string
			want int
		}{
			{"gen", r.Gen}, {"out", r.OutItemID}, {"rate_base", r.RateBase}, {"rate_max", r.RateMax},
			{"rate_plus_bonus", r.RatePlusBonus}, {"season", r.Season}, {"wear_level", r.WearLevel},
			{"absorb_base", r.DamageAbsorbBase}, {"absorb_lev", r.DamageAbsorbPerWingLev},
		} {
			got, ok := gdNum(t, line, c.key)
			if !ok {
				t.Fatalf("gen%d 客户端缺键 %s", r.Gen, c.key)
			}
			if got != c.want {
				t.Fatalf("gen%d 客户端 %s=%d，表内 %d（转写过期）", r.Gen, c.key, got, c.want)
			}
		}
		if nm, _ := gdStr(t, line, "name"); nm != r.Name {
			t.Fatalf("gen%d 客户端名 %q，表内 %q", r.Gen, nm, r.Name)
		}
		if nm, _ := gdStr(t, line, "out_key"); nm != r.Out {
			t.Fatalf("gen%d 客户端 out_key=%q，表内 %q", r.Gen, nm, r.Out)
		}

		// 材料：条序、类型（宝石/指名装备/谓词件）与每条的键都要一致。
		// 先切出 mats=[…] 再逐条取，别在整行上找 {…}——行首那层花括号会吃掉第一个材料。
		ms := gdWingMats.FindStringSubmatch(line)
		if ms == nil {
			t.Fatalf("gen%d 客户端配方没有 mats=[…]", r.Gen)
		}
		mats := gdWingMat.FindAllString(ms[1], -1)
		if len(mats) != len(r.Materials) {
			t.Fatalf("gen%d 客户端材料 %d 条，表内 %d 条", r.Gen, len(mats), len(r.Materials))
		}
		for j, mt := range r.Materials {
			g := mats[j]
			n, _ := gdNum(t, g, "n")
			if n != mt.N {
				t.Fatalf("gen%d 材料 %d：客户端 n=%d，表内 %d", r.Gen, j, n, mt.N)
			}
			gem, hasGem := gdNum(t, g, "gem")
			item, hasItem := gdNum(t, g, "item")
			ns, hasNeed := gdNum(t, g, "need_slot")
			wantHi := mt.NeedSlotHi
			if wantHi == 0 {
				wantHi = mt.NeedSlot
			}
			switch {
			case mt.NeedSlot > 0:
				if hasGem || hasItem {
					t.Fatalf("gen%d 材料 %d：谓词件在客户端被写成了指名件 %v", r.Gen, j, g)
				}
				if !hasNeed {
					t.Fatalf("gen%d 材料 %d：客户端没有 need_slot", r.Gen, j)
				}
				hi, _ := gdNum(t, g, "need_hi")
				np, _ := gdNum(t, g, "need_plus")
				cls, _ := gdNum(t, g, "need_cls")
				if ns != mt.NeedSlot || hi != wantHi || np != mt.NeedPlus || (cls > 0) != mt.NeedCls {
					t.Fatalf("gen%d 材料 %d：谓词不符 客户端槽 %d~%d·职业 %d·≥+%d，表内 %d~%d·%v·≥+%d",
						r.Gen, j, ns, hi, cls, np, mt.NeedSlot, wantHi, mt.NeedCls, mt.NeedPlus)
				}
			case mt.Gem != "":
				if !hasGem || gem != mt.ItemID {
					t.Fatalf("gen%d 宝石 %s：客户端 gem=%d(ok=%v)，表内解析 id=%d", r.Gen, mt.Gem, gem, hasGem, mt.ItemID)
				}
			default:
				if !hasItem || item != mt.ItemID {
					t.Fatalf("gen%d 装备件 %s：客户端 item=%d(ok=%v)，表内 id=%d", r.Gen, mt.Item, item, hasItem, mt.ItemID)
				}
			}
			rp, _ := gdNum(t, g, "rate_plus")
			if (rp > 0) != mt.RatePlus {
				t.Fatalf("gen%d 材料 %d：关键件标记不一致（客户端 %d）", r.Gen, j, rp)
			}
			of, has := gdStr(t, g, "on_fail")
			if !has {
				of = WingFailLose // 客户端只在表里显式写了才转，缺省同为 lose
			}
			if of != mt.OnFail {
				t.Fatalf("gen%d 材料 %d：on_fail 客户端 %q，表内 %q", r.Gen, j, of, mt.OnFail)
			}
		}

		// 语义钉子：Go 侧 RateAt/AbsorbAt 的算法就是 items2gd 里 wing_rate/wing_absorb 那两段镜像。
		// 数值键上面已逐条对过，这一段守的是"公式"——谁改了裁决函数而没同步转写模板，这里红。
		for k := 0; k <= 20; k++ {
			cli := r.RateBase
			if r.RatePlusBonus > 0 {
				cli += r.RatePlusBonus * k
			}
			if cli > r.RateMax {
				cli = r.RateMax
			}
			if cli != r.RateAt(k) {
				t.Fatalf("gen%d +%d：客户端算法 %d，服务端 RateAt %d（公式漂移）", r.Gen, k, cli, r.RateAt(k))
			}
			abs := r.DamageAbsorbBase + r.DamageAbsorbPerWingLev*k
			if abs > 80 {
				abs = 80
			}
			if abs != r.AbsorbAt(k) {
				t.Fatalf("gen%d 翼级 %d：客户端算法 %d，服务端 AbsorbAt %d（公式漂移）", r.Gen, k, abs, r.AbsorbAt(k))
			}
		}
	}
}
