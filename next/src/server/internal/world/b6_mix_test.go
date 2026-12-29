// b6_mix_test.go — P6 B6-5 翅膀合成验收（world 层：配方解析 → 吞件 → roll → 按件结算）。
//
// 钉六类会被玩家骂上论坛的事故：
//
//	① 成功必须**真给翅膀 + 真吞材料**（少一边都是"合成台骗钱"）；
//	② 失败要按每条材料自己的 on_fail 走（1 代保武器、2 代翅膀归 0、3 代掉两级），
//	   一把梭"全吞"或"全保"都错——表里三条规则同时存在；
//	③ 先拦后吞：背包放不下产出件时，一件材料都不许动；
//	④ 赛季锁的代不能被点（err18），点名格不是关键件要出声（err40/14）而不是静默换一件；
//	⑤ 成功率随关键件 +N 上浮并夹在 rate_max（透明度：mix_result.rate 回显本次真值）；
//	⑥ 翅膀给面板的是 absorb，受击结算真减伤（3 代 25% 起，随翼级线性升）。
//
// 概率在这批锚里一律就地改成 0 或 100（loadRepoSpec 每测新建快照），
// 免得为了"必然成功"重跑几十次——那会让锚既慢又脆。
package world

import (
	"math/rand"
	"strings"
	"testing"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/gen"
)

// mixSetup 一张真图 + 一个 warrior + 合成师（ry_mix，func="mix"）。
func mixSetup(t *testing.T, mapKey, npcKey string) (*Map, *Entity, *noteSink, *Entity) {
	t.Helper()
	field := pvpMap(t, mapKey)
	e, es := pvpEnt(t, field, "Ann", 120, 20, 20)
	npc := addNpc(t, field, npcKey, 20.6, 20)
	return field, e, es, npc
}

// forceRate 把某代概率钉死（want=100 必成，0 必败）。
func forceRate(t *testing.T, snap *dataspec.Snapshot, g, want int) {
	t.Helper()
	r := snap.WingByGen(g)
	if r == nil {
		t.Fatalf("[[wing]] gen%d 不存在", g)
	}
	r.RateBase, r.RateMax, r.RatePlusBonus = want, want, 0
}

// give 往背包指定格塞一件（可带强化等级/数量）。
func give(e *Entity, pos, itemID, plus, qty int) {
	if e.char.Bag == nil {
		e.char.Bag = map[int]BagSlot{}
	}
	e.char.Bag[pos] = BagSlot{Item: itemID, Qty: qty, Plus: plus}
}

// bagCount 背包里该 item id 的总数量（含不同格）。
func bagCount(e *Entity, itemID int) int {
	n := 0
	for i := 1; i <= BagCap; i++ {
		if bs := e.char.Bag[i]; bs.Item == itemID {
			n += bs.Qty
		}
	}
	return n
}

// gen1Kit 1 代配方所需材料：谐音石×1 + 本职业 +9 武器 + 隼羽×2（格位固定，断言好写）。
func gen1Kit(t *testing.T, e *Entity, snap *dataspec.Snapshot, weaponPlus int) (gemH, wID, gemF int) {
	t.Helper()
	gemH = itemIDByKey(t, snap, "gem_harmony")
	wID = itemIDByKey(t, snap, "war_sword_t1")
	gemF = itemIDByKey(t, snap, "falcon_feather")
	give(e, 1, gemH, 0, 1)
	give(e, 2, wID, weaponPlus, 1)
	give(e, 3, gemF, 0, 2)
	return
}

func itemIDByKey(t *testing.T, snap *dataspec.Snapshot, key string) int {
	t.Helper()
	for i := range snap.Items.Item {
		if snap.Items.Item[i].Key == key {
			return snap.Items.Item[i].ID
		}
	}
	t.Fatalf("items.toml 无 key %s", key)
	return 0
}

// TestB65MixSuccessEatsAndGivesWing 必成路径：翅膀进包、三样材料一个不剩、回执说清账单。
func TestB65MixSuccessEatsAndGivesWing(t *testing.T) {
	field, e, es, npc := mixSetup(t, "royalia", "ry_mix")
	snap := field.spec.Get()
	forceRate(t, snap, 1, 100)
	gemH, wID, gemF := gen1Kit(t, e, snap, 9)
	wingID := itemIDByKey(t, snap, "wing_falcon")

	field.onMixOp(cmd{kind: cmdMix, eid: e.EID, target: npc.EID, mixGen: 1})

	mx := es.mixes()
	if len(mx) != 1 {
		t.Fatalf("mix_result %d 帧（期望 1）", len(mx))
	}
	got := mx[0]
	if got.Event != 1 || int(got.ItemId) != wingID || got.Gen != 1 {
		t.Fatalf("回执不对：%+v（期望 {gen1,event1,item=%d}）", got, wingID)
	}
	if bagCount(e, wingID) != 1 {
		t.Fatalf("背包里翅膀 %d 件（合成了却没出货）", bagCount(e, wingID))
	}
	if bagCount(e, gemH)+bagCount(e, wID)+bagCount(e, gemF) != 0 {
		t.Fatalf("材料没吞干净：谐音石%d 武器%d 隼羽%d", bagCount(e, gemH), bagCount(e, wID), bagCount(e, gemF))
	}
	if !strings.Contains(got.Text, "合成成功") || !strings.Contains(got.Text, "隼翼") {
		t.Fatalf("账单文案不像人话：%q", got.Text)
	}
	// 出货必须走 bag_delta（客户端不重推全量，漏发=格子看着还是武器）
	hit := false
	for _, bd := range es.bags() {
		if int(bd.ItemId) == wingID && bd.Qty == 1 {
			hit = true
		}
	}
	if !hit {
		t.Fatalf("翅膀未逐格下发 bag_delta：%+v", es.bags())
	}
}

// TestB65MixFailPerMaterialOnFailRules 必败路径：宝石消失、+9 武器原样保留（gen1 keep）。
func TestB65MixFailPerMaterialOnFailRules(t *testing.T) {
	field, e, es, npc := mixSetup(t, "royalia", "ry_mix")
	snap := field.spec.Get()
	forceRate(t, snap, 1, 0)
	gemH, wID, gemF := gen1Kit(t, e, snap, 9)
	wingID := itemIDByKey(t, snap, "wing_falcon")

	field.onMixOp(cmd{kind: cmdMix, eid: e.EID, target: npc.EID, mixGen: 1})

	mx := es.mixes()
	if len(mx) != 1 || mx[0].Event != 2 {
		t.Fatalf("失败回执缺失：%+v", mx)
	}
	if mx[0].Plus != 9 {
		t.Fatalf("plus=%d，期望 9（保留下来的关键件当前翼级/强化等级要回给客户端刷面板）", mx[0].Plus)
	}
	if bagCount(e, gemH) != 0 || bagCount(e, gemF) != 0 {
		t.Fatalf("失败后宝石没损失：谐音石%d 隼羽%d", bagCount(e, gemH), bagCount(e, gemF))
	}
	if bs := e.char.Bag[2]; bs.Item != wID || bs.Plus != 9 {
		t.Fatalf("武器没被保全：%+v（gen1 on_fail=keep）", bs)
	}
	if bagCount(e, wingID) != 0 {
		t.Fatal("失败仍产出了翅膀")
	}
	if !strings.Contains(mx[0].Text, "保全") || !strings.Contains(mx[0].Text, "+9") {
		t.Fatalf("失败账单没交代保留了什么：%q", mx[0].Text)
	}
}

// TestB65MixFailReset0AndDown2 2 代失败把 1 代翅膀打回 +0，3 代失败把 2 代掉两级（同一次失败三种命运）。
func TestB65MixFailReset0AndDown2(t *testing.T) {
	field, e, es, npc := mixSetup(t, "royalia", "ry_mix")
	snap := field.spec.Get()
	snap.Config.Season = 3 // 放行 2/3 代（赛季锁本身另有锚）
	forceRate(t, snap, 2, 0)
	forceRate(t, snap, 3, 0)

	// --- gen2：吃 +7 的 1 代翅膀，失败 reset0 ---
	fal := itemIDByKey(t, snap, "wing_falcon")
	fro := itemIDByKey(t, snap, "wing_frost")
	ba := itemIDByKey(t, snap, "balance_feather")
	give(e, 1, fal, 7, 1)
	give(e, 2, itemIDByKey(t, snap, "frost_feather"), 0, 1)
	give(e, 3, itemIDByKey(t, snap, "gem_harmony"), 0, 1)
	field.onMixOp(cmd{kind: cmdMix, eid: e.EID, target: npc.EID, mixGen: 2})
	if bs := e.char.Bag[1]; bs.Item != fal || bs.Plus != 0 {
		t.Fatalf("2 代失败后 1 代翅膀 =%+v，期望保留但归 +0", bs)
	}
	if mx := es.mixes(); len(mx) != 1 || mx[0].Plus != 0 || mx[0].Event != 2 {
		t.Fatalf("2 代失败回执：%+v", mx)
	}
	if bagCount(e, fro) != 0 {
		t.Fatal("失败仍产出了 2 代翅膀")
	}

	// --- gen3：吃 +7 的 2 代翅膀，失败 down2 ---
	es.reset()
	give(e, 4, fro, 7, 1)
	give(e, 5, ba, 0, 1)
	give(e, 6, itemIDByKey(t, snap, "gem_harmony"), 0, 2)
	give(e, 7, itemIDByKey(t, snap, "war_sword_t1"), 13, 1) // need_slot 1..6 · ≥+13
	field.onMixOp(cmd{kind: cmdMix, eid: e.EID, target: npc.EID, mixGen: 3})
	if bs := e.char.Bag[4]; bs.Item != fro || bs.Plus != 5 {
		t.Fatalf("3 代失败后 2 代翅膀 =%+v，期望 +5（down2）", bs)
	}
	if mx := es.mixes(); len(mx) != 1 || mx[0].Plus != 5 {
		t.Fatalf("3 代失败回执：%+v（plus 要说掉到几了）", mx)
	}
	if !strings.Contains(mx0(es), "+5") {
		t.Fatalf("3 代账单没写降级结果：%q", mx0(es))
	}
}

// mx0 最近一条 mix_result 的账单文案。
func mx0(es *noteSink) string {
	m := es.mixes()
	if len(m) == 0 {
		return ""
	}
	return m[len(m)-1].Text
}

// TestB65MixBagFullRefusesBeforeEating 产出位不够 = 整单拒掉，材料一格都不许动。
func TestB65MixBagFullRefusesBeforeEating(t *testing.T) {
	field, e, es, npc := mixSetup(t, "royalia", "ry_mix")
	snap := field.spec.Get()
	forceRate(t, snap, 1, 100)
	gemH, wID, gemF := gen1Kit(t, e, snap, 9)
	junk := itemIDByKey(t, snap, "potion_hp_s")
	for pos := 4; pos <= BagCap; pos++ {
		give(e, pos, junk, 0, 1)
	}
	before := bagCount(e, gemH) + bagCount(e, wID) + bagCount(e, gemF)

	field.onMixOp(cmd{kind: cmdMix, eid: e.EID, target: npc.EID, mixGen: 1})

	if after := bagCount(e, gemH) + bagCount(e, wID) + bagCount(e, gemF); after != before {
		t.Fatalf("背包满仍吞材料：%d → %d", before, after)
	}
	if len(es.mixes()) != 0 {
		t.Fatal("拒单却回了 mix_result（客户端会以为成了）")
	}
	if codes := es.errCodes(); len(codes) == 0 || codes[0] != ErrBagFull {
		t.Fatalf("错误码 %+v，期望 err13（背包已满）", codes)
	}
}

// TestB65MixKeySlotValidation 点名格：空格 err14、不是关键件 err40、都不许动其它材料。
func TestB65MixKeySlotValidation(t *testing.T) {
	field, e, es, npc := mixSetup(t, "royalia", "ry_mix")
	snap := field.spec.Get()
	forceRate(t, snap, 1, 100)
	gemH, wID, gemF := gen1Kit(t, e, snap, 9)

	field.onMixOp(cmd{kind: cmdMix, eid: e.EID, target: npc.EID, mixGen: 1, mixKey: 9})
	if codes := es.errCodes(); len(codes) == 0 || codes[0] != ErrBagSlotEmpty {
		t.Fatalf("空格当关键件的回执 %+v，期望 err14", codes)
	}
	es.reset()

	field.onMixOp(cmd{kind: cmdMix, eid: e.EID, target: npc.EID, mixGen: 1, mixKey: 1}) // 谐音石格
	if codes := es.errCodes(); len(codes) == 0 || codes[0] != gen.ErrMixKeyBad {
		t.Fatalf("拿宝石当关键件的回执 %+v，期望 err40", codes)
	}
	if bagCount(e, gemH) != 1 || bagCount(e, wID) != 1 || bagCount(e, gemF) != 2 {
		t.Fatalf("被拒的单子仍改了背包：%d/%d/%d", bagCount(e, gemH), bagCount(e, wID), bagCount(e, gemF))
	}
	if len(es.mixes()) != 0 {
		t.Fatal("校验失败仍回 mix_result")
	}
}

// TestB65MixSeasonLock 当前赛季 1：2/3 代点不动（err18），且行照样在菜单里灰显。
func TestB65MixSeasonLock(t *testing.T) {
	field, e, es, npc := mixSetup(t, "royalia", "ry_mix")
	snap := field.spec.Get()
	if snap.Config.Season >= 2 {
		snap.Config.Season = 1
	}
	fal := itemIDByKey(t, snap, "wing_falcon")
	give(e, 1, fal, 9, 1)
	give(e, 2, itemIDByKey(t, snap, "frost_feather"), 0, 1)
	give(e, 3, itemIDByKey(t, snap, "gem_harmony"), 0, 1)

	field.onMixOp(cmd{kind: cmdMix, eid: e.EID, target: npc.EID, mixGen: 2})

	if codes := es.errCodes(); len(codes) == 0 || codes[0] != ErrSeasonLocked {
		t.Fatalf("赛季未开却回了 %+v，期望 err18", codes)
	}
	if bagCount(e, fal) != 1 {
		t.Fatal("被赛季锁住的单子仍吞了 1 代翅膀")
	}
}

// TestB65MixUnknownGen 表里没有的代数：err41（两端表不一致的症状，不是玩家操作错误）。
func TestB65MixUnknownGen(t *testing.T) {
	field, e, es, npc := mixSetup(t, "royalia", "ry_mix")
	field.onMixOp(cmd{kind: cmdMix, eid: e.EID, target: npc.EID, mixGen: 7})
	if codes := es.errCodes(); len(codes) == 0 || codes[0] != gen.ErrMixGenBad {
		t.Fatalf("未知代数回执 %+v，期望 err41", codes)
	}
}

// TestB65MixKeyPick 关键件选格：不点名=自动取最强（成功率最优），点名=照点（玩家有权牺牲差的那件）。
func TestB65MixKeyPick(t *testing.T) {
	field, e, es, npc := mixSetup(t, "royalia", "ry_mix")
	snap := field.spec.Get()
	forceRate(t, snap, 1, 100) // 必成：这样"哪一格被吃掉"是唯一变量
	gen1Kit(t, e, snap, 9)     // 格 2 = +9 武器
	wID := itemIDByKey(t, snap, "war_sword_t1")
	give(e, 4, wID, 12, 1) // 格 4 = +12 武器（两件都过 +9 门槛，才测得出"择优"而不是"择合格"）

	field.onMixOp(cmd{kind: cmdMix, eid: e.EID, target: npc.EID, mixGen: 1})
	if len(es.mixes()) != 1 {
		t.Fatalf("回执 %+v", es.mixes())
	}
	if bs := e.char.Bag[4]; bs.Qty != 0 {
		t.Fatalf("自动选件没吃 +12 那格：%+v", bs)
	}
	if bs := e.char.Bag[2]; bs.Qty != 1 || bs.Plus != 9 {
		t.Fatalf("自动选件连带吃掉了 +9 那格：%+v", bs)
	}

	// 点名 +9（格 2）：+12 必须原样留着——"少赔好武器"是玩家的正当选择
	es.reset()
	give(e, 1, itemIDByKey(t, snap, "gem_harmony"), 0, 1)
	give(e, 3, itemIDByKey(t, snap, "falcon_feather"), 0, 2)
	give(e, 2, wID, 9, 1)
	give(e, 4, wID, 12, 1)
	field.onMixOp(cmd{kind: cmdMix, eid: e.EID, target: npc.EID, mixGen: 1, mixKey: 2})
	if bs := e.char.Bag[2]; bs.Qty != 0 {
		t.Fatalf("点名格没被吃掉：%+v", bs)
	}
	if bs := e.char.Bag[4]; bs.Qty != 1 || bs.Plus != 12 {
		t.Fatalf("点名后仍吃了更好的那件：%+v", bs)
	}
}

// TestB65MixRateEchoesKeyPlus mix_result.rate 回显本次真值（透明度是私服的口碑），
// 且随关键件 +N 上浮、按 rate_max 夹住。这条不钉概率：rate 字段与成败无关。
func TestB65MixRateEchoesKeyPlus(t *testing.T) {
	field, e, es, npc := mixSetup(t, "royalia", "ry_mix")
	snap := field.spec.Get()
	row := snap.WingByGen(1)
	gen1Kit(t, e, snap, 9)

	field.onMixOp(cmd{kind: cmdMix, eid: e.EID, target: npc.EID, mixGen: 1})
	m := es.mixes()
	if len(m) != 1 {
		t.Fatalf("回执 %d 帧", len(m))
	}
	if want := row.RateAt(9); int(m[0].Rate) != want {
		t.Fatalf("rate=%d，期望 RateAt(9)=%d", m[0].Rate, want)
	}
	if int(m[0].Rate) <= row.RateBase {
		t.Fatalf("+9 关键件没抬概率：%d ≤ base %d", m[0].Rate, row.RateBase)
	}
	if got := row.RateAt(999); got > row.RateMax {
		t.Fatalf("rate 未夹上界：%d > %d", got, row.RateMax)
	}

	// 关键件更好（+12）→ 率更高并触到 rate_max 夹子
	es.reset()
	gen1Kit(t, e, snap, 12)
	field.onMixOp(cmd{kind: cmdMix, eid: e.EID, target: npc.EID, mixGen: 1})
	m = es.mixes()
	if len(m) != 1 || int(m[0].Rate) != row.RateAt(12) {
		t.Fatalf("+12 关键件的 rate=%+v，期望 %d", m, row.RateAt(12))
	}
	if int(m[0].Rate) <= row.RateAt(9) {
		t.Fatalf("率没随关键件上升：%d vs %d", m[0].Rate, row.RateAt(9))
	}
	if int(m[0].Rate) > row.RateMax {
		t.Fatalf("率破了 rate_max：%d > %d", m[0].Rate, row.RateMax)
	}
}

// TestB65MixNeedsMixNpc 拿强化台/商店 NPC 点合成：职能复核必须挡住（同 repair_op 口径）。
func TestB65MixNeedsMixNpc(t *testing.T) {
	field, e, es, _ := mixSetup(t, "royalia", "ry_mix")
	snap := field.spec.Get()
	gen1Kit(t, e, snap, 9)
	wrong := addNpc(t, field, "ry_enhance", 20.5, 20)

	field.onMixOp(cmd{kind: cmdMix, eid: e.EID, target: wrong.EID, mixGen: 1})

	if len(es.mixes()) != 0 {
		t.Fatal("非合成师仍完成了合成")
	}
	if texts := es.errsTexts(ErrItemUnknown); len(texts) == 0 || !strings.Contains(texts[0], "翅膀") {
		t.Fatalf("拒绝文案不明：%v", texts)
	}
}

// TestB65MixDistanceGuard 离开 3.5 格后点合成：服务端复核，不看前端面板。
func TestB65MixDistanceGuard(t *testing.T) {
	field, e, es, npc := mixSetup(t, "royalia", "ry_mix")
	snap := field.spec.Get()
	forceRate(t, snap, 1, 100)
	gen1Kit(t, e, snap, 9)
	npc.X, npc.Y = 28, 20

	field.onMixOp(cmd{kind: cmdMix, eid: e.EID, target: npc.EID, mixGen: 1})

	if len(es.mixes()) != 0 {
		t.Fatal("远程合成被放行（客户端能隔墙点）")
	}
	if bagCount(e, itemIDByKey(t, snap, "falcon_feather")) != 2 {
		t.Fatal("距离被拒仍吞了材料")
	}
}

// TestB65NpcMenuWingMask mode=5 的 count/wing_mask：行数=配方条数，掩码=当前赛季开放位。
func TestB65NpcMenuWingMask(t *testing.T) {
	field, e, es, npc := mixSetup(t, "royalia", "ry_mix")
	snap := field.spec.Get()
	rows := len(snap.WingRows())

	field.onNpcTalk(cmd{kind: cmdNpcTalk, eid: e.EID, target: npc.EID})
	ms := es.npcMenus()
	if len(ms) != 1 {
		t.Fatalf("npc_menu %d 帧", len(ms))
	}
	if ms[0].Mode != 5 {
		t.Fatalf("mode=%d，期望 5（合成师）", ms[0].Mode)
	}
	if int(ms[0].Count) != rows {
		t.Fatalf("count=%d，期望配方条数 %d", ms[0].Count, rows)
	}
	if ms[0].WingMask&1 == 0 {
		t.Fatalf("wing_mask=%08b，1 代在当前赛季该是亮的", ms[0].WingMask)
	}
	snap.Config.Season = 3
	es.reset()
	field.onNpcTalk(cmd{kind: cmdNpcTalk, eid: e.EID, target: npc.EID})
	ms = es.npcMenus()
	if len(ms) != 1 || ms[0].WingMask != (1<<rows)-1 {
		t.Fatalf("赛季 3 的 wing_mask=%08b，期望低 %d 位全亮", ms[0].WingMask, rows)
	}
}

// TestB65WingAbsorbPanelAndCombat 翅膀上身后：absorb 进面板帧，受击真减伤（3 代 25% 档）。
func TestB65WingAbsorbPanelAndCombat(t *testing.T) {
	field := pvpMap(t, "royalia")
	snap := field.spec.Get()
	att, _ := pvpEnt(t, field, "Ann", 120, 10, 10)
	vic, vs := pvpEnt(t, field, "Bob", 120, 10.4, 10)
	snap.Config.Dur.WeaponWan, snap.Config.Dur.ArmorWan = 0, 0 // 本锚只看减伤，不掺磨损

	// 面板钉死（recalc 会重写 atk/def，所以覆盖必须在 recalc 之后）
	att.recalc(field)
	vic.recalc(field)
	att.char.atkMin, att.char.atkMax = 101, 101
	vic.char.defP = 1

	mean := func() float64 {
		vs.reset()
		n, sum := 0, 0
		for i := 0; i < 400; i++ {
			vic.HP = vic.MaxHP * 50
			vic.char.defP = 1 // recalc 不在循环里，钉住防具变量
			field.applyHit(att, vic, 1.0, 0, int64(i))
		}
		for _, de := range vs.dmgs() {
			if de.Flags&DFMiss != 0 {
				continue
			}
			n++
			sum += int(de.Dmg)
		}
		if n < 20 {
			t.Fatalf("有效命中样本只有 %d（锚不成立）", n)
		}
		return float64(sum) / float64(n)
	}

	base := mean()
	if vic.char.absorb != 0 {
		t.Fatalf("无翅膀时 absorb=%d", vic.char.absorb)
	}

	wing := snap.WingByGen(3)
	if wing == nil {
		t.Fatal("gen3 配方丢失")
	}
	out := snap.ItemByID(wing.OutItemID)
	if out == nil {
		t.Fatal("gen3 产出件不在 items 表")
	}
	// 门槛降到测试等级（3 代按表要到 180 级）；快照是本测试独占的，不污染别的用例
	out.Level, wing.WearLevel = 1, 1
	// 走真实穿装路径：直接写 ch.Equip + recalc 只改内部状态，char_info 帧永远不发——
	// "数值对了但玩家看不见"正是 B6-3 记过的教训（修理漏发 char_info 同一条）。
	give(vic, 40, wing.OutItemID, 0, 1) // give 只放格子；真正穿上走 equipItem
	field.equipItem(vic, 40)
	want := wing.AbsorbAt(0)
	if vic.char.absorb != want || want <= 0 {
		t.Fatalf("翼级 0 的 absorb=%d，期望表值 %d", vic.char.absorb, want)
	}
	infos := vs.charInfos()
	if len(infos) == 0 || int(infos[len(infos)-1].Absorb) != want {
		t.Fatalf("char_info 帧未带 absorb：%d 帧", len(infos))
	}
	got := mean()
	if ratio := got / base; ratio > 0.80 || ratio < 0.55 {
		t.Fatalf("吸收 %d%% 后的伤害比=%.2f（期望 ≈%.2f）", want, ratio, float64(100-want)/100)
	}

	// 翼级抬吸收（强化台的 per_wing_lev 系数有真身），并且同样要看得见
	vic.char.Bag[41] = BagSlot{Item: wing.OutItemID, Qty: 1, Plus: 9}
	field.equipItem(vic, 41)
	want9 := wing.AbsorbAt(9)
	if vic.char.absorb != want9 || want9 <= want {
		t.Fatalf("翼级 9 的 absorb=%d，期望 %d（+%d/级）", vic.char.absorb, want9, wing.DamageAbsorbPerWingLev)
	}
	infos = vs.charInfos()
	if len(infos) == 0 || int(infos[len(infos)-1].Absorb) != want9 {
		t.Fatalf("换 +9 翅膀后 char_info 仍是旧吸收：%d 帧", len(infos))
	}
}

// TestB65WingEnhanceableNoDurability 翅膀能上强化台（翼级=强化等级），但不吃耐久/修理。
func TestB65WingEnhanceableNoDurability(t *testing.T) {
	field, e, es, _ := mixSetup(t, "royalia", "ry_mix")
	// C3：强化现走 npcGuard 要锻造师职能(func=enhance)；mixSetup 只布了 ry_mix(mix)，补一个贴身锻造师
	smith := addNpc(t, field, "ry_enhance", 20.6, 20)
	snap := field.spec.Get()
	wingID := itemIDByKey(t, snap, "wing_falcon")
	wing := snap.WingByGen(1)
	give(e, 1, wingID, 0, 1)
	// 强化台的材料与钱（enhance 行按 +1 档要宝石；直接改成不要，专注测槽 7 放行）
	row := snap.EnhanceRowFor(1)
	if row == nil {
		t.Fatal("[[enhance]] +1 档缺失")
	}
	row.Materials, row.Resolved = nil, nil
	row.Cost = 0
	row.Rate = 100
	field.onEnhance(cmd{kind: cmdEnhance, eid: e.EID, target: smith.EID, bagSlot: 1})
	if bs := e.char.Bag[1]; bs.Plus != 1 {
		t.Fatalf("翅膀上不了强化台：%+v（翼级就是强化等级，[wing_meta] 的系数才有真身）", bs)
	}
	if len(es.errsTexts(ErrItemUnknown)) > 0 {
		t.Fatalf("槽 7 被当非装备拒绝：%v", es.errsTexts(ErrItemUnknown))
	}
	if mx := snap.DurMax(snap.ItemByID(wingID), 9); mx != 0 {
		t.Fatalf("翅膀有耐久上限 %d（应恒 0：不吃磨损、不进修理清单）", mx)
	}
	if a := wing.AbsorbAt(1); a < wing.DamageAbsorbBase {
		t.Fatalf("AbsorbAt 随翼级递减：%d < base %d", a, wing.DamageAbsorbBase)
	}
}

// TestB65WingNoDurabilityWear 穿着翅膀挨打不掉耐久（防具五件之外的槽不参与磨损）。
func TestB65WingNoDurabilityWear(t *testing.T) {
	field, e, _, _ := mixSetup(t, "royalia", "ry_mix")
	snap := field.spec.Get()
	snap.Config.Dur.ArmorWan = 10000
	wingID := itemIDByKey(t, snap, "wing_falcon")
	e.char.Equip[dataspec.SlotWing] = BagSlot{Item: wingID, Qty: 1}
	e.recalc(field)
	for i := 0; i < 20; i++ {
		field.wearArmorHit(e)
	}
	if bs := e.char.Equip[dataspec.SlotWing]; bs.Dur != 0 {
		t.Fatalf("翅膀被磨损：%+v", bs)
	}
}

// TestB65MixDeterministicUnderSeededRng 同一 seed 同一批格子，两次结算结果一致
// （合成台是"能不能回滚"最敏感的地方：结果抖动=客服永远对不上账）。
func TestB65MixDeterministicUnderSeededRng(t *testing.T) {
	run := func() (uint8, int) {
		m := &Map{
			ID: 1, Key: "royalia", W: 200, H: 200, spec: loadRepoSpec(t),
			entities: map[uint32]*Entity{}, rng: rand.New(rand.NewSource(11)),
		}
		m.terr = NewTerrain(int(m.W), int(m.H), nil)
		e, es := pvpEnt(t, m, "Ann", 120, 20, 20)
		snap := m.spec.Get()
		wID := itemIDByKey(t, snap, "war_sword_t1")
		give(e, 1, itemIDByKey(t, snap, "gem_harmony"), 0, 1)
		give(e, 2, wID, 9, 1)
		give(e, 3, itemIDByKey(t, snap, "falcon_feather"), 0, 2)
		npc := addNpc(t, m, "ry_mix", 20.6, 20)
		m.onMixOp(cmd{kind: cmdMix, eid: e.EID, target: npc.EID, mixGen: 1})
		mx := es.mixes()
		if len(mx) != 1 {
			t.Fatalf("回执 %d 帧", len(mx))
		}
		return mx[0].Event, bagCount(e, itemIDByKey(t, snap, "wing_falcon"))
	}
	a, aw := run()
	b, bw := run()
	if a != b || aw != bw {
		t.Fatalf("同 seed 结果漂移：%d/%d vs %d/%d", a, aw, b, bw)
	}
}
