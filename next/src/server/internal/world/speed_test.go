// speed_test.go — P5 B4 验收：攻速换算（职业敏捷档 + 装备 spd → 出手间隔）与 Lua 钩子对拍。
// 口径：设定/03 §6（剑 敏/15、法 敏/20、弓 敏/50）+ 设定/15 §1.4（间隔 = 基准 − 5.33·AS，
// 首发档基准 520ms / 下限 180 / 上限 900 / AS 封顶 80，见 dataspec/config.toml [atk]）。
package world

import (
	"math"
	"path/filepath"
	"testing"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/repo"
)

// classByKey 从真实表里取职业行（缺表即 fatal，避免测试悄悄跑空）。
func classByKey(t *testing.T, snap *dataspec.Snapshot, key string) *dataspec.Class {
	t.Helper()
	for i := range snap.Classes.Class {
		if snap.Classes.Class[i].Key == key {
			return &snap.Classes.Class[i]
		}
	}
	t.Fatalf("classes.toml 缺职业 %s", key)
	return nil
}

// itemByKey 从真实表里取装备行。
func itemByKey(t *testing.T, snap *dataspec.Snapshot, key string) *dataspec.Item {
	t.Helper()
	for i := range snap.Items.Item {
		if snap.Items.Item[i].Key == key {
			return &snap.Items.Item[i]
		}
	}
	t.Fatalf("items.toml 缺物品 %s", key)
	return nil
}

// recalcEnt 造一个只算面板的玩家实体（m=nil → 走 Go 内置式，不经 Lua）。
func recalcEnt(t *testing.T, cls *dataspec.Class, store *dataspec.Store, allocAgi int) *Entity {
	t.Helper()
	e := newPlayerEnt(cls, store)
	e.char.AllocAgi = allocAgi
	e.recalc(nil)
	return e
}

// wearEnt 同上新号，但按槽位穿好装备（slot → items.id）。
func wearEnt(t *testing.T, cls *dataspec.Class, store *dataspec.Store, wear map[int]int) *Entity {
	t.Helper()
	e := newPlayerEnt(cls, store)
	for slot, itemID := range wear {
		e.char.Equip[slot] = BagSlot{Item: itemID, Qty: 1}
	}
	e.recalc(nil)
	return e
}

func newPlayerEnt(cls *dataspec.Class, store *dataspec.Store) *Entity {
	return &Entity{Kind: KindPlayer, spec: cls, store: store, Level: 1,
		char: &CharData{ClassID: cls.ID, Level: 1, Equip: map[int]BagSlot{}}}
}

// TestAttackRateTiers 锁定"同职业换重武器变慢、堆敏捷变快、上下限封顶"三条手感。
func TestAttackRateTiers(t *testing.T) {
	s := loadRepoSpec(t)
	snap := s.Get()
	w := classByKey(t, snap, "warrior")
	if w.AgiDiv != 15 {
		t.Fatalf("战士 agi_div=%d，应为 15（设定/03 §6 剑士档）", w.AgiDiv)
	}
	// 空手（无装备）：AS = 敏/15，间隔应落在基准档 515ms 附近
	bare := recalcEnt(t, w, s, 0)
	if bare.char.atkDelay != 10 {
		t.Fatalf("空手战士 atkDelay=%d tick（ms=%d），期望 10（520ms 基准档）", bare.char.atkDelay, bare.char.atkMS)
	}
	// 出手间隔随敏捷单调不增，且永不低于下限 180ms
	last := int64(math.MaxInt64)
	ap := snap.Config.Atk
	for agi := 0; agi <= 900; agi += 60 {
		e := recalcEnt(t, w, s, agi)
		if e.char.atkDelay > last {
			t.Fatalf("敏 %d 反而更慢：%d > %d tick", agi, e.char.atkDelay, last)
		}
		if e.char.atkMS < ap.MinMS || e.char.atkMS > ap.MaxMS {
			t.Fatalf("敏 %d 间隔 %dms 越界 [%d,%d]", agi, e.char.atkMS, ap.MinMS, ap.MaxMS)
		}
		last = e.char.atkDelay
	}
	if last != int64(math.Round(float64(ap.MinMS)*float64(snap.Config.TickHz)/1000.0)) {
		t.Fatalf("高敏未压到下限档：%d tick，期望 %d", last, int64(math.Round(float64(ap.MinMS)*20/1000)))
	}
}

// TestWeaponSpeedApplies 验证武器 spd 与手套 bonus_spd 真正进入面板并改变节奏。
func TestWeaponSpeedApplies(t *testing.T) {
	s := loadRepoSpec(t)
	snap := s.Get()
	w := classByKey(t, snap, "warrior")
	t1 := itemByKey(t, snap, "war_sword_t1")
	t4 := itemByKey(t, snap, "war_sword_t4")
	g3 := itemByKey(t, snap, "gloves_t3")
	if t1.Spd <= t4.Spd {
		t.Fatalf("武器档位反了：t1 spd=%d ≤ t4 spd=%d（重武器应更慢）", t1.Spd, t4.Spd)
	}
	wear := func(items ...*dataspec.Item) *Entity {
		m := map[int]int{}
		for _, it := range items {
			m[it.Slot] = it.ID
		}
		if _, ok := m[5]; ok && len(m) == 1 {
			m[1] = t1.ID // 只戴手套时补一把基准剑，差值才干净
		}
		return wearEnt(t, w, s, m)
	}
	sword1 := wear(t1)
	sword4 := wear(t4)
	if sword1.char.asRating <= sword4.char.asRating {
		t.Fatalf("快剑 AS 未高于重剑：%d vs %d", sword1.char.asRating, sword4.char.asRating)
	}
	if sword1.char.atkDelay >= sword4.char.atkDelay {
		t.Fatalf("快剑间隔未更短：%d vs %d tick", sword1.char.atkDelay, sword4.char.atkDelay)
	}
	bare := recalcEnt(t, w, s, 0)
	if sword1.char.atkDelay >= bare.char.atkDelay {
		t.Fatalf("持剑不比空手快：%d vs %d tick", sword1.char.atkDelay, bare.char.atkDelay)
	}
	withGlove := wear(g3)
	if withGlove.char.asRating != sword1.char.asRating+g3.BonusSpd {
		t.Fatalf("手套 bonus_spd 未生效：%d vs %d+%d", withGlove.char.asRating, sword1.char.asRating, g3.BonusSpd)
	}
	t.Logf("P5 攻速对照（战士）：空手 %dms/%d tick｜铁脊短剑(spd%d) %dms/%d tick｜裂峰阔剑→ 传 %d tick｜龙爪手甲 +%d → %d tick",
		bare.char.atkMS, bare.char.atkDelay, t1.Spd, sword1.char.atkMS, sword1.char.atkDelay,
		sword4.char.atkDelay, g3.BonusSpd, withGlove.char.atkDelay)
}

// TestClassAgiDivSpread 验证三职业敏捷档差异（剑 15 / 法 20 / 弓 50）。
func TestClassAgiDivSpread(t *testing.T) {
	s := loadRepoSpec(t)
	snap := s.Get()
	want := map[string]int{"warrior": 15, "mage": 20, "archer": 50}
	for key, div := range want {
		c := classByKey(t, snap, key)
		if c.AgiDiv != div {
			t.Fatalf("%s agi_div=%d，期望 %d", key, c.AgiDiv, div)
		}
	}
	// 同样 +300 敏捷：战士最快、弓手最慢（敏捷收益按档递减）
	agi := 300
	w := recalcEnt(t, classByKey(t, snap, "warrior"), s, agi)
	m := recalcEnt(t, classByKey(t, snap, "mage"), s, agi)
	a := recalcEnt(t, classByKey(t, snap, "archer"), s, agi)
	if !(w.char.asRating > m.char.asRating && m.char.asRating > a.char.asRating) {
		t.Fatalf("敏捷档收益排序错：战 %d / 法 %d / 弓 %d", w.char.asRating, m.char.asRating, a.char.asRating)
	}
}

// TestMonsterAtkDelayFromTable 验证逐怪 atk_delay 生效，且 0 时回退 AI 三档。
func TestMonsterAtkDelayFromTable(t *testing.T) {
	s := loadRepoSpec(t)
	snap := s.Get()
	var fast, slow int64
	for i := range snap.Monsters.Monster {
		mo := &snap.Monsters.Monster[i]
		if mo.AtkDelay == 0 {
			t.Fatalf("怪 %s 未定 atk_delay（B4 要求逐怪定档）", mo.Key)
		}
		got := mobAtkDelay(mo)
		if got != int64(mo.AtkDelay) {
			t.Fatalf("怪 %s atk_delay=%d 但结算取 %d", mo.Key, mo.AtkDelay, got)
		}
		switch mo.Key {
		case "galehound":
			fast = got
		case "rockarmguard":
			slow = got
		}
	}
	if fast == 0 || slow == 0 || fast >= slow {
		t.Fatalf("快慢怪节奏反了：%d vs %d", fast, slow)
	}
	// 回退档（表未填时）：远程 > 重击默认近战，Boss 单档
	if cd := mobAtkDelay(&dataspec.Monster{AI: "ranged"}); cd != cdMobRanged {
		t.Fatalf("AI=ranged 回退 %d，期望 %d", cd, cdMobRanged)
	}
	if cd := mobAtkDelay(&dataspec.Monster{AI: "boss", Boss: true}); cd != cdMobBoss {
		t.Fatalf("Boss 回退 %d，期望 %d", cd, cdMobBoss)
	}
	if cd := mobAtkDelay(&dataspec.Monster{AI: "melee"}); cd != cdMobMelee {
		t.Fatalf("melee 回退 %d，期望 %d", cd, cdMobMelee)
	}
}

// TestLuaAtkDelayMatchesGo 对拍 scripts/combat.lua 的 atk_delay 与 Go 内置式（迁移期不许漂移）。
func TestLuaAtkDelayMatchesGo(t *testing.T) {
	lc, err := loadLuaCombat(filepath.Join(repo.Root(), "src", "scripts", "combat.lua"))
	if err != nil {
		t.Fatalf("combat.lua 加载失败: %v", err)
	}
	if lc.atkDelay == nil {
		t.Fatalf("combat.lua 未定义 atk_delay（P5 钩子缺失）")
	}
	s := loadRepoSpec(t)
	ap := s.Get().Config.Atk
	for _, c := range []struct{ base, agi, spd, div int }{
		{0, 20, 40, 15}, {0, 320, 40, 15}, {0, 18, 34, 20}, {0, 25, 45, 50},
		{0, 900, 60, 15}, {5, 0, 0, 15}, {0, 0, 0, 20},
	} {
		as := ap.ClampAS(c.base + c.agi/c.div + c.spd)
		want := ap.DelayMS(as)
		got, ok := lc.atkDelayLua(c.base, c.agi, c.spd, 1, c.div)
		if !ok {
			t.Fatalf("lua atk_delay(%v) 调用失败", c)
		}
		if got != want {
			t.Fatalf("lua/Go 间隔不一致 %+v：lua=%d go=%d", c, got, want)
		}
	}
	// 缺省档：agi_div 传 0 时脚本按 20 兜底，Go 侧同样兜底
	if got, ok := lc.atkDelayLua(0, 100, 0, 1, 0); !ok || got != ap.DelayMS(ap.ClampAS(100/20)) {
		t.Fatalf("agi_div 兜底不一致：%d ok=%v", got, ok)
	}
}

// TestAutoSwingUsesPanelDelay 验证 combatTick 的平A 冷却真的取面板 atkDelay（而非旧常量）。
func TestAutoSwingUsesPanelDelay(t *testing.T) {
	s := loadRepoSpec(t)
	w := classByKey(t, s.Get(), "warrior")
	e := recalcEnt(t, w, s, 0)
	if e.autoSwingTicks() != e.char.atkDelay {
		t.Fatalf("autoSwingTicks=%d 与面板 atkDelay=%d 不一致", e.autoSwingTicks(), e.char.atkDelay)
	}
	if e.autoSwingTicks() == cdAutoTick && e.char.atkDelay == cdAutoTick {
		t.Fatalf("兜底档与实值相同，断言无意义（换档后重测）")
	}
	noChar := &Entity{Kind: KindPlayer}
	if noChar.autoSwingTicks() != cdAutoTick {
		t.Fatalf("无面板数据应回退兜底 %d tick", cdAutoTick)
	}
}
