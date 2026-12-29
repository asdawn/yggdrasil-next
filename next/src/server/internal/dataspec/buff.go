// buff.go — P6 B6-4 消耗品与临时增益（数值/01 §2 战吼档 + config.toml [buff]）。
//
// 为什么和药水一起做：药水是"瞬发数值"，增益是"带时长的数值"，两者共用同一条
// **使用通道**（bag_op op=4）和同一份 recalc 加成入口。分开做会写出两套闸门
// （一套冷却、一套过期），合并后只有一条：消耗 → 结算 → 有时长就进加成栈。
//
// 三条口径：
//   - 增益是**加算**（atk/def/spd 各一档），不是乘法——面板要能在 F1 里被玩家口算验证，
//     乘区一上"我攻怎么对不上"就再也说不清（02 号 §7 降惩罚基调也要求可预期）。
//   - 同一来源（同一 items.id）再触发 = **刷新时长不叠层**；不同来源各占一格，满格回 err39。
//   - 时长是**服务端权威**：客户端只画剩余秒，到期由服务端推 remain_ms=0 收尾。
//     本地倒计时只做视觉，不做判定（B6-2 的 skill_cd 同构，别再发明第二套）。
package dataspec

import "fmt"

// BuffKind 临时增益类型（表 / 存档 / 线上三处同值，别在别处再造枚举）。
const (
	BuffNone uint8 = 0
	BuffAtk  uint8 = 1 // 攻击上下限各 +val（点）
	BuffDef  uint8 = 2 // 防御 +val（点）
	BuffSpd  uint8 = 3 // 攻速 AS +val（点，走 attackRate 同一条式子）

	// MaxBuffKind 当前支持的增益类型数（校验用）。加类型要同步客户端 F1 行文案。
	MaxBuffKind = 3
	// MaxBuffs 固定数组长度（与 MaxSkillSlots 同思路：不开动态，存档/线上一眼看得懂上限）。
	MaxBuffs = 8
)

// BuffKindName 给 GM 输出与审计流水用（表意一致，别在 UI 里另写一套名）。
func BuffKindName(k uint8) string {
	switch k {
	case BuffAtk:
		return "攻击"
	case BuffDef:
		return "防御"
	case BuffSpd:
		return "攻速"
	}
	return "未知"
}

// BuffRule 增益与消耗品的全局规则（config.toml [buff]）。
type BuffRule struct {
	// MaxSlots 同时生效的增益条数（不同来源各占一格）。满则新增益回 err39，
	// 玩家自己等或先补同种类（同来源会刷新，不会挤位）。
	MaxSlots int `toml:"max_slots"`
	// PotionCdMs **所有**消耗品共用的使用冷却（防连饮回满——0.97k 药水有独立的
	// iPotionEx 时间戳，这里一条闸门就够，且天然挡住"脚本秒喝 20 瓶"）。0=不判。
	PotionCdMs int `toml:"potion_cd_ms"`
	// MaxDurS 单条增益时长上限（防表里写出"永久 buff"把 recalc 变成第二套面板）。
	MaxDurS int `toml:"max_dur_s"`
	// MaxVal 单条增益数值上限（万分位以内，同样防表写飞；spd 另有 as_cap 夹）。
	MaxVal int `toml:"max_val"`
}

const (
	defaultBuffMaxSlots = 4
	defaultBuffPotionCd = 1200
	defaultBuffMaxDurS  = 600
	defaultBuffMaxVal   = 2000
)

// Normalize 缺段回填 + 校验（Load 内调用；返回 error = 拒表，不带病上线）。
//
// 两种"零"要分清，别混成一个：
//   - **整段缺席**（[buff] 没写，四项全零）→ 回落首发定稿值。否则"缺段"会静默变成
//     "0 位增益 + 不判冷却"，那是最难查的一种表现（药喝了什么都没发生，却没有报错）。
//   - **显式 0**（段在、某项写 0）→ 按玩法开关解读，与 config.toml 注释同口径：
//     potion_cd_ms=0 不判冷却，max_slots=0 不接受任何增益。
//     max_dur_s / max_val 的 0 **不是**开关而是护栏失效——护栏为 0 时任何 buff 都上不了，
//     真要关玩法有 max_slots=0，所以这里直接拒表（表作者 99% 是笔误）。
func (b *BuffRule) Normalize() error {
	if *b == (BuffRule{}) {
		*b = BuffRule{MaxSlots: defaultBuffMaxSlots, PotionCdMs: defaultBuffPotionCd,
			MaxDurS: defaultBuffMaxDurS, MaxVal: defaultBuffMaxVal}
		return nil
	}
	if b.MaxSlots < 0 || b.MaxSlots > MaxBuffs {
		return fmt.Errorf("buff.max_slots %d out of 0..%d", b.MaxSlots, MaxBuffs)
	}
	if b.PotionCdMs < 0 || b.PotionCdMs > 60_000 {
		return fmt.Errorf("buff.potion_cd_ms %d out of 0..60000", b.PotionCdMs)
	}
	if b.MaxDurS < 1 {
		return fmt.Errorf("buff.max_dur_s %d < 1（关增益用 max_slots=0，护栏别写 0）", b.MaxDurS)
	}
	if b.MaxDurS > 24*3600 {
		return fmt.Errorf("buff.max_dur_s %d > 86400", b.MaxDurS)
	}
	if b.MaxVal < 1 {
		return fmt.Errorf("buff.max_val %d < 1（关增益用 max_slots=0，护栏别写 0）", b.MaxVal)
	}
	if b.MaxVal > 100000 {
		return fmt.Errorf("buff.max_val %d > 100000", b.MaxVal)
	}
	return nil
}

// DefaultBuffRule 表缺席时的兜底（竖切/测试路径复用）。
func DefaultBuffRule() BuffRule {
	b := BuffRule{}
	_ = b.Normalize()
	return b
}

// DurMs 该件的增益时长（毫秒；无 buff=0）。超过 [buff].max_dur_s 会被夹——
// 校验期已拒表，这里的夹取只兜"表没走 Normalize 的竖切路径"。
func (it *Item) DurMs(rule BuffRule) int64 {
	if it == nil || it.BuffKind == 0 || it.BuffDurS <= 0 {
		return 0
	}
	max := int64(rule.MaxDurS) * 1000
	if d := int64(it.BuffDurS) * 1000; d < max {
		return d
	}
	return max
}

// UseCdMs 该件的使用冷却（0=用全局 potion_cd_ms；写负数=该件不吃公共冷却，
// 留给"材料类右键即碎"这类无冷却消耗品，当前表里没有这种件）。
func (it *Item) UseCdMs(rule BuffRule) int {
	if it == nil {
		return rule.PotionCdMs
	}
	if it.UseCd < 0 {
		return 0
	}
	if it.UseCd > 0 {
		return it.UseCd
	}
	return rule.PotionCdMs
}

// IsConsumable 可被 bag_op op=4 使用的物品（药水/增益剂/回城卷/技能书）。
// 装备（slot 1..6）即便误填 heal_hp 也不算——校验期就拒，这里只是二次兜底。
func (it *Item) IsConsumable() bool {
	if it == nil || it.Slot != 0 {
		return false
	}
	return it.HealHP > 0 || it.HealMP > 0 || it.BuffKind > 0 || it.Recall > 0 || it.Skill > 0
}

// UsableText 使用后的效果短语（GM/日志/审计同一句，别在客户端另拼）。
func (it *Item) UsableText() string {
	if it == nil {
		return ""
	}
	out := ""
	if it.HealHP > 0 {
		out += fmt.Sprintf("HP +%d", it.HealHP)
	}
	if it.HealMP > 0 {
		if out != "" {
			out += "·"
		}
		out += fmt.Sprintf("MP +%d", it.HealMP)
	}
	if it.BuffKind > 0 {
		if out != "" {
			out += "·"
		}
		// 文案与客户端 ItemsData.usable_text 逐字对齐（冒烟里 toast 与背包提示读的是同一段）：
		// 一处改成 "60s" 一处留 "60秒"，玩家就会以为有两个药剂。
		out += fmt.Sprintf("%s +%d / %d秒", BuffKindName(it.BuffKind), it.BuffVal, it.BuffDurS)
	}
	return out
}

// ---------- 快照级快捷（world 只拿 *Item 就能算） ----------

// BuffRuleOf 当前生效的增益规则（nil 快照兜底默认值，免得每条竖切路径判 nil）。
func (s *Snapshot) BuffRuleOf() BuffRule {
	if s == nil {
		return DefaultBuffRule()
	}
	return s.Config.Buff
}
