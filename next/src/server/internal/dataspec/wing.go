package dataspec

import "fmt"

// ---------- P6 B6-5：翅膀三代合成（enhance.toml [[wing]] + [wing_meta]，数值/02 §3、00 号 D7-C）----------
//
// 这批的存在理由是一句判据：**不留死表**。翅膀行过去只是文档（Go 连解析都没有），
// 现在每个键要么进裁决逻辑、要么在载入期把表炸掉，没有第三条路。
// 三条口径：
//  1. 翅膀**只能合成，不能买、不能掉**：out 件不上货架、不进掉落池（校验拦住），
//     这是"大翅膀是身份载体"的唯一闸门——一旦被标价，它就从荣誉变成商品。
//  2. 翅膀**没有耐久**（不吃磨损、不进修理清单），但**可以上强化台**：
//     翼级 = 强化等级，[wing_meta] 的两条 per_wing_lev 系数因此有真身。
//  3. 材料分两类：指名件（gem/item，按 id 扣 n 个）与**谓词件**（need_slot/need_plus，
//     如"本职业 +9 武器"——它没有 item id，写成 key 就是一张假材料表）。

// SlotWing 装备槽 7（翅膀）。与 items.toml 注释、proto bag_delta 同源，别在别处写裸 7。
const SlotWing = 7

// 材料在合成失败时的处置（[[wing]].materials[].on_fail）。
const (
	WingFailLose   = "lose"   // 缺省：该件消失（原版口径）
	WingFailKeep   = "keep"   // 原样保留（1 代失败保武器）
	WingFailReset0 = "reset0" // 保留但强化等级归 0（2 代失败：1 代翅膀回 +0）
	WingFailDown2  = "down2"  // 保留但强化等级 −2（3 代失败：2 代翅膀掉两级）
)

// WingMat 一条材料需求。gem/item（指名件）与 need_slot（谓词件）**互斥**，同填拒表：
// 裁决时不知道该按 id 找人还是按条件找人，两条都扣一次就是吞装备。
type WingMat struct {
	Gem  string // 指名的材料 key（与 enhance 表同口径：先直配 key，再退 gem_ 前缀）
	Item string // 指名的装备件 key（上一代翅膀走这条）
	N    int    // 消耗数量（谓词件恒 1，>1 拒表）

	NeedSlot   int  `toml:"need_slot"`    // 谓词件：装备槽下界（1=武器）
	NeedSlotHi int  `toml:"need_slot_hi"` // 谓词件：装备槽上界（缺省=need_slot）
	NeedCls    bool `toml:"need_cls"`     // 谓词件：须是穿戴者本职业件
	NeedPlus   int  `toml:"need_plus"`    // 谓词件：强化等级下界

	RatePlus bool   `toml:"rate_plus"` // 关键件：成功率随它的 +N 上浮（一行最多一个）
	OnFail   string `toml:"on_fail"`   // 失败处置，缺省 lose

	ItemID   int    `toml:"-"` // 载入期解析（指名件>0；谓词件=0）
	ItemName string `toml:"-"` // 载入期解析：账单/面板文案里的展示名（谓词件为空）
}

// NameHint 指名件的展示名（缺省时退回表里写的 key，再退回 gem 名——文案永远不该是空串）。
func (m *WingMat) NameHint() string {
	if m.ItemName != "" {
		return m.ItemName
	}
	if m.Item != "" {
		return m.Item
	}
	return m.Gem
}

// WingRow 一代翅膀的配方（[[wing]]）。
type WingRow struct {
	Gen           int // 代数 1..9，唯一且从 1 起连续
	Name          string
	Out           string // 产出件的 items.key（slot 必须=7，且只能被一代引用）
	Materials     []WingMat
	RateBase      int `toml:"rate_base"`
	RateMax       int `toml:"rate_max"`
	RatePlusBonus int `toml:"rate_plus_bonus"` // 关键件每 +1 级加的百分点（0=固定率）
	Season        int `toml:"season"`          // 与 [[enhance]].season 同义：>config.season 即赛季锁
	WearLevel     int `toml:"wear_level"`      // 注入 out 件的 level（穿戴门槛的唯一源）

	DamageAbsorbBase       int `toml:"damage_absorb_base"`         // 注入 out 件：吸收%（3 代独享）
	DamageAbsorbPerWingLev int `toml:"damage_absorb_per_wing_lev"` // 每翼级追加的吸收%

	OutItemID int `toml:"-"` // 载入期解析
}

// WingMeta [wing_meta]：三代通用的属性帧，注入各代 out 件（面板 = 基础 + 系数×翼级）。
type WingMeta struct {
	DefenseBase       int `toml:"defense_base"`
	DefensePerWingLev int `toml:"defense_per_wing_lev"`
	AttackBase        int `toml:"attack_base"`
	AttackPerWingLev  int `toml:"attack_per_wing_lev"`
	WingPlusCap       int `toml:"wing_plus_cap"` // 翼级上限（缺省 15=与装备同 ladder）
}

// WingPlusCap 翼级上限（表没写=跟装备一样到 +15）。
func (e *Enhances) WingPlusCap() int {
	if e.WingMeta.WingPlusCap > 0 {
		return e.WingMeta.WingPlusCap
	}
	return 15
}

// AbsorbAt 翼级 lev 的伤害吸收百分比（夹 80：留 20% 给"照样会被打死"这件事）。
func (r *WingRow) AbsorbAt(lev int) int {
	if lev < 0 {
		lev = 0
	}
	a := r.DamageAbsorbBase + r.DamageAbsorbPerWingLev*lev
	if a > 80 {
		a = 80
	}
	return a
}

// RateAt 关键件在 +keyPlus 时的实际成功率（百分数）。
// 夹上界是表纪律：rate_max 写 85 就不许因为堆强化摸到 100——"必成的赌"没有赌。
func (r *WingRow) RateAt(keyPlus int) int {
	if keyPlus < 0 {
		keyPlus = 0
	}
	n := r.RateBase
	if r.RatePlusBonus > 0 {
		n += r.RatePlusBonus * keyPlus
	}
	if n > r.RateMax {
		n = r.RateMax
	}
	return n
}

// KeyMat 关键件下标（没有则 -1）。
func (r *WingRow) KeyMat() int {
	for i := range r.Materials {
		if r.Materials[i].RatePlus {
			return i
		}
	}
	return -1
}

// IsEquip 该材料是否装备件（谓词件或指名装备），决定它能不能带"保全"语义。
func (m *WingMat) IsEquip() bool {
	return m.NeedSlot > 0 || m.Item != ""
}

// MatchCell 一格背包内容是否满足这条材料。itemSlot/itemCls 取自 items 表，plus 取自该格。
// 数量由调用方在整包上凑（本函数只管"这一格算不算数"）。
func (m *WingMat) MatchItem(itemID, itemSlot, itemCls, plus, cls int) bool {
	if m.NeedSlot > 0 {
		hi := m.NeedSlotHi
		if hi == 0 {
			hi = m.NeedSlot
		}
		if itemSlot < m.NeedSlot || itemSlot > hi {
			return false
		}
		if m.NeedCls && itemCls != 0 && itemCls != cls {
			return false
		}
		return plus >= m.NeedPlus
	}
	return m.ItemID != 0 && itemID == m.ItemID
}

func findItemByID(in *Items, id int) *Item {
	for i := range in.Item {
		if in.Item[i].ID == id {
			return &in.Item[i]
		}
	}
	return nil
}

// validateWings 解析 + 注入 + 拦笔误。必须在 items/enhance 校验之后调用（要用 items、shops、drops）。
func validateWings(w *Enhances, items *Items, shops *Shops, drops *Drops) error {
	m := &w.WingMeta
	if m.DefenseBase <= 0 && m.AttackBase <= 0 {
		return fmt.Errorf("wing_meta has no stats (defense_base=%d attack_base=%d)", m.DefenseBase, m.AttackBase)
	}
	if m.DefensePerWingLev < 0 || m.AttackPerWingLev < 0 {
		return fmt.Errorf("wing_meta negative per-level coefficient")
	}
	if m.WingPlusCap < 0 || m.WingPlusCap > 15 {
		return fmt.Errorf("wing_meta bad wing_plus_cap %d (0=沿用 15，上限 15)", m.WingPlusCap)
	}
	seenOut := map[string]int{}
	for i := range w.Wing {
		r := &w.Wing[i]
		if r.Gen < 1 || r.Gen > 9 {
			return fmt.Errorf("wing bad gen %d", r.Gen)
		}
		if i == 0 {
			if r.Gen != 1 {
				return fmt.Errorf("wing 首行 gen=%d（代数就是配方链的引用序，从 1 起）", r.Gen)
			}
		} else if r.Gen != w.Wing[i-1].Gen+1 {
			return fmt.Errorf("wing gen 不连续（%d 之后是 %d）", w.Wing[i-1].Gen, r.Gen)
		}
		if r.Name == "" || r.Out == "" {
			return fmt.Errorf("wing gen %d needs name and out", r.Gen)
		}
		if _, ok := seenOut[r.Out]; ok {
			return fmt.Errorf("duplicate wing out %s", r.Out)
		}
		seenOut[r.Out] = r.Gen
		it := findItemByKey(items, r.Out)
		if it == nil {
			return fmt.Errorf("wing gen %d out %q not in items.toml", r.Gen, r.Out)
		}
		if it.Slot != SlotWing {
			return fmt.Errorf("wing out %s must use slot %d, got %d", r.Out, SlotWing, it.Slot)
		}
		if it.Level != 0 && it.Level != r.WearLevel {
			return fmt.Errorf("wing out %s carries level %d but [[wing]].wear_level is %d（翅膀需求等级只许写一次）",
				r.Out, it.Level, r.WearLevel)
		}
		if r.Season < 1 || r.Season > 3 {
			return fmt.Errorf("wing gen %d bad season %d (1..3)", r.Gen, r.Season)
		}
		if r.WearLevel < 1 || r.WearLevel > 255 {
			return fmt.Errorf("wing gen %d bad wear_level %d (1..255)", r.Gen, r.WearLevel)
		}
		if r.RateBase < 1 || r.RateBase > 100 {
			return fmt.Errorf("wing gen %d bad rate_base %d", r.Gen, r.RateBase)
		}
		if r.RateMax < r.RateBase || r.RateMax > 100 {
			return fmt.Errorf("wing gen %d bad rate_max %d (>= rate_base %d, <=100)", r.Gen, r.RateMax, r.RateBase)
		}
		if r.RatePlusBonus < 0 {
			return fmt.Errorf("wing gen %d negative rate_plus_bonus", r.Gen)
		}
		key := r.KeyMat()
		if key >= 0 {
			n := 0
			for j := range r.Materials {
				if r.Materials[j].RatePlus {
					n++
				}
			}
			if n > 1 {
				return fmt.Errorf("wing gen %d 有 %d 个 rate_plus 关键件（成功率只能跟一件走）", r.Gen, n)
			}
		}
		if r.RatePlusBonus > 0 {
			if key < 0 {
				return fmt.Errorf("wing gen %d sets rate_plus_bonus but no material has rate_plus", r.Gen)
			}
			if r.RateMax == r.RateBase {
				return fmt.Errorf("wing gen %d rate_plus_bonus>0 但 rate_max==rate_base（上浮永远吃不到 = 笔误）", r.Gen)
			}
		} else if key >= 0 {
			return fmt.Errorf("wing gen %d marks rate_plus 但 rate_plus_bonus=0", r.Gen)
		}
		if len(r.Materials) == 0 {
			return fmt.Errorf("wing gen %d has no materials", r.Gen)
		}
		if r.Gen > 1 {
			// 代数>1 必须吃掉上一代翅膀：否则这条链断了，不投入也能出下一代
			prev := &w.Wing[i-1]
			link := false
			for j := range r.Materials {
				if r.Materials[j].Item == prev.Out {
					link = true
				}
			}
			if !link {
				return fmt.Errorf("wing gen %d 必须消耗上一代的 %s", r.Gen, prev.Out)
			}
		}
		for j := range r.Materials {
			mt := &r.Materials[j]
			named := mt.Gem != "" || mt.Item != ""
			pred := mt.NeedSlot > 0
			if named == pred {
				return fmt.Errorf("wing gen %d material %d: gem/item 与 need_slot 只能二选一", r.Gen, j)
			}
			if mt.N < 1 {
				mt.N = 1
			}
			if mt.NeedCls && !pred {
				return fmt.Errorf("wing gen %d material %d: need_cls 只对谓词件有意义", r.Gen, j)
			}
			if mt.NeedPlus < 0 {
				return fmt.Errorf("wing gen %d material %d negative need_plus", r.Gen, j)
			}
			if mt.NeedSlotHi != 0 && mt.NeedSlotHi < mt.NeedSlot {
				return fmt.Errorf("wing gen %d material %d need_slot_hi < need_slot", r.Gen, j)
			}
			if pred && (mt.NeedSlot == SlotWing || mt.NeedSlotHi == SlotWing) {
				return fmt.Errorf("wing gen %d material %d 拿翅膀当谓词件（翅膀要写明 item，指哪一代就写哪一代）", r.Gen, j)
			}
			if mt.RatePlus && !mt.IsEquip() {
				return fmt.Errorf("wing gen %d material %d: rate_plus 得落在装备件上（宝石没有强化等级）", r.Gen, j)
			}
			switch mt.OnFail {
			case "":
				mt.OnFail = WingFailLose
			case WingFailLose, WingFailKeep, WingFailReset0, WingFailDown2:
			default:
				return fmt.Errorf("wing gen %d material %d bad on_fail %q", r.Gen, j, mt.OnFail)
			}
			if mt.OnFail != WingFailLose && !mt.IsEquip() {
				return fmt.Errorf("wing gen %d material %d: %s 只适用于装备件（宝石失败还保着=没有代价）", r.Gen, j, mt.OnFail)
			}
			if mt.OnFail != WingFailLose && mt.N > 1 {
				return fmt.Errorf("wing gen %d material %d: 保全语义只能对单件（n>1 说不清保哪一件）", r.Gen, j)
			}
			if pred {
				continue
			}
			id := 0
			if mt.Gem != "" {
				id = gemItemID(items, mt.Gem)
			} else if o := findItemByKey(items, mt.Item); o != nil {
				id = o.ID
			}
			if id == 0 {
				return fmt.Errorf("wing gen %d material %q unknown", r.Gen, mt.Gem+mt.Item)
			}
			if mt.Item != "" {
				if o := findItemByID(items, id); o == nil || o.Slot < 1 {
					return fmt.Errorf("wing gen %d material item %q 不是装备", r.Gen, mt.Item)
				}
			}
			mt.ItemID = id
			if o := findItemByID(items, id); o != nil {
				mt.ItemName = o.Name
				if mt.ItemName == "" {
					mt.ItemName = o.Key
				}
			}
		}
		if r.DamageAbsorbBase < 0 || r.DamageAbsorbPerWingLev < 0 {
			return fmt.Errorf("wing gen %d negative absorb", r.Gen)
		}
		// 注意不能用 AbsorbAt()：它自带 clamp，"表写超了"会被夹成正好合规 → 这条校验永远不响。
		if a := r.DamageAbsorbBase + r.DamageAbsorbPerWingLev*w.WingPlusCap(); a > 80 {
			return fmt.Errorf("wing gen %d absorb %d+%d×lev=%d 超 80%%（翅膀不该把人做成无敌）",
				r.Gen, r.DamageAbsorbBase, r.DamageAbsorbPerWingLev, a)
		}
		r.OutItemID = it.ID
		// 注入：out 件的穿戴门槛与面板数值全部来自本行 + [wing_meta]（items.toml 里只写身份）
		it.Level = r.WearLevel
		it.Def = m.DefenseBase
		it.PlusDef = m.DefensePerWingLev
		it.DmgMin = m.AttackBase
		it.DmgMax = m.AttackBase
		it.PlusAtk = m.AttackPerWingLev
		it.Absorb = r.DamageAbsorbBase
		it.AbsorbPerLev = r.DamageAbsorbPerWingLev
	}
	// 唯一获取通道：翅膀不上货架、不进掉落（合成是它存在的全部理由）
	for _, sh := range shops.Shop {
		for _, key := range sh.Items {
			if _, ok := seenOut[key]; ok {
				return fmt.Errorf("wing %s 出现在货架 %s（翅膀只能合成）", key, sh.Npc)
			}
		}
	}
	for _, roll := range drops.Roll {
		if _, ok := seenOut[roll.Key]; ok {
			return fmt.Errorf("wing %s 出现在掉落池（翅膀只能合成）", roll.Key)
		}
	}
	// 每个指名材料都得真能弄到手：货架在卖 / 掉落有行 / 是上一代翅膀的产出
	for i := range w.Wing {
		r := &w.Wing[i]
		for j := range r.Materials {
			mt := &r.Materials[j]
			if mt.NeedSlot > 0 {
				continue
			}
			it := findItemByID(items, mt.ItemID)
			if it == nil {
				continue // 上面已拦
			}
			if _, ok := seenOut[it.Key]; ok {
				continue // 上一代翅膀：由前一代配方产出
			}
			if !materialObtainable(it, shops, drops) {
				return fmt.Errorf("wing gen %d material %s 既不上货架也不掉落（配方永远凑不齐 = 死表）", r.Gen, it.Key)
			}
		}
	}
	// 代数越高越晚开、越难穿（赛季锁的代照样解析+进菜单灰显，所以这里只拦自相矛盾）
	for i := 1; i < len(w.Wing); i++ {
		if w.Wing[i].WearLevel <= w.Wing[i-1].WearLevel {
			return fmt.Errorf("wing gen %d wear_level %d 必须高于上一代 %d",
				w.Wing[i].Gen, w.Wing[i].WearLevel, w.Wing[i-1].WearLevel)
		}
		if w.Wing[i].Season < w.Wing[i-1].Season {
			return fmt.Errorf("wing gen %d season %d 早于上一代 %d（代数越高越晚开）",
				w.Wing[i].Gen, w.Wing[i].Season, w.Wing[i-1].Season)
		}
	}
	return nil
}

// materialObtainable 材料能否通过常规途径获得：任一货架在卖，或掉落池有行（含精英/Boss 列）。
func materialObtainable(it *Item, shops *Shops, drops *Drops) bool {
	for _, sh := range shops.Shop {
		for _, key := range sh.Items {
			if key == it.Key {
				return true
			}
		}
	}
	for _, roll := range drops.Roll {
		if roll.Key == it.Key {
			return true
		}
	}
	return false
}

// WingByGen 指定代数的配方（nil=表里没有这一代）。
func (s *Snapshot) WingByGen(gen int) *WingRow {
	for i := range s.Enhance.Wing {
		if s.Enhance.Wing[i].Gen == gen {
			return &s.Enhance.Wing[i]
		}
	}
	return nil
}

// WingRows 全部配方（NPC 面板按代数序下发）。
func (s *Snapshot) WingRows() []*WingRow {
	out := make([]*WingRow, 0, len(s.Enhance.Wing))
	for i := range s.Enhance.Wing {
		out = append(out, &s.Enhance.Wing[i])
	}
	return out
}

// WingOpen 该代在当前赛季是否开放（与 +12~+15 强化档共用 config.season 闸门）。
func (s *Snapshot) WingOpen(r *WingRow) bool {
	return r != nil && r.Season <= s.Config.Season
}

// IsWingItem 槽 7 的件（翅膀）：强化台允许上钳，耐久/修理/掉落池不允许。
func IsWingItem(it *Item) bool {
	return it != nil && it.Slot == SlotWing
}
