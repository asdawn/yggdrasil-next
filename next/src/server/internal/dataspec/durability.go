// durability.go — P6 B6-3 耐久与修理（数值/02 §8 定稿 + config.toml [durability]）。
//
// 为什么耐久值得做：它把"装备"从一次性数值变成**持续金币回收阀**——挂机越久磨损越多，
// 修理费按件价线性折算，是内测经济里少见的自然消耗（对照 02 号 §6 回收阀那条待办）。
//
// 三条口径（与 enhance.toml 的旧 durability_rule 死串对应，本文件是它唯一的真实现）：
//   - 上限 = items.dur（基线） + 强化追加阶梯 PlusTier（对照 0.97k Item_CalculateMaxDurability 的
//     1/2/3/4 点分段，[直采结构·原创化]）。强化让耐久上限长高，损耗量不动 → 剩余自然变多。
//   - 存的是**已损耗点数**（0=完好），不是剩余量。三个理由：旧档没这个键=反序列化 0=完好，
//     不需要一次 schema 迁移；omitempty 让完好装备不多占存档字节；与 0.97k 客户端
//     iDurability 同义（那边也存损耗），对照研究时不会正反搞反。
//   - 归零 = 该件属性完全不计入面板（zero_stat_off），但不掉级、不销毁、不自动掉装（02 号 D6 基调"降惩罚"）。
package dataspec

import "fmt"

// DurPlusTier 强化追加耐久的**分段起点**：从 plus 起（到下一段起点之前）每 +1 级追加 gain 点。
// 分段不叠加——这正是 0.97k Item_CalculateMaxDurability 的形状（i<4→+1、i<9→+2、i<10→+3、else +4）。
type DurPlusTier struct {
	Plus int `toml:"plus"`
	Gain int `toml:"gain"`
}

// Durability 耐久规则（config.toml [durability]）。
type Durability struct {
	// WeaponWan/ArmorWan：万分比概率，每次"有效命中"roll 一点损耗。
	// 取 0 = 这一路关闭（运维总闸：全 0 等价于"没有耐久系统"，不必再加 enabled 键）。
	WeaponWan int `toml:"weapon_wan"` // 玩家一次命中（含技能每个受害者各 roll）武器 -1 的概率
	ArmorWan  int `toml:"armor_wan"`  // 玩家被一次命中：随机一件已穿防具 -1 的概率
	// ZeroStatOff：耐久耗尽的那件是否完全退出面板计算。false=只掉数值不失效（留给后续赛季调）。
	ZeroStatOff bool `toml:"zero_stat_off"`
	// 修理价 = 损耗点数 × items.price × RepairFullPct ÷ 100 ÷ 上限，再取 ≥ RepairMinGold。
	// 口径：整件修满 = 购买价的 RepairFullPct%。用件价做锚，高级装备修理自然更贵，
	// 不必再抄 0.97k 那条 "3×等级+需求等级" 的隐性曲线（那条把"贵不贵"和"强不强"解耦失败）。
	RepairFullPct int   `toml:"repair_full_pct"`
	RepairMinGold int64 `toml:"repair_min_gold"`
	// PlusTier：空=用 defaultDurPlusTiers（0.97k 阶梯）。写出来就以此为准（表是唯一权威）。
	PlusTier []DurPlusTier `toml:"plus_tier"`
}

// 首发定稿值（数值/02 §8）：0.6%/次出手、2.5%/次挨打、整件修满=件价 18%、单件地板 20 金。
const (
	defaultDurWeaponWan     = 60
	defaultDurArmorWan      = 250
	defaultDurRepairFullPct = 18
	defaultDurRepairMinGold = 20
	// DurCapU8 bag_delta 用 u8 传损耗点数（掌机带宽纪律）：上限必须 ≤255，载入期校验兜底。
	DurCapU8 = 255
)

// defaultDurPlusTiers = 0.97k Item_CalculateMaxDurability 的分段（i<4→+1, i<9→+2, i<10→+3, else +4），
// 写成"起点:增量"形式：+1~+4 每级 +1、+5~+8 每级 +2、+9 +3、+10 起每级 +4。
func defaultDurPlusTiers() []DurPlusTier {
	return []DurPlusTier{{1, 1}, {5, 2}, {9, 3}, {10, 4}}
}

// Normalize 回填缺省 + 校验（Load 内调用；返回 error = 拒表，不带病上线）。
func (d *Durability) Normalize() error {
	if d.WeaponWan < 0 || d.WeaponWan > 10000 {
		return fmt.Errorf("durability.weapon_wan %d out of 0..10000", d.WeaponWan)
	}
	if d.ArmorWan < 0 || d.ArmorWan > 10000 {
		return fmt.Errorf("durability.armor_wan %d out of 0..10000", d.ArmorWan)
	}
	if d.WeaponWan == 0 {
		d.WeaponWan = defaultDurWeaponWan
	}
	if d.ArmorWan == 0 {
		d.ArmorWan = defaultDurArmorWan
	}
	if d.RepairFullPct <= 0 {
		d.RepairFullPct = defaultDurRepairFullPct
	}
	if d.RepairFullPct > 100 {
		return fmt.Errorf("durability.repair_full_pct %d > 100", d.RepairFullPct)
	}
	if d.RepairMinGold <= 0 {
		d.RepairMinGold = defaultDurRepairMinGold
	}
	if len(d.PlusTier) == 0 {
		d.PlusTier = defaultDurPlusTiers()
	}
	prev := 0
	for i := range d.PlusTier {
		t := &d.PlusTier[i]
		if t.Plus <= prev || t.Plus < 1 || t.Plus > 15 {
			return fmt.Errorf("durability.plus_tier[%d] plus %d must be ascending in 1..15", i, t.Plus)
		}
		if t.Gain < 0 {
			return fmt.Errorf("durability.plus_tier[%d] gain %d < 0", i, t.Gain)
		}
		prev = t.Plus
	}
	return nil
}

// PlusGain 强化到 +plus 时追加的耐久上限（**分段累加，段间不重叠**；plus 越界按 0..15 夹）。
// 阶梯 {1,+1},{5,+2},{9,+3},{10,+4} → +4=+4、+8=+12、+9=+15、+15=+39。
// 写成"每段独立生效"而不是"每段一直往下叠"，是为了让 +15 的追加≈基线的 1/3：
// 叠加读法（段段互相累乘）会到 +82，等于把高级装的耐久变成另一套数值，u8 线路也紧。
func (d *Durability) PlusGain(plus int) int {
	if plus <= 0 {
		return 0
	}
	if plus > 15 {
		plus = 15
	}
	g := 0
	for i, t := range d.PlusTier {
		if plus < t.Plus {
			break // 表已校验升序，越段即可停
		}
		end := 15
		if i+1 < len(d.PlusTier) {
			end = d.PlusTier[i+1].Plus - 1
		}
		if plus < end {
			end = plus
		}
		g += (end - t.Plus + 1) * t.Gain
	}
	return g
}

// MaxDur 该件在 +plus 时的耐久上限（it=nil 或无 dur → 0=该件不参与耐久）。
func (d *Durability) MaxDur(it *Item, plus int) int {
	if it == nil || it.Dur <= 0 {
		return 0
	}
	return it.Dur + d.PlusGain(plus)
}

// RepairCost 修 lost 点损耗的费用（整件修满口径线性折算，下限地板价）。
// lost 会被夹到 [0, max]：存档里"损耗大于上限"（后续把 dur 改小过）不该把人按旧价多收。
func (d *Durability) RepairCost(it *Item, plus, lost int) int64 {
	mx := d.MaxDur(it, plus)
	if mx <= 0 || lost <= 0 || it.Price <= 0 {
		return 0
	}
	if lost > mx {
		lost = mx
	}
	cost := int64(lost) * it.Price * int64(d.RepairFullPct) / int64(100*mx)
	if cost < d.RepairMinGold {
		cost = d.RepairMinGold
	}
	return cost
}

// DefaultDurability 表缺席时的兜底（与 Normalize 的缺省一致，供无快照的竖切路径/测试复用）。
func DefaultDurability() Durability {
	d := Durability{}
	_ = d.Normalize()
	return d
}

// DurMax / RepairCost 快照级快捷：world 侧只拿 *Item 就能算，省掉每处判 nil 的重复。
func (s *Snapshot) DurMax(it *Item, plus int) int { return s.Config.Dur.MaxDur(it, plus) }

// RepairCost 快照级快捷（it=nil → 0）。
func (s *Snapshot) RepairCost(it *Item, plus, lost int) int64 {
	return s.Config.Dur.RepairCost(it, plus, lost)
}
