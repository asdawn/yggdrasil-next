// c25_season_test.go — C2-5 赛季开关表的 world 侧强制验收：
//
//	① NewManager 跳过赛季锁定图（open_season>当前赛季）——即便误列进 Keys 也不开成全可走空图；
//	② GM goto 到赛季锁定图回 err18(ErrSeasonLocked) + "赛季 X 才开"明确文案，而不是笼统
//	   "map not open"——"首发不做"必须锁得明白，别看起来像 bug。
//
// 用真表（loadRepoSpec：dataspec/maps.toml，trial open_season=2 / 当前赛季 1）。
package world

import (
	"strings"
	"testing"
)

// TestC25NewManagerSkipsLockedMaps 赛季锁定图即便列进 Keys 也被跳过（不开成全可走空图）。
func TestC25NewManagerSkipsLockedMaps(t *testing.T) {
	s := loadRepoSpec(t)
	// 故意把 season2 锁定的 trial 和首发图 royalia 一起列进 Keys——NewManager 应只开 royalia。
	mg := NewManager(ManagerOptions{Spec: s, Keys: []string{"royalia", "trial"}})
	defer mg.StopAll()
	if mg.Map("royalia") == nil {
		t.Fatal("royalia（open_season=1）应正常开放")
	}
	if mg.Map("trial") != nil {
		t.Fatal("trial（open_season=2 > 当前赛季 1）应被 NewManager 跳过，却开出来了（会成全可走空图＝看起来像 bug）")
	}
}

// TestC25GotoLockedMapSeasonMsg GM goto 到赛季锁定图：回 ErrSeasonLocked + 含赛季号文案，人留在原图。
func TestC25GotoLockedMapSeasonMsg(t *testing.T) {
	s := loadRepoSpec(t)
	// AllowGM 必开：GM 分发处 `if !m.allowGM { return }` 是静默返回（见 b6_skillcd_test 注）。
	mg := NewManager(ManagerOptions{Spec: s, Keys: []string{"grassland", "royalia"}, AllowGM: true})
	defer mg.StopAll()
	home := mg.Map("grassland")
	if home == nil {
		t.Fatal("grassland 未开")
	}
	snk := newNoteSink()
	e, err := home.EnterPlayer(snk, "c25-goto", 1)
	if err != nil {
		t.Fatalf("enter: %v", err)
	}

	snk.reset()
	gmSync(t, home, e.EID, "goto trial") // trial open_season=2 > 当前赛季 1 → 应被赛季闸挡回

	codes := snk.errCodes()
	if len(codes) == 0 || codes[0] != ErrSeasonLocked {
		t.Fatalf("goto 赛季锁定图应回 err18(ErrSeasonLocked)，得 %v", codes)
	}
	texts := snk.errsTexts(ErrSeasonLocked)
	if len(texts) == 0 || !strings.Contains(texts[0], "赛季 2") {
		t.Fatalf("锁定文案应点明开放赛季（含「赛季 2」），得 %q", texts)
	}
	// 锁定图不吞人：goto 被挡后玩家仍在原图。
	if !mapHasPlayer(home, e.Name) {
		t.Fatal("goto 锁定图后玩家应留在原图，不该被吞")
	}
}
