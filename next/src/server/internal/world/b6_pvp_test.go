// b6_pvp_test.go — P6 B6 最小 PK 验收（判据：王都内打不动人、野外能红名且掉装备代价可复现）。
//
// 为什么在 world 包内直调而不全走网络：PK 裁决是**每一处出手入口**都得过的规则
// （act=1 / act=2 / AoE 索敌 / 自动索敌），网络测试只能覆盖其中一条，漏一条就是"某条路径能绕过安全区"。
// 这里把规则本身钉死，网络侧另有一条 err34 端到端锚（agent/b6_test.go）。
package world

import (
	"encoding/json"
	"math/rand"
	"strconv"
	"strings"
	"testing"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/gen"
)

// pvpMap 手工建一张**真实 dataspec 图**（不起 actor，tick 由测试推进）。
// 必须用真图 key：安全区/开放 PK 都查 maps.toml，假 key 会绕过图裁决，测不到"王都打不动人"。
func pvpMap(t *testing.T, key string) *Map {
	t.Helper()
	s := loadRepoSpec(t)
	mp := s.Get().MapByKey(key)
	if mp == nil {
		t.Fatalf("maps.toml 缺图 %s", key)
	}
	m := &Map{
		ID: uint16(mp.ID), Key: key, W: float64(mp.W), H: float64(mp.H),
		Birth:    [2]float64{float64(mp.BirthX), float64(mp.BirthY)},
		spec:     s,
		entities: map[uint32]*Entity{},
		rng:      rand.New(rand.NewSource(7)),
	}
	m.terr = NewTerrain(int(m.W), int(m.H), nil)
	return m
}

// pvpEnt 造一个已进图玩家（recalc 出面板，sink 收下行）。
func pvpEnt(t *testing.T, m *Map, name string, level int, x, y float64) (*Entity, *noteSink) {
	t.Helper()
	snap := m.spec.Get()
	cls := classByKey(t, snap, "warrior")
	e := newPlayerEnt(cls, m.spec)
	e.Name = name
	e.char.Name = name
	e.char.Level = level
	e.EID = m.allocEID(KindPlayer)
	snk := newNoteSink()
	e.sink = snk
	e.recalc(m)
	e.HP, e.MP = e.MaxHP, e.MaxMP
	e.X, e.Y = x, y
	m.mu.Lock()
	m.entities[e.EID] = e
	m.order = append(m.order, e.EID)
	m.mu.Unlock()
	return e, snk
}

// equipIDBySlot 取该装备槽上的一件真实装备 id。不能凭空造 id：spawnDrop 查不到 items 行
// 会静默返回 nil，测试就成了"永远不掉"，看不出爆装逻辑本身对不对。
func equipIDBySlot(t *testing.T, snap *dataspec.Snapshot, slot int) int {
	t.Helper()
	for i := range snap.Items.Item {
		if it := &snap.Items.Item[i]; it.Slot == slot && it.Def > 0 {
			return it.ID
		}
	}
	t.Fatalf("items.toml 无槽位 %d 的装备", slot)
	return 0
}

// pkCfg 读表内 PK/惩罚参数（断言全部以表为准，不写死数字——改表即改期望，才叫"读表"）。
func pkCfg(t *testing.T) (dataspec.PkParams, dataspec.DeathPenalty) {
	t.Helper()
	snap := loadRepoSpec(t).Get()
	if !snap.Config.Pk.Enabled {
		t.Fatal("dataspec [pk].enabled 应为 true（B6 起内测开 PK）")
	}
	return snap.Config.Pk, snap.Config.Death
}

// TestB6PvpRuleGates 图裁决矩阵：安全区 / 未开表 / 等级窗 / 开放图 / 非玩家目标。
func TestB6PvpRuleGates(t *testing.T) {
	pk, _ := pkCfg(t)

	// ① 王都（safe=true）：任何等级差都打不动
	town := pvpMap(t, "royalia")
	a, _ := pvpEnt(t, town, "Ann", 150, 128, 128)
	b, _ := pvpEnt(t, town, "Bob", 5, 129, 128)
	if r := town.pvpRule(a, b); !strings.Contains(r, "安全区") {
		t.Errorf("王都裁决=%q，期望含「安全区」", r)
	}

	// ② 野外（grassland：safe=false 且非 open_pvp）：等级窗内可打，窗外拒
	field := pvpMap(t, "grassland")
	f1, _ := pvpEnt(t, field, "Ann", 20, 10, 10)
	f2, _ := pvpEnt(t, field, "Bob", 15, 11, 10)
	if r := field.pvpRule(f1, f2); r != "" {
		t.Errorf("等级差 5 应可出手，实际=%q", r)
	}
	f3, _ := pvpEnt(t, field, "Zoe", 5, 12, 10)
	if r := field.pvpRule(f1, f3); !strings.Contains(r, "等级差") {
		t.Errorf("等级差 %d 应被窗口 %d 拦住，实际=%q", 20-5, pk.LevelWindow, r)
	}

	// ③ 开放 PK 图（wasteland open_pvp=true）：等级窗失效，进图即认账
	waste := pvpMap(t, "wasteland")
	w1, _ := pvpEnt(t, waste, "Ann", 150, 10, 10)
	w2, _ := pvpEnt(t, waste, "Bob", 5, 11, 10)
	if r := waste.pvpRule(w1, w2); r != "" {
		t.Errorf("开放图不该有等级窗，实际=%q", r)
	}

	// ④ 表关（P5 回归口径）：连野外同段位也不能打
	off := pvpMap(t, "grassland")
	o1, _ := pvpEnt(t, off, "Ann", 20, 10, 10)
	o2, _ := pvpEnt(t, off, "Bob", 20, 11, 10)
	off.spec.Get().Config.Pk.Enabled = false // 快照归本测试独占（loadRepoSpec 每次新建 Store）
	if r := off.pvpRule(o1, o2); !strings.Contains(r, "未开放") {
		t.Errorf("关表后裁决=%q，期望含「未开放」", r)
	}
	if off.targetable(o1, o2) {
		t.Error("关表后自动索敌仍锁玩家")
	}

	// ⑤ 自己/怪/NPC 不是 PK 对象
	if r := off.pvpRule(o1, o1); r != "" {
		t.Errorf("打自己应静默放行（由上层不发起），实际=%q", r)
	}
	if r := off.pvpRule(o1, &Entity{EID: 2, Kind: KindNPC, Name: "shop"}); r != "目标不可攻击" {
		t.Errorf("打 NPC 裁决=%q", r)
	}
}

// TestB6AutoTargetSkipsPlayersInTown 挂机自动索敌不得把人当怪——
// 安全区里开着 act=1 挂机，下一帧走进来的玩家若被自动锁上，就是"无意识红名"。
func TestB6AutoTargetSkipsPlayersInTown(t *testing.T) {
	town := pvpMap(t, "royalia")
	a, _ := pvpEnt(t, town, "Ann", 150, 128, 128)
	v, _ := pvpEnt(t, town, "Bob", 150, 128.5, 128)
	if town.targetable(a, v) {
		t.Fatal("王都内自动索敌不该锁玩家")
	}
	field := pvpMap(t, "grassland")
	f1, _ := pvpEnt(t, field, "Ann", 20, 10, 10)
	f2, _ := pvpEnt(t, field, "Bob", 20, 10.5, 10)
	if !field.targetable(f1, f2) {
		t.Fatal("野外同段位应可被自动索敌锁上（否则野外 PK 名存实亡）")
	}
}

// TestB6HitPlayerUsesPanelDefense 玩家→玩家的命中/伤害必须走对方面板（旧代码取 dst.mob.spec，
// 一旦放开 PvP 就是空指针 panic）。这条是"能打人"的最低门槛，也是最容易被漏掉的一行。
func TestB6HitPlayerUsesPanelDefense(t *testing.T) {
	field := pvpMap(t, "grassland")
	at, as := pvpEnt(t, field, "Ann", 60, 10, 10)
	vi, vs := pvpEnt(t, field, "Bob", 60, 10.4, 10)
	before := vi.HP
	for i := 0; i < 200 && vi.HP > 0; i++ {
		field.applyHit(at, vi, 1.0, 0, int64(i))
	}
	if vi.HP >= before {
		t.Fatal("玩家互攻没有产生伤害（面板/命中分支没接上）")
	}
	if len(as.dmgs()) == 0 && len(vs.dmgs()) == 0 {
		t.Fatal("damage_event 未广播给双方视野")
	}
	// 命中即涨 PK 值（不是只有补刀才涨）
	if at.char.Pk <= 0 {
		t.Fatalf("命中玩家后 PK 值仍为 %d，期望每次 +%d", at.char.Pk, mustPk(t).PkValueHit)
	}
}

// hitFrac 固定种子下的命中率（同种子同结果，B8 回归可比）。
func hitFrac(m *Map, a, v *Entity, n int) float64 {
	m.rng = rand.New(rand.NewSource(11))
	hits := 0
	for i := 0; i < n; i++ {
		if m.rollHitPvP(a, v) {
			hits++
		}
	}
	return float64(hits) / float64(n)
}

// TestB6PvpHitUsesPvPFormula 同段位互殴命中必须走 §1.2 的"攻防比×等级比"，不是怪式。
// 怪式在 Lv20 vs Lv20 只给 (137−130)/137 ≈ 5%（B6 首张取证图实测 60 挥 5 中），
// 那种命中率的 PK 等于没开：红名、爆装、死亡惩罚全都在 5% 后面，玩家根本走不到第二层。
func TestB6PvpHitUsesPvPFormula(t *testing.T) {
	const n = 4000
	field := pvpMap(t, "grassland")
	a, _ := pvpEnt(t, field, "Ann", 20, 10, 10)
	v, _ := pvpEnt(t, field, "Bob", 20, 11, 10)
	big, _ := pvpEnt(t, field, "Zoe", 60, 12, 10)

	same := hitFrac(field, a, v, n)
	if same < 0.25 || same > 0.50 {
		t.Fatalf("同段位 PvP 命中 %.1f%%，期望 25~50%%（§1.2 剑士档理论值 37.5%%）", same*100)
	}
	// 等级压制要拉开：否则"等级窗"之外的高压态势全凭运气
	if gap := hitFrac(field, big, v, n); gap <= same+0.10 {
		t.Fatalf("Lv60 打 Lv20 命中 %.1f%% 没高出同段位 %.1f%% 十个百分点", gap*100, same*100)
	}
	snap := field.spec.Get()
	// 表缺省（0）按 100 兜底，不能退化成"必闪"
	snap.Config.Pk.PvpHitOption = 0
	if r := hitFrac(field, a, v, n); r < 0.25 || r > 0.50 {
		t.Fatalf("pvp_hit_option=0 未兜底 100%%：命中 %.1f%%", r*100)
	}
	// 上下限：系数拉满也不许必中，压到 1 也不许必闪（红名耗时要可预期）
	snap.Config.Pk.PvpHitOption = 100000
	if r := hitFrac(field, a, v, n); r > 0.96 {
		t.Fatalf("命中率未封顶 95%%：%.1f%%", r*100)
	}
	snap.Config.Pk.PvpHitOption = 1
	if r := hitFrac(field, a, v, n); r < 0.02 || r > 0.10 {
		t.Fatalf("命中率未保底 5%%：%.1f%%", r*100)
	}
}

func mustPk(t *testing.T) dataspec.PkParams {
	t.Helper()
	p, _ := pkCfg(t)
	return p
}

// TestB6RedNameCrossingBroadcasts 跨过阈值那一帧：自己与视野内都收 pk_state(red=1) + SYS 播报；
// 未跨过的增量不重复广播（否则每次命中刷一条，聊天框被噪声埋掉）。
func TestB6RedNameCrossingBroadcasts(t *testing.T) {
	pk := mustPk(t)
	field := pvpMap(t, "grassland")
	at, as := pvpEnt(t, field, "Ann", 60, 10, 10)
	witnessEnt, ws := pvpEnt(t, field, "Bob", 60, 11, 10) // 目击者：只收广播
	_ = witnessEnt

	field.addPk(at, pk.RedThreshold-1)
	if at.char.isRed(field.spec.Get()) {
		t.Fatal("未到阈值不该红名")
	}
	if got := pkStates(as); len(got) != 0 {
		t.Fatalf("未跨阈值不该发 pk_state，实际 %d 条", len(got))
	}
	field.addPk(at, 1)
	if !at.char.isRed(field.spec.Get()) {
		t.Fatalf("pk=%d 应已红名（阈值 %d）", at.char.Pk, pk.RedThreshold)
	}
	red := pkStates(as)
	if len(red) != 1 || red[0].Red != 1 || red[0].Eid != at.EID {
		t.Fatalf("攻击者自己的 pk_state=%+v", red)
	}
	witness := pkStates(ws)
	if len(witness) != 1 || witness[0].Red != 1 {
		t.Fatalf("目击者没收到红名广播：%+v", witness)
	}
	sys, _ := ws.got(gen.MsgChatPack)
	if len(sys) == 0 || !strings.Contains(sys[0], "红名") {
		t.Fatalf("视野内缺 SYS 播报，实际 %v", sys)
	}
	field.addPk(at, 10)
	if len(pkStates(as)) != 1 {
		t.Fatal("已红名后继续涨不应重复广播 pk_state")
	}
	// entity_add 也要带颜色：新人进视野时不该看到红名是白字
	if add := field.entityAddMsg(at); add.Pk != 1 {
		t.Fatalf("entity_add.pk=%d，红名应为 1（旧端忽略该 tag，新端描红）", add.Pk)
	}
}

// TestB6GmPkCommandUsesSameBroadcastPath GM「pk n」是绝对设定，但跨线广播必须复用打人的那一段：
// 客服手工拉红名时若队友颜色不动，这条链路就只在真实砍人时才被验证过一次。
func TestB6GmPkCommandUsesSameBroadcastPath(t *testing.T) {
	pk := mustPk(t)
	field := pvpMap(t, "grassland")
	e, es := pvpEnt(t, field, "Ann", 60, 10, 10)
	wit, ws := pvpEnt(t, field, "Bob", 60, 11, 10)
	_ = wit

	field.onGmCmd(cmd{kind: cmdGm, eid: e.EID, gm: "pk " + strconv.Itoa(pk.RedThreshold)})
	if e.char.Pk != pk.RedThreshold || !e.char.isRed(field.spec.Get()) {
		t.Fatalf("GM 设定后 pk=%d", e.char.Pk)
	}
	if got := pkStates(es); len(got) != 1 || got[0].Red != 1 {
		t.Fatalf("自己没收到 pk_state：%+v", got)
	}
	if got := pkStates(ws); len(got) != 1 || got[0].Red != 1 {
		t.Fatalf("目击者没收到 pk_state：%+v", got)
	}
	if r, _ := es.got(gen.MsgChatPack); !strings.Contains(strings.Join(r, "｜"), "PK 值 ") {
		t.Fatalf("GM 无回执（应报当前值与档位）：%v", r)
	}
	// 设回 0：跨过下沿，同样要广播 red=0（GM 洗白与 decay 洗白口径一致）
	field.onGmCmd(cmd{kind: cmdGm, eid: e.EID, gm: "pk 0"})
	if e.char.isRed(field.spec.Get()) {
		t.Fatal("pk=0 仍判红名")
	}
	if got := pkStates(ws); len(got) != 2 || got[1].Red != 0 {
		t.Fatalf("GM 洗白未广播 red=0：%+v", got)
	}
	// 越界参数不得改状态（gmBad 口径）
	before := e.char.Pk
	field.onGmCmd(cmd{kind: cmdGm, eid: e.EID, gm: "pk 999999"})
	if e.char.Pk != before {
		t.Fatalf("越界参数改了 pk：%d→%d", before, e.char.Pk)
	}
}

func pkStates(s *noteSink) []*gen.PkState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*gen.PkState(nil), s.pks...)
}

// TestB6DeathPenaltyReadsTable 白名/红名扣经验比例必须来自 [death_penalty]，
// 而不是 B6 之前那句硬编码 nextExp*2/100。
func TestB6DeathPenaltyReadsTable(t *testing.T) {
	pk, death := pkCfg(t)
	if death.White <= 0 || death.Red <= death.White {
		t.Fatalf("[death_penalty] 读表异常：white=%v red=%v", death.White, death.Red)
	}
	field := pvpMap(t, "grassland")

	white, _ := pvpEnt(t, field, "Ann", 60, 10, 10)
	killer, _ := pvpEnt(t, field, "Bob", 60, 11, 10)
	white.char.Exp = white.char.nextExp - 1
	base := white.char.Exp
	field.playerDeath(white, killer)
	wantW := int64(float64(white.char.nextExp) * death.White)
	if got := base - white.char.Exp; diff(got, wantW) > 1 {
		t.Fatalf("白名扣经验 %d，期望 %d（表 white=%v）", got, wantW, death.White)
	}
	if killer.char.Pk < pk.PkValueKill {
		t.Fatalf("击杀后 PK 值 %d，未达一次击杀增量 %d", killer.char.Pk, pk.PkValueKill)
	}
	if killer.char.PkKills != 1 {
		t.Fatalf("PkKills=%d，期望 1（与杀怪 Kills 分开计，否则答不出谁在屠城）", killer.char.PkKills)
	}

	red, _ := pvpEnt(t, field, "Zoe", 60, 12, 10)
	red.char.Pk = pk.RedThreshold
	red.char.Exp = red.char.nextExp - 1
	base = red.char.Exp
	field.playerDeath(red, killer)
	wantR := int64(float64(red.char.nextExp) * death.Red)
	if got := base - red.char.Exp; diff(got, wantR) > 1 {
		t.Fatalf("红名扣经验 %d，期望 %d（表 red=%v）", got, wantR, death.Red)
	}
}

func diff(a, b int64) int64 {
	if a > b {
		return a - b
	}
	return b - a
}

// TestB6DeathLinesAreTwoVoiced 击杀播报必须分"当事人/围观者"两套措辞。
// 首版只有一条 broadcastSystem，于是击杀者自己的聊天栏出现"你被 Hero6 击败"（= 自己杀了自己），
// 截图取证当天就暴露；这条锚钉住"围观者读到的是第三人称，且读不到'你'"。
func TestB6DeathLinesAreTwoVoiced(t *testing.T) {
	field := pvpMap(t, "grassland")
	killer, ks := pvpEnt(t, field, "Ann", 60, 10, 10)
	victim, vs := pvpEnt(t, field, "Bob", 60, 11, 10)
	wit, ws := pvpEnt(t, field, "Zoe", 60, 11.5, 10)
	_ = wit
	field.playerDeath(victim, killer)

	kline, _ := ks.got(gen.MsgChatPack)
	if !strings.Contains(strings.Join(kline, "｜"), "你击败了 Bob") {
		t.Fatalf("击杀者没读到第一人称击杀行：%v", kline)
	}
	if strings.Contains(strings.Join(kline, "｜"), "你被 ") {
		t.Fatalf("击杀者聊天栏出现'你被…'（假自述）：%v", kline)
	}
	vline, _ := vs.got(gen.MsgChatPack)
	if !strings.Contains(strings.Join(vline, "｜"), "你被 Ann 击败") {
		t.Fatalf("死者没读到第一人称受害行：%v", vline)
	}
	wline, _ := ws.got(gen.MsgChatPack)
	joined := strings.Join(wline, "｜")
	if !strings.Contains(joined, "Ann 击败了 Bob") || !strings.Contains(joined, "Bob 被 Ann 击败") {
		t.Fatalf("目击者读不到第三人称事件（谁打了谁是公共信息）：%v", wline)
	}
	if strings.Contains(joined, "你击败") || strings.Contains(joined, "你被 ") {
		t.Fatalf("目击者收到了写给当事人的'你…'：%v", wline)
	}
}

// TestB6RedDeathDropsOnlyUnenhanced 红名爆装：只爆 plus==0，强化装留身；白名一件不掉。
// 用 100 个独立种子覆盖随机，避免"靠运气过测"或"靠运气掩盖 bug"。
func TestB6RedDeathDropsOnlyUnenhanced(t *testing.T) {
	pk := mustPk(t)
	field := pvpMap(t, "grassland")
	snap := field.spec.Get()
	plainID := equipIDBySlot(t, snap, 2) // 头盔槽
	enhID := equipIDBySlot(t, snap, 3)   // 铠甲槽
	killer, _ := pvpEnt(t, field, "Bob", 60, 20, 20)

	dropped := 0
	tries := 100
	for i := 0; i < tries; i++ {
		field.rng = rand.New(rand.NewSource(int64(i) * 7919))
		v, _ := pvpEnt(t, field, "Ann", 60, 10, 10)
		v.char.Equip[2] = BagSlot{Item: plainID, Qty: 1}
		v.char.Equip[3] = BagSlot{Item: enhID, Plus: 6, Qty: 1}
		v.char.Pk = pk.RedThreshold
		field.playerDeath(v, killer)
		if _, ok := v.char.Equip[3]; !ok {
			t.Fatal("强化装被爆了——本批只允许爆非强化（黑名档才解锁强化装，见 pvp.go 注）")
		}
		if _, ok := v.char.Equip[2]; !ok {
			dropped++
		}
	}
	if dropped == 0 {
		t.Fatal("红名 100 次一次没爆装：概率或候选集写错了")
	}
	if dropped == tries {
		t.Fatalf("红名 100 次全爆：red_drop_chance=%d%% 没生效", pk.RedDropChance)
	}

	for i := 0; i < 20; i++ {
		field.rng = rand.New(rand.NewSource(int64(i)))
		v, _ := pvpEnt(t, field, "White"+string(rune('A'+i)), 60, 10, 10)
		v.char.Equip[2] = BagSlot{Item: plainID, Qty: 1}
		v.char.Pk = 0
		field.playerDeath(v, nil) // 被怪杀：只扣经验，不掉装备
		if _, ok := v.char.Equip[2]; !ok {
			t.Fatal("白名被杀掉了装备——爆装必须与红名绑定")
		}
	}
}

// TestB6PkDecayWashesWhite 洗白：每 decay_s 无 PK 行为 -1，跨过阈值下沿要广播 red=0。
func TestB6PkDecayWashesWhite(t *testing.T) {
	pk := mustPk(t)
	field := pvpMap(t, "grassland")
	e, es := pvpEnt(t, field, "Ann", 60, 10, 10)
	e.char.Pk = pk.RedThreshold + 2 // 留两级余量：第一次 decay 必须仍是红名
	e.char.pkInit = true
	now := int64(field.tickNo.Load())
	e.char.pkLastTick = now
	field.pkDecayTick(now)
	if e.char.Pk != pk.RedThreshold+2 {
		t.Fatal("刚涨完 PK 就 decay，洗白计时基准没接上")
	}
	per := int64(pk.DecayS) * int64(hz(field))
	field.pkDecayTick(now + per)
	if e.char.Pk != pk.RedThreshold+1 {
		t.Fatalf("一个 decay 周期后 pk=%d，期望 %d", e.char.Pk, pk.RedThreshold+1)
	}
	if len(pkStates(es)) != 0 {
		t.Fatal("仍在阈值之上，不该广播洗白")
	}
	field.pkDecayTick(now + per*2) // 60：isRed 判据是 ≥阈值，这一笔仍在红名档内
	if e.char.Pk != pk.RedThreshold || !e.char.isRed(field.spec.Get()) {
		t.Fatalf("pk=%d 应仍为红名（判据 ≥ 阈值）", e.char.Pk)
	}
	if len(pkStates(es)) != 0 {
		t.Fatal("仍在阈值之上，不该广播洗白")
	}
	field.pkDecayTick(now + per*3) // 59：跨过下沿
	if e.char.isRed(field.spec.Get()) {
		t.Fatalf("pk=%d 已过阈值下沿，仍判红名", e.char.Pk)
	}
	if got := pkStates(es); len(got) != 1 || got[0].Red != 0 {
		t.Fatalf("洗白未广播 red=0：%+v", got)
	}
}

// TestB6LegacySaveHasNoPkFields 老档（无 pk 键）读进来必须是白名——
// 否则 B6 之前的存档一律被当成红名，玩家一进野外就被爆装。
func TestB6LegacySaveHasNoPkFields(t *testing.T) {
	var ch CharData
	if err := json.Unmarshal([]byte(`{"name":"Old","class_id":1,"level":50,"exp":100}`), &ch); err != nil {
		t.Fatal(err)
	}
	if ch.Pk != 0 || ch.isRed(loadRepoSpec(t).Get()) {
		t.Fatalf("老档 pk=%d red=%v，期望 0/false", ch.Pk, ch.isRed(loadRepoSpec(t).Get()))
	}
}
