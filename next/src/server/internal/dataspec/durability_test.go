// durability_test.go — P6 B6-3 耐久：表侧数值锚 + 跨语言对账。
//
// 两类事故要拦住：
//
//	① 表本身算穿——耐久上限走 u8 线路（bag_delta.dur），一旦 dur 基线 + 强化阶梯 >255，
//	   客户端读到的就是回绕后的怪数字（"耐久 3 点"其实是 259）。载入期必须拒表。
//	② 转表脚本没跑——items_data.gd 的 DUR 阶梯/单件 dur 与服务端不一致时，玩家看到
//	   "剩余 40/60"，服务端却按 76 的上限判"还没坏"。TestB63ClientDurabilityMatchesServer
//	   读的是**生成物**里的数字（不是 config.toml），两边同源就永远红不了，那样等于没锚。
package dataspec

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"testing"

	"reliquia/server/internal/testrepo"
)

// durFixture 手工造的样例规则（不依赖仓库数值，专测阶梯/夹取/地板价语义）。
func durFixture(weaponWan, fullPct int, minGold int64) Durability {
	d := Durability{WeaponWan: weaponWan, ArmorWan: 250, ZeroStatOff: true,
		RepairFullPct: fullPct, RepairMinGold: minGold}
	if err := d.Normalize(); err != nil {
		panic(err)
	}
	return d
}

func TestB63PlusGainLadder(t *testing.T) {
	d := durFixture(60, 18, 20)
	// 缺省阶梯 = 0.97k 的分段（段间不重叠）：+1~+4 每级 +1、+5~+8 每级 +2、+9 +3、+10 起每级 +4。
	want := map[int]int{0: 0, 1: 1, 4: 4, 5: 6, 8: 12, 9: 15, 10: 19, 15: 39}
	for plus, w := range want {
		if got := d.PlusGain(plus); got != w {
			t.Errorf("PlusGain(%d) = %d, want %d", plus, got, w)
		}
	}
	// 越界夹取：负数=无追加，>15 按 15 算（强化上限的 season 闸门也挡在 15）。
	if d.PlusGain(-3) != 0 || d.PlusGain(99) != d.PlusGain(15) {
		t.Error("PlusGain 未夹到 0..15")
	}
	it := &Item{Dur: 60, Price: 1000}
	if d.MaxDur(it, 0) != 60 || d.MaxDur(it, 4) != 64 || d.MaxDur(it, 15) != 99 {
		t.Errorf("MaxDur = %d/%d/%d, want 60/64/99", d.MaxDur(it, 0), d.MaxDur(it, 4), d.MaxDur(it, 15))
	}
	// 无耐久件（材料/书）与 nil 一律 0，不进入后续任何 roll。
	if d.MaxDur(&Item{Price: 100}, 9) != 0 || d.MaxDur(nil, 9) != 0 {
		t.Error("dur=0/nil 应视为不参与耐久")
	}
}

func TestB63RepairCost(t *testing.T) {
	d := durFixture(60, 18, 20)
	it := &Item{Dur: 100, Price: 10000} // 整件修满 = 10000×18% = 1800
	if got := d.RepairCost(it, 0, 100); got != 1800 {
		t.Errorf("整件修满 %d, want 1800", got)
	}
	if got := d.RepairCost(it, 0, 50); got != 900 {
		t.Errorf("半件 %d, want 900（线性折算）", got)
	}
	if got := d.RepairCost(it, 0, 1); got != 20 {
		t.Errorf("1 点损耗 %d, want 地板价 20（低级件不该白修，也不该被 1 金羞辱）", got)
	}
	// 强化把上限抬高，同样损耗点数更便宜（修的是"比例"，与 02 号 §8 口径一致）。
	if d.RepairCost(it, 15, 100) >= d.RepairCost(it, 0, 100) {
		t.Error("+15 后同样 100 点损耗不该更贵")
	}
	// 坏档保护：lost 超上限按上限收（不因表被调低而多扣），lost<=0 或无价件不收钱。
	if d.RepairCost(it, 0, 9999) != 1800 {
		t.Errorf("lost 超上限未夹：收 %d", d.RepairCost(it, 0, 9999))
	}
	if d.RepairCost(it, 0, 0) != 0 || d.RepairCost(&Item{Dur: 100}, 0, 10) != 0 {
		t.Error("零损耗/零价件应返回 0（修理流程不参与）")
	}
}

func TestB63NormalizeRejects(t *testing.T) {
	bad := []struct {
		name string
		mut  func(*Durability)
	}{
		{"wan 越界", func(d *Durability) { d.WeaponWan = 20000 }},
		{"armor 负", func(d *Durability) { d.ArmorWan = -1 }},
		{"full_pct 超 100", func(d *Durability) { d.RepairFullPct = 120 }},
		{"阶梯非递增", func(d *Durability) { d.PlusTier = []DurPlusTier{{5, 2}, {1, 1}} }},
		{"阶梯起点为 0", func(d *Durability) { d.PlusTier = []DurPlusTier{{0, 1}} }},
		{"阶梯负增量", func(d *Durability) { d.PlusTier = []DurPlusTier{{1, -3}} }},
	}
	for _, tc := range bad {
		d := durFixture(60, 18, 20)
		tc.mut(&d)
		if err := d.Normalize(); err == nil {
			t.Errorf("%s：应拒表却通过", tc.name)
		}
	}
	// 键全缺（运维没写 [durability]）必须回落首发定稿值：
	// 静默变成"耐久 0/概率 0"比拒表更难查。
	d := Durability{}
	if err := d.Normalize(); err != nil {
		t.Fatal(err)
	}
	if d.WeaponWan != defaultDurWeaponWan || d.ArmorWan != defaultDurArmorWan ||
		d.RepairFullPct != defaultDurRepairFullPct || d.RepairMinGold != defaultDurRepairMinGold ||
		len(d.PlusTier) != 4 {
		t.Fatalf("缺省未回填：%+v", d)
	}
}

// repoSnap 载入仓库真表（Store 载入很便宜，不在测试间缓存）。
func repoSnap(t *testing.T) *Snapshot {
	t.Helper()
	var s Store
	if err := s.Load(filepath.Join(repoRoot(t), "settings", "dataspec")); err != nil {
		t.Fatalf("load: %v", err)
	}
	return s.Get()
}

func TestB63RealTablesDurability(t *testing.T) {
	snap := repoSnap(t)
	d := snap.Config.Dur
	if d.WeaponWan != 60 || d.ArmorWan != 250 || !d.ZeroStatOff || d.RepairFullPct != 18 || d.RepairMinGold != 20 {
		t.Fatalf("[durability] 与数值/02 §8 定稿不符：%+v", d)
	}
	nDur, nEquip := 0, 0
	bySlot := map[int][]*Item{}
	for i := range snap.Items.Item {
		it := &snap.Items.Item[i]
		if it.Slot >= 1 && it.Slot <= 6 {
			nEquip++
			bySlot[it.Slot] = append(bySlot[it.Slot], it)
			if it.Dur <= 0 {
				t.Errorf("%s（槽 %d）没配 dur：穿戴件必须吃耐久", it.Key, it.Slot)
			}
			if mx := d.MaxDur(it, 15); mx > DurCapU8 {
				t.Errorf("%s +15 上限 %d > %d（u8 线路会回绕）", it.Key, mx, DurCapU8)
			}
			if it.Price <= 0 {
				t.Errorf("%s 无售价：修理价没有锚（02 号 §8 用件价折算）", it.Key)
			}
			// 30min 判据的下限：磨损率 0.6%/次，基线太低会变成"挂机半小时直接报废"。
			if it.Dur < 30 {
				t.Errorf("%s dur=%d 太低，挂机半小时直接报废", it.Key, it.Dur)
			}
		} else if it.Dur > 0 {
			t.Errorf("%s（槽 %d）配了 dur：材料/书不参与耐久", it.Key, it.Slot)
		}
		if it.Dur > 0 {
			nDur++
		}
		if it.Slot == 7 && it.Dur > 0 {
			t.Errorf("翅膀 %s 配了 dur（预留槽，本轮耐久线不覆盖）", it.Key)
		}
	}
	if nDur == 0 || nDur != nEquip {
		t.Fatalf("dur 覆盖 %d 件，装备槽件 %d 件——应一一对应", nDur, nEquip)
	}
	// 同槽内按等级升序，基线耐久不得倒退（否则"高级装更不耐磨"的反直觉表混进来了）。
	for slot, list := range bySlot {
		sort.SliceStable(list, func(a, b int) bool { return list[a].Level < list[b].Level })
		for i := 1; i < len(list); i++ {
			if list[i].Dur < list[i-1].Dur {
				t.Errorf("槽 %d：%s(L%d,dur%d) 比 %s(L%d,dur%d) 更不耐磨",
					slot, list[i].Key, list[i].Level, list[i].Dur, list[i-1].Key, list[i-1].Level, list[i-1].Dur)
			}
		}
	}
}

var (
	gdItemRow = regexp.MustCompile(`(?m)^\s+(\d+): \{(.*)\},\s*$`)
	gdKV      = regexp.MustCompile(`([a-z_]+)=(\d+)`)
	gdDurLine = regexp.MustCompile(`(?m)^const DUR := \{(.*)\}$`)
	gdTierDef = regexp.MustCompile(`(?m)^const DUR_PLUS_TIER := \[(.*)\]`)
	gdTierRow = regexp.MustCompile(`\[\s*(\d+)\s*,\s*(\d+)\s*\]`)
)

// TestB63ClientDurabilityMatchesServer 跨语言对账（同 gen/errors_test.go 的纪律）：
// 读 godot/items_data.gd 的生成物，用表里的阶梯复现客户端 dur_max/repair_cost，
// 与服务端实现逐件比对。改表忘跑 items2gd → 这里红。
func TestB63ClientDurabilityMatchesServer(t *testing.T) {
	p := filepath.Join(testrepo.Client(t), "src", "godot", "items_data.gd")
	src, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("读客户端耐久表失败（items_data.gd 未生成？）: %v", err)
	}
	text := string(src)

	dBlock := gdDurLine.FindStringSubmatch(text)
	if dBlock == nil {
		t.Fatal("items_data.gd 里没有 const DUR：跑 node tools/godot/items2gd.mjs")
	}
	cd := map[string]int{}
	for _, m := range gdKV.FindAllStringSubmatch(dBlock[1], -1) {
		cd[m[1]], _ = strconv.Atoi(m[2])
	}
	for _, k := range []string{"weapon_wan", "armor_wan", "zero_stat_off", "repair_full_pct", "repair_min_gold"} {
		if _, ok := cd[k]; !ok {
			t.Fatalf("客户端 DUR 缺键 %s", k)
		}
	}
	tBlock := gdTierDef.FindStringSubmatch(text)
	if tBlock == nil {
		t.Fatal("items_data.gd 里没有 const DUR_PLUS_TIER")
	}
	var cTiers [][2]int
	for _, m := range gdTierRow.FindAllStringSubmatch(tBlock[1], -1) {
		a, _ := strconv.Atoi(m[1])
		b, _ := strconv.Atoi(m[2])
		cTiers = append(cTiers, [2]int{a, b})
	}
	cGain := func(plus int) int { // 客户端 dur_gain 的等价实现（clampi(plus,0,15) + 分段累加，段间不重叠）
		p := plus
		if p > 15 {
			p = 15
		}
		g := 0
		for i, tc := range cTiers {
			if p < tc[0] {
				break
			}
			end := 15
			if i+1 < len(cTiers) {
				end = cTiers[i+1][0] - 1
			}
			if p < end {
				end = p
			}
			g += (end - tc[0] + 1) * tc[1]
		}
		return g
	}

	client := map[int]struct{ dur, price int }{}
	for _, m := range gdItemRow.FindAllStringSubmatch(text, -1) {
		id, _ := strconv.Atoi(m[1])
		var dur, price int
		for _, kv := range gdKV.FindAllStringSubmatch(m[2], -1) {
			n, _ := strconv.Atoi(kv[2])
			switch kv[1] {
			case "dur":
				dur = n
			case "price":
				price = n
			}
		}
		client[id] = struct{ dur, price int }{dur, price}
	}
	if len(client) == 0 {
		t.Fatal("ITEMS 行没解析到（转表格式变了？）")
	}

	snap := repoSnap(t)
	s := snap.Config.Dur
	if cd["weapon_wan"] != s.WeaponWan || cd["armor_wan"] != s.ArmorWan ||
		cd["repair_full_pct"] != s.RepairFullPct || cd["repair_min_gold"] != int(s.RepairMinGold) {
		t.Fatalf("客户端 DUR 规则与 [durability] 不符：%v vs %+v（跑 node tools/godot/items2gd.mjs）", cd, s)
	}
	if (cd["zero_stat_off"] != 0) != s.ZeroStatOff {
		t.Fatalf("zero_stat_off 两端不一致：客户端 %d 服务端 %v", cd["zero_stat_off"], s.ZeroStatOff)
	}
	if len(cTiers) != len(s.PlusTier) {
		t.Fatalf("阶梯条数 %d vs %d", len(cTiers), len(s.PlusTier))
	}
	for i, tc := range cTiers {
		if tc[0] != s.PlusTier[i].Plus || tc[1] != s.PlusTier[i].Gain {
			t.Fatalf("阶梯[%d] 客户端 [%d,%d] 服务端 %+v", i, tc[0], tc[1], s.PlusTier[i])
		}
	}

	checked, costs, durItems := 0, 0, 0
	for i := range snap.Items.Item {
		it := &snap.Items.Item[i]
		c, ok := client[it.ID]
		if !ok {
			t.Fatalf("items_data.gd 没有 id %d（%s）", it.ID, it.Key)
		}
		if c.dur != it.Dur || int64(c.price) != it.Price {
			t.Fatalf("%s：客户端 dur=%d price=%d，表内 dur=%d price=%d（转表过期，跑 items2gd）",
				it.Key, c.dur, c.price, it.Dur, it.Price)
		}
		if it.Dur <= 0 {
			continue
		}
		durItems++
		for plus := 0; plus <= 15; plus++ {
			want := it.Dur + cGain(plus)
			if got := s.MaxDur(it, plus); got != want {
				t.Fatalf("%s +%d：客户端上限 %d，服务端 %d——剩余/上限显示会与归零裁决打架", it.Key, plus, want, got)
			}
			checked++
		}
		if it.Price <= 0 {
			continue
		}
		mx := s.MaxDur(it, 5)
		for _, lost := range []int{1, mx / 2, mx, mx + 7} {
			cost := int(s.RepairCost(it, 5, lost))
			// 客户端 repair_cost 用 float 除法再 int() 截断：允许比整除低 1（浮点边界），
			// 但地板价与"收不收钱"必须一致，否则面板预估会把人骗到铁匠面前。
			l := lost
			if l > mx {
				l = mx
			}
			num := float64(l) * float64(it.Price) * float64(s.RepairFullPct)
			est := int(num / float64(100*mx))
			if est < int(s.RepairMinGold) {
				est = int(s.RepairMinGold)
			}
			if est > cost || cost-est > 1 {
				t.Errorf("%s +5 损耗 %d：客户端预估 %d，服务端实收 %d", it.Key, lost, est, cost)
			}
			costs++
		}
	}
	if durItems < 32 || checked < durItems*16 || costs < durItems*4 {
		t.Fatalf("覆盖不足：有耐久件 %d、上限比对 %d 次、花费比对 %d 次", durItems, checked, costs)
	}
}
