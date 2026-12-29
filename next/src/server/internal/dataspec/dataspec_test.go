package dataspec

import (
	"path/filepath"
	"testing"

	"reliquia/server/internal/repo"
)

// repoRoot 返回仓库根（向上找 .git，不数目录层数）。
func repoRoot(t *testing.T) string {
	t.Helper()
	return repo.Root()
}

func TestLoadRealTables(t *testing.T) {
	var s Store
	if err := s.Load(filepath.Join(repoRoot(t), "settings", "dataspec")); err != nil {
		t.Fatalf("load: %v", err)
	}
	snap := s.Get()
	if len(snap.Classes.Class) != 3 {
		t.Errorf("want 3 classes, got %d", len(snap.Classes.Class))
	}
	if got := len(snap.Monsters.Monster); got < 28 {
		t.Errorf("want >=28 monsters, got %d", got)
	}
	w := snap.ClassByKey("warrior")
	// C2-3：每类 6 技（=skill_slot_cap），槽 5/6 为二转新增 tier=4
	if w == nil || w.ID != 1 || len(w.JobChange) != 2 || len(w.Skills) != snap.Config.SkillSlotCap {
		t.Errorf("warrior mismatch: %+v", w)
	}
	for _, c := range snap.Classes.Class {
		if len(c.Skills) != snap.Config.SkillSlotCap {
			t.Errorf("class %s 技能 %d ≠ skill_slot_cap %d（六技能槽不满=二转判据不成立）",
				c.Key, len(c.Skills), snap.Config.SkillSlotCap)
		}
		for i, sk := range c.Skills {
			if sk.Tier < 1 || sk.Tier > 4 {
				t.Errorf("class %s 槽%d tier=%d 越界", c.Key, i+1, sk.Tier)
			}
		}
		if c.Skills[4].Tier != 4 || c.Skills[5].Tier != 4 {
			t.Errorf("class %s 槽5/6 应为 tier=4 二转技", c.Key)
		}
	}
	arch := snap.ClassByKey("archer")
	if arch == nil || arch.Appearance != "female_elf" {
		t.Errorf("archer appearance: %+v", arch)
	}
	if snap.Config.TickHz != 20 || snap.Config.LevelCap != 200 {
		t.Errorf("config: %+v", snap.Config)
	}
	if snap.Config.AoiRadiusTile != 15 || snap.Config.PlayerSpeed <= 0 {
		t.Errorf("defaults not filled: aoi=%d speed=%v", snap.Config.AoiRadiusTile, snap.Config.PlayerSpeed)
	}
	if snap.Config.ExpFormula.GlobalMult != 1.2 {
		t.Errorf("exp formula: %+v", snap.Config.ExpFormula)
	}
	if len(snap.Digest) != 16 {
		t.Errorf("digest: %q", snap.Digest)
	}
}
