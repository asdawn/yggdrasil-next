package night

import (
	"path/filepath"
	"testing"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/repo"
)

func TestStrikeGoldens(t *testing.T) {
	hp, armor, attack := Mob(22)
	if hp != 500 || armor != 30 || attack != 108 {
		t.Fatalf("怪 %d %d %d", hp, armor, attack)
	}
	if Resist(30, 22) != 909 || Resist(34, 22) != 1017 {
		t.Fatalf("减伤 %d %d", Resist(30, 22), Resist(34, 22))
	}
	if Strike(250, 10000, 30, 22, 10000, false, true, false) != 227 {
		t.Fatal("普攻")
	}
	if Strike(250, 13500, 30, 22, 10000, false, true, false) != 306 {
		t.Fatal("裂斩对甲 30")
	}
	if Strike(250, 13500, 34, 22, 10000, false, true, false) != 302 {
		t.Fatal("裂斩对甲 34")
	}
	if Raw(230, 13500) != 310 || Raw(230, 22500) != 517 || Raw(230, 13200) != 303 {
		t.Fatal("原值")
	}
	if HitChance(22, 22, 0, 0) != 9000 || Ready(100, 18) != 118 {
		t.Fatal("命中或冷却")
	}
	var heat Heat
	for i := 0; i < 5; i++ {
		heat.Hit(101)
	}
	bonus, shout := heat.Submit(101)
	if heat.V != 0 || bonus != 9000 || shout {
		t.Fatalf("满热 %+v", heat)
	}
	var pots Pots
	pots.HP, pots.Life = 2, 240
	if pots.DrinkHP(0, 240) || pots.HP != 2 {
		t.Fatal("满血不该扣药")
	}
	pots.Life = 100
	if !pots.DrinkHP(0, 240) || pots.Life != 232 || pots.HP != 1 || pots.DrinkHP(50, 240) {
		t.Fatal("血药")
	}
	pots.MP, pots.Mana = 1, 0
	if !pots.DrinkMP(50, 100) || pots.Mana != 60 {
		t.Fatal("法药应另计冷却")
	}
}

func TestBooksAndBag(t *testing.T) {
	learn := NewLearn(1)
	if learn.KeepBook(2200012) != "held" || learn.Known[102] {
		t.Fatal("九级前的书只留着")
	}
	learn.Level = 10
	if learn.KeepBook(2200012) != "learned" || learn.KeepBook(2200012) != "again" {
		t.Fatal("读书")
	}
	if learn.Equip(5, 102) || !learn.Equip(2, 102) || learn.Bar[1] != 102 {
		t.Fatal("槽位")
	}
	var pack Pack
	pack.Bag[0] = &Piece{Tpl: Gear(35, 22), Armor: 12}
	pack.Bag[1] = &Piece{Tpl: goldBoot, Armor: 4}
	if !pack.Wear(0, slotBoot) || pack.Equip[slotBoot].Armor-4 != 8 {
		t.Fatal("厚靴应比金靴多 8 甲")
	}
	pack.Fill(1)
	if !pack.Wear(1, slotBoot) || !pack.Equip[slotBoot].Bound || pack.Equip[slotBoot].Armor != 4 {
		t.Fatal("满包应能换成金靴并绑定")
	}
	var hands Pack
	hands.Equip[slotMain] = &Piece{Tpl: 1}
	hands.Equip[slotOff] = &Piece{Tpl: 2}
	hands.Fill(9)
	hands.Bag[0] = &Piece{Tpl: Gear(21, 1), TwoHand: true}
	if hands.Wear(0, slotMain) || hands.Equip[slotMain].Tpl != 1 || hands.Equip[slotOff].Tpl != 2 {
		t.Fatal("双手同时卸两件，少一格应拒绝")
	}
	var bow Pack
	bow.Equip[slotMain] = &Piece{Bow: true}
	bow.Bag[0] = &Piece{Quiver: true}
	if !bow.Wear(0, slotOff) {
		t.Fatal("弓应能配箭袋")
	}
	var sword Pack
	sword.Equip[slotMain] = &Piece{}
	sword.Bag[0] = &Piece{Quiver: true}
	if sword.Wear(0, slotOff) {
		t.Fatal("剑不配箭袋")
	}
}

func TestFieldPartyAndLoot(t *testing.T) {
	if ok, clear := Enter("grassland.farm"); !ok || clear {
		t.Fatal("农田应能进且没有通关")
	}
	if ok, _ := Enter("cave.gallery"); !ok || !Listed("cave.gallery") {
		t.Fatal("回廊应开放")
	}
	if ReturnTown(false, false, false) == "" || ReturnTown(true, false, false) != "" {
		t.Fatal("回城")
	}
	wall := map[[2]int]bool{{2, 0}: true}
	if !Blocked(wall, [2]int{0, 0}, [2]int{4, 0}) || Blocked(wall, [2]int{0, 1}, [2]int{4, 1}) {
		t.Fatal("穿墙")
	}
	var party Party
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		if !party.Join(id) {
			t.Fatal("五人应能进")
		}
	}
	if party.Join("f") || !SmallRun(3) || SmallRun(4) {
		t.Fatal("超员")
	}
	party.Disconnect("a", 500)
	if party.Leader != "b" || !party.Rejoin("a", 1699) || party.Leader != "a" {
		t.Fatal("保位应在 1699 恢复队长")
	}
	party.Disconnect("a", 500)
	if party.Rejoin("a", 1700) {
		t.Fatal("1700 已过保位")
	}
	if Ground(4999, "other", "me", "p", true) || !Ground(5000, "mate", "me", "p", true) || !Ground(10000, " stranger", "me", "p", false) {
		t.Fatal("归属窗")
	}
	win, lose := Race("one", "two")
	if win != "one" || lose != "" {
		t.Fatal("同抢")
	}
	box := Inbox{Items: []int{1073022}}
	if !box.Take(0) || box.Take(0) {
		t.Fatal("待领柜只出一次")
	}
}

func TestQuestCaravanWellHero(t *testing.T) {
	var hunt Hunt
	for i := 0; i < 10; i++ {
		hunt.Beast()
	}
	if hunt.Ready() || hunt.ChooseKit("stand") {
		t.Fatal("缺兽牙不该完成")
	}
	for i := 0; i < 5; i++ {
		hunt.Fang()
	}
	if !hunt.ChooseKit("move") || hunt.ChooseKit("stand") || !hunt.Third("clear") || hunt.Third("escort") || !hunt.Fourth() || hunt.Fourth() {
		t.Fatal("委托发书")
	}
	warn, spawn := Shift(25)
	if !warn || spawn {
		t.Fatal("预告")
	}
	_, spawn = Shift(30)
	if !spawn {
		t.Fatal("发车")
	}
	ok, full, seg := Escort(0, 1, false)
	if ok || full || !seg {
		t.Fatal("失败仍留段奖")
	}
	ok, full, _ = Escort(1, 1, true)
	if !ok || !full {
		t.Fatal("关键救援应给整箱")
	}
	ride, box := Shuttle(true, true, false)
	if !ride || box {
		t.Fatal("未参战只能搭车")
	}
	if Phase("open", 30, 100) != "echo" || Phase("drag", 0, 100) != "drag" || Routes(1) != 1 || Routes(3) != 2 {
		t.Fatal("西井阶段")
	}
	pick, quest, supply := Wipe(2, 1, 5)
	if pick != 2 || quest != 1 || supply != 0 {
		t.Fatal("灭团")
	}
	var offer Offer
	if _, _, _, ok := offer.Create(2, 16, 200); ok {
		t.Fatal("关表不能建英灵")
	}
	offer.Enabled = true
	job, level, rank, ok := offer.Create(2, 16, 200)
	if !ok || job != 90 || level != 1 || rank != 0 {
		t.Fatal("英灵应从一级零阶开始，忽略客户端等级")
	}
	if Recall(123456, 183455) || !Recall(123456, 183456) {
		t.Fatal("重召")
	}
	if Parry(100, 102) != "完美" || Parry(100, 103) != "普通" || Parry(100, 110) != "过期" {
		t.Fatal("回锋")
	}
	if !PinOpen(100, 179) || PinOpen(100, 180) || SlashMark(false, true) != 1 || SlashMark(true, true) != 1 {
		t.Fatal("星钉或连斩")
	}
}

func TestFocusShopAndZones(t *testing.T) {
	if !Reach(1750, 1750) || Reach(1760, 1750) {
		t.Fatal("1.75 应中，1.76 应拒")
	}
	if CapTargets(7, 6) != 6 || ResourceUnits(20, 5, true) != 2100 || ResourceUnits(20, 5, false) != 2000 {
		t.Fatal("目标上限或资源")
	}
	var boot Focus
	boot.Boot = true
	for t := 1; t <= 60; t++ {
		boot.Tick(t, false)
	}
	if boot.F != 3 || !boot.Armed {
		t.Fatalf("60 拍 %+v", boot)
	}
	for t := 100; t <= 119; t++ {
		boot.Tick(t, true)
	}
	if boot.F != 3 {
		t.Fatalf("119 应保持三格 %+v", boot)
	}
	for t := 120; t <= 129; t++ {
		boot.Tick(t, true)
	}
	if boot.F != 2 {
		t.Fatalf("129 应掉到两格 %+v", boot)
	}
	var bare Focus
	for t := 1; t <= 60; t++ {
		bare.Tick(t, false)
	}
	for t := 100; t <= 109; t++ {
		bare.Tick(t, true)
	}
	if bare.F != 2 {
		t.Fatalf("无靴 109 %+v", bare)
	}
	coins, ok := Pay(500, 100, false)
	if ok || coins != 500 {
		t.Fatal("未确认不扣")
	}
	coins, ok = Pay(500, 100, true)
	if !ok || coins != 400 {
		t.Fatal("确认后扣 100")
	}
	locked, ok := LockSmall([]string{"a", "b", "c"})
	if !ok || len(locked) != 3 {
		t.Fatal("三人应锁上")
	}
	if _, ok := LockSmall([]string{"a", "b", "c", "d"}); ok {
		t.Fatal("四人小本应拒绝")
	}
	seen := map[int]bool{}
	if !Once(seen, 30) || Once(seen, 30) {
		t.Fatal("班次不重发")
	}
	sx, sy, ok := Spawn("grassland.farm")
	if !ok || MobAt("grassland.farm", sx, sy) || !MobAt("grassland.farm", 6, 1) {
		t.Fatal("农田出生点不该有怪")
	}
	if _, _, ok := Spawn("cave.gallery"); !ok {
		t.Fatal("回廊应有出生格")
	}
	var basket Basket
	basket.Depart()
	if !basket.Take() || basket.Take() {
		t.Fatal("一篓只取一次")
	}
	basket.Depart()
	if !basket.Take() {
		t.Fatal("再次出发应再给一篓")
	}
	pack, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	layout, ok := pack.Runes.Fit(23, []int{2000031, 2000032})
	if !ok || layout.Combo != "wind_echo" {
		t.Fatalf("组合 %v %s", ok, layout.Combo)
	}
	skill, coeff, ok := pack.Runes.ComboQuote(layout.Combo)
	if !ok || skill != 301 || coeff != 4000 {
		t.Fatalf("报价 %d %d", skill, coeff)
	}
	if Raw(250, 12800) != 320 || EchoCoeff(12800) != 5120 {
		t.Fatal("箭影用原系数的 4000/10000")
	}
	actors := []Actor{
		{Key: 2, X: 5, Y: 0, Direct: true, Visible: true, Legal: true},
		{Key: 9, X: 3, Y: 1, Visible: true, Legal: true},
		{Key: 4, X: 3, Y: 1, Visible: true, Legal: true},
		{Key: 7, X: 8, Y: 0, Visible: true, Legal: true},
	}
	id, ok := EchoPick(5, 0, actors)
	if !ok || id != 4 {
		t.Fatalf("箭影应选更近且键更小的 4，得到 %d", id)
	}
	if ChargeTicks(30, 30, 6) != 25 {
		t.Fatal("蓄力应按延时折算")
	}
	var wind Wind
	wind.Fired()
	wind.Fired()
	if wind.Take() != 4 || wind.Take() != 0 {
		t.Fatal("箭影加拍不叠加")
	}
	extend, shield, until := Rock(10, 0, true, true, true, 10000)
	if extend != 3 || shield != 300 || until != 130 {
		t.Fatalf("岩脊 %+v", []int{extend, shield, until})
	}
	if e, s, u := Rock(20, 130, true, true, true, 10000); e != 0 || s != 0 || u != 130 {
		t.Fatalf("冷却中不应再触发 %d %d %d", e, s, u)
	}
	var tide Tide
	if mana, extra := tide.Cast("冰", 0, true); mana != 10000 || extra != 10000 || tide.Elem != "冰" {
		t.Fatal("第一发不吃费率")
	}
	if mana, _ := tide.Cast("冰", 99, true); mana != 8500 {
		t.Fatal("冰接冰")
	}
	tide.At = 200
	tide.Elem = "冰"
	if _, extra := tide.Cast("火", 299, true); extra != 8000 {
		t.Fatal("换系")
	}
	tide.At = 400
	if mana, extra := tide.Cast("冰", 500, true); mana != 10000 || extra != 10000 {
		t.Fatal("满 100 拍应失效")
	}
	before := tide.Elem
	tide.Cast("雷", 10, false)
	if tide.Elem != before {
		t.Fatal("空放不推进")
	}
	if x, y, ok := Step("grassland.farm", 2, 1, 1, 0); ok || x != 2 || y != 1 {
		t.Fatal("农田墙")
	}
	if x, y, ok := Step("grassland.farm", 2, 2, 1, 0); !ok || x != 3 || y != 2 {
		t.Fatal("绕墙")
	}
	if _, _, ok := Step("tower.f01", 1, 1, 1, 0); ok {
		t.Fatal("塔内私场不应直接进入")
	}
}

func TestIceMeteorBookAndCastAgree(t *testing.T) {
	l := NewLearn(2)
	l.Level = 29
	for i := 0; i < 2; i++ {
		if l.KeepBook(2200034) != "held" || l.Held[2200034] != 1 || SkillKnown(2, l.Level, true, true, true, 204) {
			t.Fatal("early ice meteor or repeated book")
		}
	}
	l.Level++
	if l.KeepBook(2200034) != "learned" || !l.Equip(4, 204) || !SkillKnown(2, l.Level, true, true, true, 204) || SkillKnown(2, l.Level, true, true, false, 204) {
		t.Fatal("Lv.30 book/learn/equip/cast disagree")
	}
}
