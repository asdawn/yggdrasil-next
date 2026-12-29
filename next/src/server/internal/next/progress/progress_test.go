package progress

import "testing"

func TestNeedGoldens(t *testing.T) {
	got := map[int]int{1: Need(1), 10: Need(10), 35: Need(35), 80: Need(80), 140: Need(140)}
	want := map[int]int{1: 110, 10: 800, 35: 7650, 80: 99000, 140: 705000}
	for l, w := range want {
		if got[l] != w {
			t.Fatalf("need[%d]=%d 期望 %d", l, got[l], w)
		}
	}
	if Need(200) != 0 || Total(1) != 0 {
		t.Fatal("满级需求或一级累计不对")
	}
}

func TestRankMarks(t *testing.T) {
	marks := map[int]int{1: 0, 3: 1, 80: 36, 100: 45, 140: 63, 200: 90}
	for l, s := range marks {
		if Rank(l) != s {
			t.Fatalf("L%d 阶=%d 期望 %d", l, Rank(l), s)
		}
	}
	if alt := 90 * (3 - 1) / 199; alt == Rank(3) {
		t.Fatal("反推公式在 Lv3 不该碰巧相等")
	}
}

func TestAdvanceAndReplay(t *testing.T) {
	first := Advance(Char{Level: 1}, []Gain{{Proof: "k1", XP: 229}})
	if first.Char.Level != 2 || first.Char.XP != 119 || len(first.Crossed) != 1 || first.Crossed[0] != 2 {
		t.Fatalf("229 → %+v", first)
	}
	second := Advance(first.Char, []Gain{{Proof: "k2", XP: 1}})
	if second.Char.Level != 3 || second.Char.XP != 0 {
		t.Fatalf("再 1 点 → %+v", second.Char)
	}
	again := Advance(first.Char, []Gain{{Proof: "k1", XP: 229}})
	if again.Char.Level != 2 || again.Char.XP != 119 || again.Accepted != 0 {
		t.Fatalf("重放不该前进 %+v", again)
	}
}

func TestCapTruncates(t *testing.T) {
	before := Char{Level: 199, XP: Need(199) - 1}
	got := Advance(before, []Gain{{Proof: "cap", XP: 2000}})
	if got.Char.Level != 200 || got.Char.XP != 0 || got.Accepted != 1 || got.Truncated != 1999 {
		t.Fatalf("封顶 %+v", got)
	}
	if Budget(200) != 995 || Budget(1) != 0 || Budget(2) != 5 {
		t.Fatalf("预算 1=%d 2=%d 200=%d", Budget(1), Budget(2), Budget(200))
	}
}

func TestEffectiveCompression(t *testing.T) {
	eff, pend, free := Effective(Axes{398, 299, 199, 99}, 22)
	if eff != (Axes{42, 32, 21, 10}) || pend != (Axes{356, 267, 178, 89}) || free != 0 {
		t.Fatalf("压缩 eff=%v pend=%v free=%d", eff, pend, free)
	}
}

func TestAllocateDraft(t *testing.T) {
	got, ok := Allocate(Axes{}, 2, Axes{2, 1, 1, 1})
	if !ok || got != (Axes{2, 1, 1, 1}) {
		t.Fatalf("可投 %+v %v", got, ok)
	}
	if _, ok := Allocate(got, 2, got); ok {
		t.Fatal("重复确认应拒绝")
	}
	if _, ok := Allocate(got, 2, Axes{1, 1, 1, 1}); ok {
		t.Fatal("减点应拒绝")
	}
	if _, ok := Allocate(Axes{}, 1, Axes{1, 0, 0, 0}); ok {
		t.Fatal("一级没有自由点")
	}
	if MasteryTier("skill", 50, 9) != 0 || MasteryTier("skill", 50, 10) != 1 || MasteryTier("skill", 50, 35) != 2 {
		t.Fatalf("熟练档 %d %d %d", MasteryTier("skill", 50, 9), MasteryTier("skill", 50, 10), MasteryTier("skill", 50, 35))
	}
}

func TestLv1WarriorPanel(t *testing.T) {
	naked, ok := Naked(1, 1, 1)
	if !ok || naked != (Axes{10, 10, 10, 10}) {
		t.Fatalf("裸柱 %+v", naked)
	}
	luck, ok := Luck(1, 1, 1)
	if !ok || luck != 9 {
		t.Fatalf("幸 %d", luck)
	}
	if Attack(naked[0], 14) != 40 || MaxHP(1, naked[2], 0) != 240 || MaxMP(1, naked[3], 0) != 108 || Armor(naked[2], 0) != 5 {
		t.Fatalf("面板 攻%d 生%d 法%d 甲%d", Attack(naked[0], 14), MaxHP(1, naked[2], 0), MaxMP(1, naked[3], 0), Armor(naked[2], 0))
	}
	male, _ := Naked(1, 1, 2)
	female, _ := Naked(1, 2, 2)
	if male[0]+male[1]+male[2]+male[3] != female[0]+female[1]+female[2]+female[3] {
		t.Fatal("同级男女自动点总量应相同")
	}
}
