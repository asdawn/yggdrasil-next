// b6_buff_test.go — P6 B6-4 消耗品与临时增益验收（判据：喝药有曲线、buff 到期回退）。
//
// 钉六件事，每件都对应一类"玩家会说谎"的表现：
//
//	① 治疗量必须**按缺口截断**（不截断=满血喝药也在涨，UI 血条会瞬间超过上限）；
//	② 被拒必须**出声且不吞货**（静默 = "服务器吞操作"；扣了药又报错 = 更糟）；
//	③ 公共冷却是**一条**闸门（连饮回满 = 挂机脚本的根基，也是数值 04 号刻意保留的痛点）；
//	④ 增益动面板就要重发 char_info，且**同源刷新不叠层**（叠层让"再喝一瓶"变成数值投资）；
//	⑤ 位满时"药喝了、buff 没上"要分开说清（治疗已生效，不能整笔报失败）；
//	⑥ 到期由服务端推 remain=0 收尾并让面板回落（客户端倒计时只是视觉，不是裁决）。
package world

import (
	"testing"
	"time"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/gen"
)

// giveBag 往背包放 n 件某 key 的物品（走真实 id，别造不存在的 id：ItemByID 查不到就是静默 no-op）。
func giveBag(t *testing.T, m *Map, e *Entity, key string, pos, qty int) *dataspec.Item {
	t.Helper()
	it := m.spec.Get().ItemByKey(key)
	if it == nil {
		t.Fatalf("items.toml 无 %s", key)
	}
	if e.char.Bag == nil {
		e.char.Bag = map[int]BagSlot{} // newPlayerEnt 不建背包（进场链路才建），锚里自己补
	}
	e.char.Bag[pos] = BagSlot{Item: it.ID, Qty: qty}
	return it
}

// hurt 把血量压到 pct%（治疗锚要"有缺口"才成立；pvpEnt 造出来是满血满蓝）。
func hurt(e *Entity, pct int) {
	e.HP = e.MaxHP * pct / 100
	e.MP = e.MaxMP * pct / 100
}

func TestB64PotionHealCurveAndCap(t *testing.T) {
	field := pvpMap(t, "grassland")
	e, as := pvpEnt(t, field, "Ann", 60, 10, 10)
	it := giveBag(t, field, e, "potion_hp_s", 1, 3)
	hurt(e, 20)
	from, want := e.HP, e.MaxHP*20/100+it.HealHP

	field.useItem(e, 1)
	if e.HP != want {
		t.Fatalf("喝血后 HP = %d，期望 %d（起点 %d + 回复 %d）", e.HP, want, from, it.HealHP)
	}
	if bs := e.char.Bag[1]; bs.Qty != 2 {
		t.Fatalf("剩余数量 %d，期望 2（一次只消耗一件）", bs.Qty)
	}
	if len(as.errCodes()) != 0 {
		t.Fatalf("正常喝药却回了错误：%+v", as.errCodes())
	}
	// bag_delta 必须可见（客户端靠它把格子数量改过来，漏发=喝药后背包数字不动）
	var saw bool
	for _, bd := range as.bags() {
		if bd.Zone == 0 && bd.Slot == 1 && bd.Qty == 2 {
			saw = true
		}
	}
	if !saw {
		t.Fatal("没收到 bag_delta(qty=2)（增量没下发=要重开背包才更新）")
	}
	if n, _ := as.got(gen.MsgNotice); len(n) == 0 {
		t.Fatal("喝药没有 toast（静默生效在玩家眼里等于“没反应”）")
	}
	// 溢出截断：留 1 点缺口喝大药，HP 只能到上限，不能"血条比上限长"
	e.char.potionUntilMs = 0
	giveBag(t, field, e, "potion_hp_l", 2, 1)
	e.HP = e.MaxHP - 1
	field.useItem(e, 2)
	if e.HP != e.MaxHP {
		t.Fatalf("溢出未截断：HP = %d / 上限 %d", e.HP, e.MaxHP)
	}
}

// TestB64UseRejectedIsLoudAndKeepsGoods 满血喝药：回 err37，且药一瓶不少、格子不抖。
// 这条同时挡住"脚本把药水当心跳包刷"——刷不出冷却，也刷不掉货。
func TestB64UseRejectedIsLoudAndKeepsGoods(t *testing.T) {
	field := pvpMap(t, "grassland")
	e, as := pvpEnt(t, field, "Ann", 60, 10, 10)
	giveBag(t, field, e, "potion_hp_s", 1, 5) // 满血满蓝（pvpEnt 出厂态）

	field.useItem(e, 1)
	codes := as.errCodes()
	if len(codes) == 0 || codes[len(codes)-1] != gen.ErrUseDenied {
		t.Fatalf("满血喝药应回 err37，实际 %+v", codes)
	}
	if bs := e.char.Bag[1]; bs.Qty != 5 {
		t.Fatalf("被拒仍扣了货：qty = %d（应为 5）", bs.Qty)
	}
	if len(as.bags()) != 0 {
		t.Fatal("被拒却下发了 bag_delta（客户端格子会闪一下，读成“掉了一瓶”）")
	}
	if e.char.potionUntilMs != 0 {
		t.Fatal("被拒还占用了公共冷却（满血点一下就把后续真喝挡在外面）")
	}
}

// TestB64SharedPotionCooldown 连续喝第二瓶 → err38 且不扣货；冷却过后可再喝。
// 冷却是**跨件共用**的一条：红药刚下肚就喝蓝药同样挡（防"三格轮询秒回满"）。
func TestB64SharedPotionCooldown(t *testing.T) {
	field := pvpMap(t, "grassland")
	e, as := pvpEnt(t, field, "Ann", 60, 10, 10)
	giveBag(t, field, e, "potion_hp_s", 1, 2)
	giveBag(t, field, e, "potion_mp_s", 2, 2)
	hurt(e, 20)

	field.useItem(e, 1) // 第一次成功
	if e.char.potionUntilMs <= time.Now().UnixMilli() {
		t.Fatalf("第一次使用后没立冷却（potionUntilMs = %d）", e.char.potionUntilMs)
	}
	e.HP = e.MaxHP / 2
	field.useItem(e, 1) // 同件连喝
	e.MP = e.MaxMP / 2
	field.useItem(e, 2) // 换一件蓝药（关键：冷却是共用的，不是每件一条）
	codes := as.errCodes()
	if len(codes) < 2 || codes[len(codes)-1] != gen.ErrUseCool || codes[len(codes)-2] != gen.ErrUseCool {
		t.Fatalf("冷却期内两次使用都应回 err38，实际 %+v", codes)
	}
	if bs := e.char.Bag[1]; bs.Qty != 1 {
		t.Fatalf("被冷却挡下仍扣货：红药 qty = %d（应为 1）", bs.Qty)
	}
	if bs := e.char.Bag[2]; bs.Qty != 2 {
		t.Fatalf("蓝药被冷却挡下却掉了：qty = %d（应为 2）", bs.Qty)
	}
	// 冷却到点：不该"看起来还在挡"——把时间往前挪，同件必须能再喝
	e.char.potionUntilMs = time.Now().UnixMilli() - 1
	e.HP = e.MaxHP / 2
	before := e.HP
	field.useItem(e, 1)
	if e.HP <= before {
		t.Fatalf("冷却过期后仍喝不下去（HP %d → %d）", before, e.HP)
	}
}

// TestB64AtkBuffRaisesPanelAndExpires 增益上栈 → 面板涨 + buff_sync + char_info 重发；
// 到期 → 面板回落 + remain=0 收尾帧。漏任何一环，玩家读到的都是"假药"。
func TestB64AtkBuffRaisesPanelAndExpires(t *testing.T) {
	field := pvpMap(t, "grassland")
	e, as := pvpEnt(t, field, "Ann", 60, 10, 10)
	it := giveBag(t, field, e, "elixir_atk", 1, 1)
	baseMin, baseMax := e.char.atkMin, e.char.atkMax

	field.useItem(e, 1)
	if e.char.atkMin != baseMin+it.BuffVal || e.char.atkMax != baseMax+it.BuffVal {
		t.Fatalf("攻击面板没跟着涨：%d~%d → %d~%d（+%d 期望）",
			baseMin, baseMax, e.char.atkMin, e.char.atkMax, it.BuffVal)
	}
	bufs := as.buffs()
	if len(bufs) != 1 {
		t.Fatalf("buff_sync 帧数 = %d，期望 1", len(bufs))
	}
	b := bufs[0]
	if b.Src != uint16(it.ID) || b.Kind != dataspec.BuffAtk || b.Val != uint16(it.BuffVal) {
		t.Fatalf("buff_sync 内容不对：src=%d kind=%d val=%d", b.Src, b.Kind, b.Val)
	}
	if b.DurMs != uint32(it.BuffDurS)*1000 || b.RemainMs == 0 || b.RemainMs > b.DurMs {
		t.Fatalf("时长帧不对：dur=%d remain=%d（表 %d 秒）", b.DurMs, b.RemainMs, it.BuffDurS)
	}
	if infos := as.charInfos(); len(infos) == 0 || infos[len(infos)-1].AtkMin != uint16(baseMin+it.BuffVal) {
		t.Fatalf("没重发 char_info 或面板值仍旧：%+v", infos)
	}

	// 到期：服务端推 remain=0 收尾 + 面板回落（不是等客户端自己数完）
	e.char.buffs[0].untilMs = time.Now().UnixMilli() - 1
	as.reset()
	field.buffTick(1)
	if e.char.atkMin != baseMin || e.char.atkMax != baseMax {
		t.Fatalf("到期后攻击没回落：%d~%d（应回到 %d~%d）", e.char.atkMin, e.char.atkMax, baseMin, baseMax)
	}
	tail := as.buffs()
	if len(tail) != 1 || tail[0].RemainMs != 0 {
		t.Fatalf("到期缺 remain=0 收尾帧：%+v", tail)
	}
	if infos := as.charInfos(); len(infos) == 0 || infos[len(infos)-1].AtkMin != uint16(baseMin) {
		t.Fatalf("到期没重发面板：%+v", infos)
	}
	if n, _ := as.got(gen.MsgNotice); len(n) == 0 {
		t.Fatal("到期没提示（玩家不会知道“刚才那 12 点攻没了”）")
	}
	// 清干净后再 tick 一次：不该重复发收尾帧（每帧都推会让 UI 一直闪"加成结束"）
	as.reset()
	field.buffTick(2)
	if len(as.buffs()) != 0 || len(as.charInfos()) != 0 {
		t.Fatal("已清空的增益被重复结算")
	}
}

// TestB64SameSourceRefreshesWithoutStacking 同源（同一 items.id）再喝 = 刷新时长，
// 不叠层、不占新格。叠层的后果是"面板要回退两次才干净"，内测阶段解释不清。
func TestB64SameSourceRefreshesWithoutStacking(t *testing.T) {
	field := pvpMap(t, "grassland")
	e, as := pvpEnt(t, field, "Ann", 60, 10, 10)
	it := giveBag(t, field, e, "elixir_atk", 1, 2)
	base := e.char.atkMin

	field.useItem(e, 1)
	stale := e.char.buffs[0].untilMs - 5000 // 假装已走 5 秒（两次 use 落在同一毫秒时，刷新后的
	e.char.buffs[0].untilMs = stale         // untilMs 与原来一模一样——不制造时间差就等于没测"刷新"）
	e.char.potionUntilMs = 0                // 跳过冷却（本锚只看叠层语义，不看闸门）
	giveBag(t, field, e, "elixir_atk", 1, 1)
	field.useItem(e, 1)

	if e.char.atkMin != base+it.BuffVal {
		t.Fatalf("两瓶同药叠成了 %d 攻（基础 %d + 单瓶 %d）", e.char.atkMin, base, it.BuffVal)
	}
	n := 0
	for i := range e.char.buffs {
		if e.char.buffs[i].kind != 0 {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("同源占了 %d 格，期望 1", n)
	}
	if second := e.char.buffs[0].untilMs; second <= stale {
		t.Fatalf("第二瓶没刷新时长（%d → %d）", stale, second)
	}
	if bufs := as.buffs(); len(bufs) != 2 || bufs[0].Src != bufs[1].Src {
		t.Fatalf("同源刷新应发两帧同 src：%d 帧", len(bufs))
	}
}

// TestB64BuffSlotsFull 位满时新增益被拒（err39），但**治疗那部分已经生效**：
// 提示必须说清"药喝了、这条没上"，而不是整笔报失败（否则玩家以为白喝）。
// 同时验证不挤掉旧条目——挤掉等于玩家没同意就换 buff。
func TestB64BuffSlotsFull(t *testing.T) {
	field := pvpMap(t, "grassland")
	snap := field.spec.Get()
	e, as := pvpEnt(t, field, "Ann", 60, 10, 10)
	now := time.Now().UnixMilli()
	rule := snap.Config.Buff
	for i := 0; i < rule.MaxSlots; i++ { // 先占满（src 用不存在的物品号，纯占位）
		e.char.buffs[i] = buffSlot{kind: dataspec.BuffAtk, src: uint16(9000 + i), val: 1, untilMs: now + 60_000}
	}
	keep := append([]buffSlot(nil), e.char.buffs[:rule.MaxSlots]...)
	atk0 := e.char.atkMin

	hpIt := giveBag(t, field, e, "potion_hp_s", 1, 1)
	elIt := giveBag(t, field, e, "elixir_atk", 2, 1)
	_ = hpIt
	hurt(e, 50)
	// 造一件"既回血又带增益"的合成行，才能同时验到"治疗生效 + 增益被拒"
	el := *snap.ItemByKey(elIt.Key)
	el.HealHP = 30
	field.useConsumable(e, &el, 2)

	codes := as.errCodes()
	if len(codes) == 0 || codes[len(codes)-1] != gen.ErrBuffFull {
		t.Fatalf("位满应回 err39，实际 %+v", codes)
	}
	if e.HP <= e.MaxHP*50/100 {
		t.Fatalf("治疗没生效（HP = %d）：位满不该把瞬回一起挡掉", e.HP)
	}
	if len(e.char.Bag) != 1 {
		t.Fatalf("增益被拒后物品不该退回背包（也不该多扣），现有格 %d", len(e.char.Bag))
	}
	for i := 0; i < rule.MaxSlots; i++ {
		if e.char.buffs[i] != keep[i] {
			t.Fatalf("旧增益第 %d 格被挤掉了（%+v → %+v）：换 buff 必须玩家自己决定", i, keep[i], e.char.buffs[i])
		}
	}
	if e.char.atkMin != atk0 {
		t.Fatalf("被拒的增益仍改了面板：%d → %d", atk0, e.char.atkMin)
	}
	if len(as.buffs()) != 0 {
		t.Fatal("被拒仍下发了 buff_sync（UI 会长出一条假 buff）")
	}
	if n, _ := as.got(gen.MsgNotice); len(n) == 0 {
		t.Fatal("err39 之外还该有一条“药喝了但这条没上”的提示")
	}
}

// TestB64SpdBuffShortensAttackDelay 攻速剂走的是同一条 attackRate 式子（加在 eqSpd 位置），
// 不是另开一条通道——否则 F1 面板与出手间隔会各说各话。
func TestB64SpdBuffShortensAttackDelay(t *testing.T) {
	field := pvpMap(t, "grassland")
	e, _ := pvpEnt(t, field, "Ann", 60, 10, 10)
	it := giveBag(t, field, e, "elixir_spd", 1, 1)
	as0, ms0, tk0 := e.char.asRating, e.char.atkMS, e.char.atkDelay

	field.useItem(e, 1)
	if e.char.asRating <= as0 {
		t.Fatalf("AS 没涨：%d → %d（+%d）", as0, e.char.asRating, it.BuffVal)
	}
	if e.char.atkMS >= ms0 || e.char.atkDelay >= tk0 {
		t.Fatalf("出手间隔没缩短：%dms/%dtick → %dms/%dtick", ms0, tk0, e.char.atkMS, e.char.atkDelay)
	}
	// 到期回落（与攻击档同一条路径，别只测一半）
	e.char.buffs[0].untilMs = time.Now().UnixMilli() - 1
	field.buffTick(1)
	if e.char.asRating != as0 || e.char.atkMS != ms0 {
		t.Fatalf("到期后攻速没回落：%d/%d（应 %d/%d）", e.char.asRating, e.char.atkMS, as0, ms0)
	}
}

// TestB64DefBuffAndSyncOnEnter 防御档加算 + 跳图/接管补发：
// 补发漏了的表现是"buff 还在加属性但 UI 一条不显示"（B6-2 syncSkillCd 同构教训）。
func TestB64DefBuffAndSyncOnEnter(t *testing.T) {
	field := pvpMap(t, "grassland")
	e, as := pvpEnt(t, field, "Ann", 60, 10, 10)
	it := giveBag(t, field, e, "elixir_def", 1, 1)
	def0 := e.char.defP

	field.useItem(e, 1)
	if e.char.defP != def0+it.BuffVal {
		t.Fatalf("防御没涨：%d → %d（+%d）", def0, e.char.defP, it.BuffVal)
	}
	as.reset()
	field.syncBuffs(e)
	bufs := as.buffs()
	if len(bufs) != 1 {
		t.Fatalf("进场补发 %d 帧，期望 1", len(bufs))
	}
	if bufs[0].RemainMs == 0 || bufs[0].RemainMs > bufs[0].DurMs {
		t.Fatalf("补发时长不合理：dur=%d remain=%d", bufs[0].DurMs, bufs[0].RemainMs)
	}
	// 过期条目不补发（否则新端立刻画出一条已经没了的 buff）
	e.char.buffs[0].untilMs = time.Now().UnixMilli() - 1
	as.reset()
	field.syncBuffs(e)
	if len(as.buffs()) != 0 {
		t.Fatal("已过期的增益被补发")
	}
}

// TestB64RecalcWithoutBuffIsUnchanged 零增益时 recalc 必须与 B6-3 完全同值——
// 这条是"加成栈没有偷偷改基线"的回归锁（老测试全靠面板数字对账，基线一动全乱）。
func TestB64RecalcWithoutBuffIsUnchanged(t *testing.T) {
	field := pvpMap(t, "grassland")
	e, _ := pvpEnt(t, field, "Ann", 60, 10, 10)
	snap := field.spec.Get()
	wid := durItemID(t, snap, SlotWeapon)
	e.char.Equip[SlotWeapon] = BagSlot{Item: wid, Qty: 1}
	e.recalc(field)
	want := *e.char
	e.char.buffs[0] = buffSlot{kind: dataspec.BuffAtk, src: 9999, val: 5, untilMs: time.Now().UnixMilli() - 1}
	e.recalc(field)
	if e.char.atkMin != want.atkMin || e.char.atkMax != want.atkMax ||
		e.char.defP != want.defP || e.char.atkMS != want.atkMS {
		t.Fatalf("过期条目仍在加算：%d~%d/%d/%dms（基线 %d~%d/%d/%dms）",
			e.char.atkMin, e.char.atkMax, e.char.defP, e.char.atkMS,
			want.atkMin, want.atkMax, want.defP, want.atkMS)
	}
}
