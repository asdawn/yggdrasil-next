// quest_test.go — C2-2 任务最小框架的表侧验收。
//
// 任务链是"新号不看文档能走到 30 级"的载体，表写错（断链/引用不存在的图或 NPC/
// reach 挂安全区）玩家侧表现是"任务卡死且无任何报错"，所以全部变成载入期不变式：
//  1. 真表正向：五条链从 1 连续、三型齐、引用全真存在、reach 不挂安全区；
//  2. 负例：每种坏写法直接构造结构体喂校验器，错误定位在同一条规则上。
package dataspec

import (
	"path/filepath"
	"strings"
	"testing"
)

// questRefs 校验器需要的三张引用表的最小版（图含一张安全区王都）。
func questRefs() (*Maps, *Npcs, *Items) {
	mp := &Maps{Map: []Map{
		{ID: 1, Key: "grassland", Name: "翠风草原"},
		{ID: 2, Key: "royalia", Name: "王都", Safe: true},
	}}
	np := &Npcs{Npc: []Npc{{ID: 1201, Key: "gr_shop", Name: "草原行商", Map: "grassland"}}}
	it := &Items{Item: []Item{{ID: 7304, Key: "quest_fang", Name: "兽牙"}}}
	return mp, np, it
}

func questFixture() *Quests {
	return &Quests{Quest: []Quest{
		{ID: 1, Key: "q1", Name: "离巢", Type: "reach", Map: "grassland", Need: 1, Text: "去草原", DoneText: "好"},
		{ID: 2, Key: "q2", Name: "初猎", Type: "kill", Map: "grassland", Need: 10, Text: "杀十只", DoneText: "好"},
		{ID: 3, Key: "q3", Name: "猎证", Type: "offer", Npc: "gr_shop", Item: "quest_fang", Need: 5, Text: "交牙", DoneText: "好"},
	}}
}

// TestC22QuestValidationRejects 每种坏写法都要在同一条规则上炸。
func TestC22QuestValidationRejects(t *testing.T) {
	cases := []struct {
		name string
		mut  func(*Quests)
		want string
	}{
		{"空链", func(q *Quests) { q.Quest = nil }, "空任务链"},
		{"断链", func(q *Quests) { q.Quest[1].ID = 5 }, "从 1 连续递增"},
		{"key 重复", func(q *Quests) { q.Quest[1].Key = "q1" }, "duplicate quest key"},
		{"type 拼错", func(q *Quests) { q.Quest[0].Type = "reach_" }, "not in reach/kill/offer"},
		{"need=0", func(q *Quests) { q.Quest[1].Need = 0 }, "必须 ≥1"},
		{"文案空", func(q *Quests) { q.Quest[0].DoneText = "" }, "不许空"},
		{"reach 挂安全区", func(q *Quests) { q.Quest[0].Map = "royalia" }, "是安全区"},
		{"kill 挂不存在的图", func(q *Quests) { q.Quest[1].Map = "noman" }, "不存在的图"},
		{"offer 指不存在的 npc", func(q *Quests) { q.Quest[2].Npc = "ghost" }, "不存在的 npc"},
		{"offer 指不存在的物品", func(q *Quests) { q.Quest[2].Item = "ghost_fang" }, "不存在的物品"},
		{"奖励为负", func(q *Quests) { q.Quest[0].RewardExp = -1 }, "奖励为负"},
	}
	for _, c := range cases {
		q := questFixture()
		c.mut(q)
		mp, np, it := questRefs()
		err := validateQuests(q, mp, np, it)
		if err == nil {
			t.Errorf("%s: expected reject, got nil", c.name)
			continue
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: want %q in %q", c.name, c.want, err)
		}
	}
	// 夹具本身必须能过
	mp, np, it := questRefs()
	if err := validateQuests(questFixture(), mp, np, it); err != nil {
		t.Fatalf("fixture should pass: %v", err)
	}
}

// TestC22RealQuestChain 真表正向：五条链、三型齐、引用全真、判据载体在位。
func TestC22RealQuestChain(t *testing.T) {
	var s Store
	if err := s.Load(filepath.Join(repoRoot(t), "settings", "dataspec")); err != nil {
		t.Fatalf("load: %v", err)
	}
	snap := s.Get()
	if snap.QuestCount() != 5 {
		t.Fatalf("quest chain len=%d want 5（C2-2 定稿五条）", snap.QuestCount())
	}
	types := map[string]bool{}
	for i := 1; i <= snap.QuestCount(); i++ {
		q := snap.QuestByID(i)
		if q == nil || q.ID != i {
			t.Fatalf("chain broken at %d", i)
		}
		types[q.Type] = true
	}
	for _, ty := range []string{"reach", "kill", "offer"} {
		if !types[ty] {
			t.Errorf("三型缺 %s", ty)
		}
	}
	// 判据载体：q1 教传送门（reach grassland）、尾条 done_text 指路下一张图与二转钩子
	if q := snap.QuestByID(1); q.Type != "reach" || q.Map != "grassland" {
		t.Errorf("q1 应是 reach grassland（教传送门），got %+v", q)
	}
	last := snap.QuestByID(snap.QuestCount())
	if !strings.Contains(last.DoneText, "冰霜峡谷") || !strings.Contains(last.DoneText, "140") {
		t.Errorf("尾条 done_text 要指路冰霜峡谷并埋二转（Lv140）钩子：%s", last.DoneText)
	}
	// 链毕口径：越尾条即 nil
	if snap.QuestByID(snap.QuestCount()+1) != nil || snap.QuestByID(0) != nil {
		t.Error("QuestByID 越界应返回 nil（链毕/未接同口径）")
	}
}
