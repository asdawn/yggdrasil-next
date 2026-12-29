// skillcd.go — P6 B6-2 逐技能节奏（delay/cooldown）。
//
// 以前全服只有一档 cdSkillTick=10 tick（500ms）：裂斩和流星一样快，掌机和 PC 一样快，
// 表里写的任何东西都改不动手感。现在两件事分开：
//
//	delay_ms —— 施法公共硬直（写进 e.cast / 推后 e.atkReady，挡平A 也挡别的槽）；
//	cd_ms    —— 该槽位再施冷却（写在 e.char.cdSlotUntil[slot-1]，只挡这一槽，单位 unix ms）。
//
// 用 ms 而不是 tick 记 CD 的原因：跳图会重建 Entity 而每张图自己的 tickNo 独立起算，
// tick 值跨图无意义；ms 同时还能直接进 skill_cd 帧给 HUD 画遮罩。
// 判定全在服务端，客户端遮罩只是复刻；被挡下一定回 err35 + 重推该槽剩余，
// 绝不出现"CD 转完了却打不出"这种吞技能。
package world

import (
	"strconv"
	"time"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/gen"
)

// cdUntil 读某槽的冷却到期时刻（unix ms）；无角色数据（怪/NPC）或槽越界=没有冷却。
func (e *Entity) cdUntil(slot uint8) int64 {
	if e.char == nil || slot == 0 || int(slot) > len(e.char.cdSlotUntil) {
		return 0
	}
	return e.char.cdSlotUntil[slot-1]
}

// setCdUntil 写某槽冷却到期时刻（槽越界静默忽略：装载期已保证 skill_slot_cap ≤ MaxSkillSlots）。
func (e *Entity) setCdUntil(slot uint8, untilMS int64) {
	if e.char == nil || slot == 0 || int(slot) > len(e.char.cdSlotUntil) {
		return
	}
	e.char.cdSlotUntil[slot-1] = untilMS
}

// skillTimingMs 该技能在此端的 (冷却 ms, 公共硬直 ms)。
// 档位取 e.sink.Tier()：Low 掌机 CD ×low_tier_cd_pct，delay 不放大（见 dataspec.SkillCdMS 注释）。
func (m *Map) skillTimingMs(e *Entity, sk dataspec.Skill) (cdMs, delayMs int) {
	cfg := m.spec.Get().Config
	var tier uint8 = dataspec.TierHigh // 无出口（怪/脚本实体）按 PC 档算，反正也不发帧
	if e.sink != nil {
		tier = e.sink.Tier()
	}
	return cfg.SkillCdMS(sk, tier), cfg.SkillDelayMS(sk)
}

// sendSkillCd 给自己推一条槽位冷却（remain=0 也发，用来收尾遮罩）。
func (m *Map) sendSkillCd(e *Entity, slot uint8, cdMs, remainMs int) {
	if e.sink == nil || e.char == nil {
		return
	}
	if remainMs < 0 {
		remainMs = 0
	}
	e.sink.Send(gen.MsgSkillCd, enc(&gen.SkillCd{
		Slot: slot, CdMs: uint32(cdMs), RemainMs: uint32(remainMs),
	}))
}

// msPerTick 一拍多少毫秒（[config] tick_hz 缺省 20Hz）。硬直是 tick 记的、冷却是 ms 记的，
// 两者换算只在这一处发生，别在调用点散着写 50。
func (m *Map) msPerTick() int64 {
	hz := int64(m.spec.Get().Config.TickHz)
	if hz <= 0 {
		return 50
	}
	return 1000 / hz
}

// syncSkillCd 进场/跳图落地后补发仍在转的槽（只发 remain>0 的：没在冷却就不占带宽）。
// 不做这件事的表现：传送后 HUD 遮罩全空、按下去吃 err35，玩家读成"服务器吞技能"。
func (m *Map) syncSkillCd(e *Entity) {
	if e.char == nil || e.spec == nil {
		return
	}
	now := time.Now().UnixMilli()
	for i := range e.spec.Skills {
		slot := uint8(i + 1)
		until := e.cdUntil(slot)
		if until <= now {
			continue
		}
		cdMs, _ := m.skillTimingMs(e, e.spec.Skills[i]) // 档位换算只在这一处（skillTimingMs）
		m.sendSkillCd(e, slot, cdMs, int(until-now))
	}
}

// skillBlockedText 被挡时的原因（err35 的 detail 直接给玩家看，所以是人话不是枚举名）。
func skillBlockedText(slot uint8, remainMs int64, hardcast bool) string {
	sec := strconv.FormatFloat(float64(remainMs)/1000.0, 'f', 1, 64)
	if hardcast {
		return "施法硬直中，还需 " + sec + " 秒（槽 " + strconv.Itoa(int(slot)) + "）"
	}
	return "技能 " + strconv.Itoa(int(slot)) + " 冷却中，还需 " + sec + " 秒"
}
