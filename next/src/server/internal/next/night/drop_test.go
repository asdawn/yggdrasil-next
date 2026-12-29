package night

import "testing"

func TestKillGrantsBands(t *testing.T) {
	coin, items := KillGrants(false, 8, 1, 299, 5000, 1199, 0)
	if coin != 260 || len(items) != 2 || items[0].Tpl != 1001001 || items[0].Bind != 0 || items[1].Tpl != 2100001 || items[1].Bind != 1 {
		t.Fatalf("普通双中 %+v coin %d", items, coin)
	}
	coin, items = KillGrants(false, 8, 1, 300, 5000, 1999, 0)
	if coin != 260 || len(items) != 1 || items[0].Tpl != 2100011 {
		t.Fatalf("过了装备线只给药 %+v", items)
	}
	coin, items = KillGrants(false, 40, 1, 300, 5000, 2000, 0)
	if coin != 900 || len(items) != 0 {
		t.Fatalf("空掷仍给币 coin %d %+v", coin, items)
	}
	coin, items = KillGrants(true, 8, 2, 2999, 5000, 0, 0)
	if coin != 1300 || len(items) != 1 || items[0].Tpl != Gear(2, 1) {
		t.Fatalf("精英装 %+v coin %d", items, coin)
	}
	_, items = KillGrants(true, 8, 2, 3000, 5000, 0, 0)
	if len(items) != 0 {
		t.Fatalf("精英过线不该出装 %+v", items)
	}
	_, items = KillGrants(false, 110, 1, 10000, 5000, 0, 0)
	if len(items) != 1 || items[0].Tpl != 2100003 {
		t.Fatalf("大瓶 %+v", items)
	}
	if !OpenHunt("cave.well") || !OpenHunt("cave.gallery") || OpenHunt("sylvan.center") {
		t.Fatal("开放区名单不对")
	}
	if Basis(1, 2, 3, "gear") != Basis(1, 2, 3, "gear") || Basis(1, 2, 3, "gear") == Basis(1, 2, 3, "pot") {
		t.Fatal("掷值应稳定且按种类分开")
	}
	r := Basis(9, 8, 7, "gear")
	if r < 0 || r >= 10000 {
		t.Fatalf("掷值越界 %d", r)
	}
}

func TestSkillKnown(t *testing.T) {
	if !SkillKnown(1, 1, false, false, false, 101) {
		t.Fatal("战士第一招应会")
	}
	if SkillKnown(1, 1, true, false, false, 102) || !SkillKnown(1, 10, true, false, false, 102) {
		t.Fatal("第二招要 10 级和第二本")
	}
	if SkillKnown(2, 1, false, false, false, 101) || SkillKnown(1, 30, true, true, true, 201) {
		t.Fatal("不能放别的职业")
	}
	row, ok := SkillOf(104)
	if !ok || row.Coeff != 12000 || row.Cost(108) != 8 {
		t.Fatalf("战吼 %+v", row)
	}
	fire, ok := SkillOf(201)
	if !ok || fire.Coeff != 13200 || fire.Reach != 6000 {
		t.Fatalf("火球 %+v", fire)
	}
}
