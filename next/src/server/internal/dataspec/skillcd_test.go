// P6 B6-2 逐技能节奏（delay_ms / cd_ms）的表侧锚点：回落、clamp、拒表、档位放大。
// 判据"两技能冷却曲线不同"的根在这里——表里两档真不一样，world 侧才有东西可分。
package dataspec

import (
	"path/filepath"
	"testing"
)

func TestB62SkillTimingRealTables(t *testing.T) {
	var s Store
	if err := s.Load(filepath.Join(repoRoot(t), "settings", "dataspec")); err != nil {
		t.Fatalf("load: %v", err)
	}
	snap := s.Get()
	cfg := snap.Config
	if cfg.SkillSlotCap != 6 {
		t.Errorf("skill_slot_cap = %d, want 6（01 号 §5）", cfg.SkillSlotCap)
	}
	if cfg.Skill.DefaultCdMs != 500 || cfg.Skill.LowTierCdPct != 150 || cfg.Skill.MaxDelayMs != 3000 {
		t.Errorf("[skill] = %+v，want 500/150/3000", cfg.Skill)
	}
	for _, c := range snap.Classes.Class {
		if len(c.Skills) == 0 {
			t.Fatalf("class %s 无技能", c.Key)
		}
		for _, sk := range c.Skills {
			if sk.CdMs <= 0 {
				t.Errorf("%s/%s cd_ms=%d（归一后必须 >0，否则等于无冷却）", c.Key, sk.Key, sk.CdMs)
			}
			if sk.CdMs < sk.DelayMs {
				t.Errorf("%s/%s cd_ms=%d < delay_ms=%d", c.Key, sk.Key, sk.CdMs, sk.DelayMs)
			}
		}
	}
	w := snap.ClassByKey("warrior")
	if w == nil {
		t.Fatal("warrior 缺失")
	}
	// 裂斩(槽1) 与 旋风扫(槽2) 必须不同档：同档就等于还在用全局 CD，本批白做。
	if w.Skills[0].CdMs == w.Skills[1].CdMs {
		t.Errorf("裂斩/旋风扫 cd_ms 同为 %d，逐技能档没落进表", w.Skills[0].CdMs)
	}
	if got := w.Skills[0].CdMs; got != 900 {
		t.Errorf("裂斩 cd_ms = %d, want 900", got)
	}
	if got := w.Skills[1].DelayMs; got != 240 {
		t.Errorf("旋风扫 delay_ms = %d, want 240", got)
	}
	arch := snap.ClassByKey("archer")
	if arch == nil {
		t.Fatal("archer 缺失")
	}
	// 凝神射击的 1.2s 是文档明载（01 号 §5），必须原样进 delay，而不是被 max_delay 夹掉。
	if arch.Skills[2].DelayMs != 1200 || arch.Skills[2].CdMs != 6000 {
		t.Errorf("凝神射击 = delay %d/cd %d, want 1200/6000", arch.Skills[2].DelayMs, arch.Skills[2].CdMs)
	}
	if arch.Skills[3].CdMs != 15000 {
		t.Errorf("风之步 cd_ms = %d, want 15000", arch.Skills[3].CdMs)
	}
}

func TestB62SkillCdTierScaling(t *testing.T) {
	cfg := &Config{Skill: SkillTiming{DefaultCdMs: 500, LowTierCdPct: 150, MaxDelayMs: 3000}}
	sk := Skill{Key: "风之步", CdMs: 1000, DelayMs: 200}
	if got := cfg.SkillCdMS(sk, TierHigh); got != 1000 {
		t.Errorf("High 档 cd = %d, want 1000（掌机规则不许漏到 PC）", got)
	}
	if got := cfg.SkillCdMS(sk, TierMid); got != 1000 {
		t.Errorf("Mid 档 cd = %d, want 1000", got)
	}
	if got := cfg.SkillCdMS(sk, TierLow); got != 1500 {
		t.Errorf("Low 档 cd = %d, want 1500（×1.5，01 号 §5）", got)
	}
	// 公共硬直不随档位放大：它是"看得见的动作"，拉长只会让掌机手感变黏。
	if got := cfg.SkillDelayMS(sk); got != 200 {
		t.Errorf("delay = %d, want 200（不随档位变）", got)
	}
	// 表没写 cd 的技能回落 default_cd_ms，且回落后再按档放大。
	bare := Skill{Key: "老技能"}
	if got := cfg.SkillCdMS(bare, TierLow); got != 750 {
		t.Errorf("未填 cd_ms 的 Low 档 = %d, want 500×1.5=750", got)
	}
}

func TestB62NormalizeFallbackAndClamp(t *testing.T) {
	cfg := &Config{}
	classes := &Classes{Class: []Class{{Key: "warrior", Skills: []Skill{
		{Key: "没写档"},                              // 全回落：cd=default 500，delay=0
		{Key: "负硬直", CdMs: 800, DelayMs: -50},     // 负数收 0
		{Key: "超长蓄力", CdMs: 9000, DelayMs: 99999}, // 夹到 max_delay 3000
		{Key: "CD 短于硬直", CdMs: 100, DelayMs: 700}, // cd 抬到 delay
	}}}}
	if err := normalizeSkillTiming(cfg, classes); err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if cfg.SkillSlotCap != 6 || cfg.Skill.DefaultCdMs != 500 || cfg.Skill.LowTierCdPct != 150 || cfg.Skill.MaxDelayMs != 3000 {
		t.Fatalf("全局缺省未填齐: %+v", cfg.Skill)
	}
	sk := classes.Class[0].Skills
	if sk[0].CdMs != 500 || sk[0].DelayMs != 0 {
		t.Errorf("没写档 = %+v, want cd 500/delay 0", sk[0])
	}
	if sk[1].DelayMs != 0 {
		t.Errorf("负硬直未被收进 0：%d", sk[1].DelayMs)
	}
	if sk[2].DelayMs != 3000 {
		t.Errorf("超长蓄力未夹上限：%d", sk[2].DelayMs)
	}
	if sk[3].CdMs != 700 {
		t.Errorf("CD 短于硬直未抬平：%d, want 700", sk[3].CdMs)
	}
}

func TestB62NormalizeRejectsBadTables(t *testing.T) {
	// 槽数超上限 = 表错，必须载入失败（客户端 1~4 键 + 掌机 1 位，静默截断会让人找不到技能）。
	many := &Classes{Class: []Class{{Key: "warrior", Skills: make([]Skill, 7)}}}
	cfg := &Config{}
	err := normalizeSkillTiming(cfg, many)
	if err == nil {
		t.Fatal("7 技能 > skill_slot_cap 6 竟然载入成功")
	}
	// 上限写得比实现数组还大 = 运行期越界（会静默不冷却），同样拒。
	over := &Classes{Class: []Class{{Key: "warrior", Skills: make([]Skill, 4)}}}
	big := &Config{SkillSlotCap: MaxSkillSlots + 1}
	if err := normalizeSkillTiming(big, over); err == nil {
		t.Fatal("skill_slot_cap 超过 MaxSkillSlots 竟然载入成功")
	}
}

func TestB62Ticks(t *testing.T) {
	c := &Config{TickHz: 20}
	if got := c.Ticks(500); got != 10 {
		t.Errorf("Ticks(500ms@20Hz) = %d, want 10（与旧全局 cdSkillTick 等价）", got)
	}
	if got := c.Ticks(1200); got != 24 {
		t.Errorf("Ticks(1200ms) = %d, want 24", got)
	}
	if got := c.Ticks(0); got != 0 {
		t.Errorf("Ticks(0) = %d, want 0（瞬发不留硬直）", got)
	}
	if got := (&Config{}).Ticks(1000); got != 20 {
		t.Errorf("缺 tick_hz 时 1000ms = %d tick, want 20（20Hz 兜底）", got)
	}
}
