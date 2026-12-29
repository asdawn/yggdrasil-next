// char.go — 玩家角色数据：面板计算、升级、JSON 存盘（竖切版持久化，PG schema 属 M3）。
package world

import (
	"encoding/json"
	"fmt"
	"math"
	"time"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/gen"
)

// BagCap 背包格数（P0 固定 64；MU 0.97 同款 8×8）。
const BagCap = 64

// EquipSlots 装备槽枚举上限（1=武器 2=头 3=身 4=腿 5=手 6=脚；7=翅膀预留 P1）。
const EquipSlots = 7

// BagSlot 一格物品；Qty=0 即空格。P0 装备不堆叠（Qty 恒 1），消耗品 P1 启用 Qty>1。
//
// P6 B6-3：Dur = **已损耗耐久点数**（0=完好），不是剩余量。上限 = items.dur + 强化追加
// （dataspec.Durability.MaxDur），客户端自算，线上只传损耗。取"损耗"语义是为了让旧存档
// 天然读作完好（反序列化缺字段=0），不必为耐久做一次 schema 迁移；omitempty 同时让
// 绝大多数完好装备不多占存档字节。归零判据 = Dur ≥ 上限（见 dur.go）。
type BagSlot struct {
	Item int `json:"item"` // dataspec items.id（永不复用，废弃条目仍须可渲染）
	Plus int `json:"plus,omitempty"`
	Qty  int `json:"qty"`
	Dur  int `json:"dur,omitempty"`
}

// CharData 角色可变成长数据（与 Entity 分离，存盘即此结构）。
type CharData struct {
	Name     string          `json:"name"`
	ClassID  int             `json:"class_id"`
	Level    int             `json:"level"`
	Exp      int64           `json:"exp"` // 当前级内进度
	AllocStr int             `json:"alloc_str"`
	AllocAgi int             `json:"alloc_agi"`
	AllocVit int             `json:"alloc_vit"`
	AllocSpi int             `json:"alloc_spi"`
	Free     int             `json:"free"`
	Gold     int64           `json:"gold"`
	Kills    int64           `json:"kills"`
	Deaths   int64           `json:"deaths"`
	X        float64         `json:"x"`
	Y        float64         `json:"y"`
	Bag      map[int]BagSlot `json:"bag,omitempty"`       // 键 = 背包格 1..64
	Equip    map[int]BagSlot `json:"equip,omitempty"`     // 键 = 装备槽枚举 1..6
	Skills   int             `json:"skills,omitempty"`    // P1：技能位图 bit i=槽 i+1（首技默认已学）
	MapKey   string          `json:"map_key,omitempty"`   // P2：所在图（多图路由/重连定位）
	Stage    int             `json:"stage,omitempty"`     // P2：转职阶段 1=一阶（老档 0 归一为 1）
	JobStage int             `json:"job_stage,omitempty"` // P2：进行中试炼目标阶段（0=无）
	JobState int             `json:"job_state,omitempty"` // P2：1=计数中 2=可交付（0=空闲）
	JobKills int             `json:"job_kills,omitempty"` // P2：当前试炼击杀计数（断线可续）
	// C2-2 任务链：Quest=当前任务 id（0=新号未接，进场自动接 1；>链长=链毕），
	// QuestProg=kill 型计数。老档无此键 → 0 = 从 q1 起，无需迁移。
	Quest     int `json:"quest,omitempty"`
	QuestProg int `json:"quest_prog,omitempty"`
	// P6 B6 最小 PK：Pk=PK 值（≥[pk].red_threshold 即红名，决定死亡惩罚档与爆装判定），
	// PkKills=击杀玩家数（审计/统计口径，与杀怪 Kills 分开——混在一起就没法回答"谁在屠城"）。
	// 老档无这两个键 → 反序列化 0 = 白名，无需迁移。
	Pk      int `json:"pk,omitempty"`
	PkKills int `json:"pk_kills,omitempty"`

	// P6 B3：存档版本与写次序号。schema_ver=结构版本（迁移链按它逐级升），
	// rev=该角色被落盘的次数（每次 persistChar +1）——对账时"哪一次写入写坏了"只看它。
	// 老档（P4 及以前）没有这两个字段 → 反序列化为 0，正好是迁移链的起点。
	SchemaVer int  `json:"schema_ver"`
	Rev       uint `json:"rev"`

	// 运行期（不存盘）
	Dirty   bool
	nextExp int64
	atkMin  int
	atkMax  int
	defP    int
	absorb  int // P6 B6-5：伤害吸收%（只由翅膀给，[wing].damage_absorb_*；上限 80 在表载入期已夹）
	hitSR   int // 命中 rating
	block   int // 格挡 rating
	lastX   float64
	lastY   float64
	expMult float64 // P2：转职经验红利倍率（recalc 按 Stage 汇总 jobs 表；0 按 1 处理）
	// P5 攻速（recalc 产出，随 char_info/self_update 下发）
	asRating int   // 面板攻速 AS（已 clamp 到 as_cap）
	atkMS    int   // 出手间隔 ms
	atkDelay int64 // 出手间隔 tick @tick_hz（combatTick 平A 冷却，最小 1）
	// P0：recalc 产出的有效四维（含装备 bonus），需求校验/面板显示用
	effStr, effAgi, effVit, effSpi int
	// P6 B6：上次 PK 行为所在 tick（洗白计时基准；0=从未，配合 pkInit 避免新号一进图就被判"可洗白"）
	pkLastTick int64
	pkInit     bool
	// P6 B6-2 逐技能冷却：cdSlotUntil[i] = 槽 i+1 可再施的 unix ms（0=转好）。
	// 放 CharData 而不是 Entity：跳图是 leave→enter 重建 Entity（portal.go），放这里才谈得上
	// "跳图不清 CD"。**不存盘**：下线重连 CD 归零是可接受的首发裁剪，
	// 换来的是不必给每个技能节奏都走一遍 B3 落盘链路。（小写字段本就随 CharData 一起免落盘。）
	cdSlotUntil [dataspec.MaxSkillSlots]int64
	// P6 B6-4 临时增益： buffs[i] 为一条在生效的增益（kind=0 即空）。同样放 CharData 而不放
	// Entity——跳图重建 Entity，玩家手里那瓶战吼剂不该因为走了一次传送口就凭空消失。
	// 同样**不存盘**（理由与 cdSlotUntil 一致：小写字段免落盘，省一整条 B3 迁移链）。
	buffs [dataspec.MaxBuffs]buffSlot
	// potionUntilMs = 消耗品公共冷却的可再使用 unix ms（0=转好）。只挡治疗/增益类，
	// 回城卷与读书不吃（它们不是续航手段，见 buff.go 头注）。
	potionUntilMs int64
}

// str/agi/vit/spi 有效值 = 职业基底 + 分配。
func (ch *CharData) stat(c *dataspec.Class) (str, agi, vit, spi int) {
	return c.Str + ch.AllocStr, c.Agi + ch.AllocAgi, c.Vit + ch.AllocVit, c.Spi + ch.AllocSpi
}

// recalc 按 数值/01 §1~§2 结构重算面板（P0：含装备加成——bonus 属性并入有效四维，
// 武器攻击/防具防御面板直加；强化 plus 按表内系数追加）。
// P5：同时产出攻速（asRating/atkMS/atkDelay）；m 提供 Lua 公式表（nil=纯 Go 式，测试可用）。
func (e *Entity) recalc(m *Map) {
	ch, c := e.char, e.spec
	str, agi, vit, spi := ch.stat(c)
	e.Level = ch.Level
	if ch.Stage < 1 {
		ch.Stage = 1
	}
	ch.expMult = 1.0
	if e.store != nil { // P2 转职红利（数值/01 §3：一转 +15%、二转 +25%，累计）
		for _, j := range e.store.Get().Jobs.Job {
			if j.Stage <= ch.Stage {
				ch.expMult += j.ExpBonus
			}
		}
	}

	// P0 装备汇总（store 为 nil 时=竖切旧路径，跳过）
	var eqDmgMin, eqDmgMax, eqDef, eqSpd, eqAbsorb int
	if e.store != nil && len(ch.Equip) > 0 {
		snap := e.store.Get()
		for _, bs := range ch.Equip {
			if bs.Qty <= 0 {
				continue
			}
			it := snap.ItemByID(bs.Item)
			if it == nil {
				continue // 废弃条目容错
			}
			// P6 B6-3：耐久耗尽的件**完全退出面板**（攻防/bonus/攻速都不算），等价于"没穿"。
			// 只在 zero_stat_off 时生效——关掉它仍是"看得见 0 耐久但数值照吃"的旧观感。
			if mx := snap.DurMax(it, bs.Plus); mx > 0 && bs.Dur >= mx && snap.Config.Dur.ZeroStatOff {
				continue
			}
			str += it.BonusStr
			agi += it.BonusAgi
			vit += it.BonusVit
			spi += it.BonusSpi
			eqDmgMin += it.DmgMin + it.PlusAtk*bs.Plus
			eqDmgMax += it.DmgMax + it.PlusAtk*bs.Plus
			eqDef += it.Def + it.PlusDef*bs.Plus
			eqSpd += it.Spd + it.BonusSpd // P5：武器 spd + 手套等穿戴加攻速
			// P6 B6-5：吸收只在翅膀上有值（其它件恒 0），所以不用为它单开一条分支。
			eqAbsorb += it.Absorb + it.AbsorbPerLev*bs.Plus
		}
	}
	ch.effStr, ch.effAgi, ch.effVit, ch.effSpi = str, agi, vit, spi
	// P6 B6-5：吸收再夹一次 80（单件在表载入期已夹，这里兜"两件都吸"的将来与坏档）——
	// 留两成伤害给"照样会被打死"这件事，否则 3 代翅膀把 PvP 变成数字游戏。
	ch.absorb = eqAbsorb
	if ch.absorb > 80 {
		ch.absorb = 80
	}

	hp := float64(c.HP) + float64(e.Level-1)*c.HPPerLev + float64(vit)*c.VitToHP
	mp := float64(c.MP) + float64(e.Level-1)*c.MPPerLev + float64(spi)*c.SpiToMP
	e.MaxHP, e.MaxMP = int(hp), int(mp)

	switch c.Key {
	case "mage":
		ch.atkMin = 1 + spi*6/10
		ch.atkMax = ch.atkMin + spi*3/10
	default: // 战士近战 / 弓手物理远程
		ch.atkMin = 1 + str*4/10 + agi/10
		ch.atkMax = ch.atkMin + str*25/100 + 5
	}
	ch.atkMin += eqDmgMin
	ch.atkMax += eqDmgMax
	ch.defP = agi/20 + eqDef               // 01 §2：防御 = Σ装备防御 + 敏捷/20
	ch.hitSR = e.Level*5 + agi*3/2 + str/4 // 设定 15 §1.1 结构
	ch.block = e.Level*5 + agi*3/2
	ch.nextExp = ExpReq(e.Level)
	if ch.Free < 0 {
		ch.Free = 0
	}
	// P6 B6-4：临时增益是**加算**，且只在最后一层加（装备之后）。
	// 放在这里而不是新开一条通道，玩家 F1 面板才能口算验证："基础 + 装备 + 这瓶药 = 现在的攻"。
	// 乘区一上就说不清，所以不做。
	now := time.Now().UnixMilli()
	if d := ch.buffGain(dataspec.BuffAtk, now); d > 0 {
		ch.atkMin += d
		ch.atkMax += d
		if ch.atkMax < ch.atkMin {
			ch.atkMax = ch.atkMin
		}
	}
	ch.defP += ch.buffGain(dataspec.BuffDef, now)
	ch.asRating, ch.atkMS, ch.atkDelay = e.attackRate(m, agi, eqSpd+ch.buffGain(dataspec.BuffSpd, now))
}

// attackRate P5 攻速换算（设定/03 §6 职业敏捷档 + 设定/15 §1.4 间隔式）：
//
//	AS = base_as + 有效敏捷÷agi_div + Σ装备(spd/bonus_spd)，封顶 config.as_cap
//	delay_ms = clamp(base_ms − as_coef·AS, min_ms, max_ms)
//
// scripts/combat.lua 的 atk_delay(base, agi, spd, season, agi_div) 命中即覆盖 ms
// （仍受 tick 换算与 ≥1 tick 保护）；缺函数/调用失败 → Go 内置式。
func (e *Entity) attackRate(m *Map, agi, eqSpd int) (int, int, int64) {
	ap, hz, season := e.atkParams()
	div, base := 20, 0
	if e.spec != nil {
		if e.spec.AgiDiv > 0 {
			div = e.spec.AgiDiv
		}
		base = e.spec.BaseAS
	}
	as := ap.ClampAS(base + agi/div + eqSpd)
	ms := ap.DelayMS(as)
	if lc := luaOf(m); lc != nil {
		if v, ok := lc.atkDelayLua(base, agi, eqSpd, season, div); ok && v >= 40 && v <= 4000 {
			ms = v
		}
	}
	tk := int64(math.Round(float64(ms) * float64(hz) / 1000.0))
	if tk < 1 {
		tk = 1
	}
	return as, ms, tk
}

// atkParams 读 [atk]/tick_hz/season（无快照=表缺省），tick_hz 兜底 20。
func (e *Entity) atkParams() (dataspec.AtkParams, int, int) {
	ap, hz, season := dataspec.DefaultAtkParams(), 20, 1
	if e.store != nil {
		if snap := e.store.Get(); snap != nil && snap.Config != nil {
			ap = snap.Config.Atk
			if snap.Config.TickHz > 0 {
				hz = snap.Config.TickHz
			}
			season = snap.Config.Season
		}
	}
	return ap, hz, season
}

// addExp 结算经验与连环升级；返回是否升级。
func (m *Map) addExp(e *Entity, amount int64) bool {
	ch := e.char
	cap := m.spec.Get().Config.LevelCap
	if amount <= 0 {
		return false
	}
	ch.Exp += amount
	upgraded := false
	for ch.Level < cap {
		need := ExpReq(ch.Level)
		if ch.Exp < need {
			break
		}
		ch.Exp -= need
		ch.Level++
		ch.Free += e.spec.FreePointsPerLev
		upgraded = true
	}
	ch.Dirty = true
	e.recalc(m)
	if upgraded {
		// 升级回满蓝半血以下不补——保持 MU 原味（只刷新上限）
		if e.HP > e.MaxHP {
			e.HP = e.MaxHP
		}
		if e.MP > e.MaxMP {
			e.MP = e.MaxMP
		}
	}
	e.sink.Send(gen.MsgSelfUpdate, enc(e.selfUpdate(0)))
	return upgraded
}

// charInfoMsg 面板全量（进场/重连/装备变更后）。
func (e *Entity) charInfoMsg() *gen.CharInfo {
	ch := e.char
	return &gen.CharInfo{
		Level: uint16(e.Level), Exp: uint32(ch.Exp), NextExp: uint32(ch.nextExp),
		Hp: uint16(e.HP), HpMax: uint16(e.MaxHP), Mp: uint16(e.MP), MpMax: uint16(e.MaxMP),
		Str: uint16(ch.effStr), Agi: uint16(ch.effAgi), Vit: uint16(ch.effVit), Spi: uint16(ch.effSpi),
		Free: uint16(ch.Free), Gold: uint32(ch.Gold),
		AtkMin: uint16(ch.atkMin), AtkMax: uint16(ch.atkMax), Def: uint16(ch.defP),
		Skills: uint16(ch.Skills), Stage: uint8(ch.Stage),
		AtkMs: uint16(ch.atkMS), AsRating: uint16(ch.asRating),
		Pk: uint16(ch.Pk), Absorb: uint8(ch.absorb),
	}
}

// CharInfoBytes 供 agent 发 char_info（进场后）。
func (e *Entity) CharInfoBytes() []byte { return enc(e.charInfoMsg()) }

// ---------- P6 B3：存档版本与迁移链 ----------

// CharSchemaVer 当前结构版本。加字段但语义兼容时不必升版（omitempty + 零值即老行为）；
// 需要"改语义 / 搬字段 / 修坏数据"时才 +1，并在 charMigrations 里补一级。
const CharSchemaVer = 1

// charMigration 一级升版动作（把 from 版修成 from+1 版，只写差异，不重建对象）。
type charMigration struct {
	from int
	fn   func(*CharData)
}

// charMigrations 必须逐级连续（0→1→2…），loadChar 会顺着跑到 CharSchemaVer。
// 纪律：每加一级都要在 b3_test.go 里补一个"该版原始 JSON 能升上来"的用例——
// 迁移链没有旧档样本等于没有迁移链。
var charMigrations = []charMigration{
	{0, migrateV0toV1},
}

// migrateV0toV1 P4 及以前的档：字段缺省即"未初始化"，这里统一归一并落盘。
// 注意与 loadChar 的兜底重复是有意为之——兜底管"这次运行不出错"，迁移管"盘上被改写对"。
func migrateV0toV1(ch *CharData) {
	if ch.Skills == 0 {
		ch.Skills = 1
	}
	if ch.Stage < 1 {
		ch.Stage = 1
	}
	if ch.Level < 1 {
		ch.Level = 1
	}
	if ch.Gold < 0 {
		ch.Gold = 0
	}
	for k, bs := range ch.Bag {
		if bs.Item <= 0 || bs.Qty <= 0 {
			delete(ch.Bag, k) // 空格/坏格直接摘掉，别等渲染时炸
		}
	}
	for k, bs := range ch.Equip {
		if bs.Item <= 0 {
			delete(ch.Equip, k)
		}
	}
}

// migrateChar 逐级升版；返回 (发生过迁移, 停在半路=迁移链断了)。
// 断链不拦进场（宁可带旧档进、也别把人关在外面），但 loadChar 要把这条 WARN 落下来：
// 它出现=有人拿着服务端读不懂的存档版本，多半是新客户端连了旧服务端。
func migrateChar(ch *CharData) (upgraded, stuck bool) {
	upgraded = ch.SchemaVer != CharSchemaVer
	for ch.SchemaVer < CharSchemaVer {
		found := false
		for _, mg := range charMigrations {
			if mg.from == ch.SchemaVer {
				mg.fn(ch)
				ch.SchemaVer = mg.from + 1
				found = true
				break
			}
		}
		if !found {
			break // 迁移链断了：停在当前版
		}
	}
	return upgraded, ch.SchemaVer != CharSchemaVer
}

// ---------- 存盘（store.BlobStore：JSON/SQLite/内存 三实现，D2 双轨） ----------

func (m *Map) loadChar(cred string, cls *dataspec.Class) (*CharData, error) {
	ch := &CharData{Name: cred, ClassID: cls.ID, Level: 1, Skills: 1, Stage: 1}
	b, found, err := m.cstore.Load(cred)
	if err != nil {
		return nil, fmt.Errorf("save read: %w", err)
	}
	if !found {
		ch.Dirty = true
		return ch, nil
	}
	if err := json.Unmarshal(b, ch); err != nil {
		return nil, fmt.Errorf("save corrupt %s: %w", cred, err)
	}
	if ch.Skills == 0 {
		ch.Skills = 1 // 老存档（P1 前）默认首技已学
	}
	if ch.Stage < 1 {
		ch.Stage = 1 // 老存档（P2 前）归一为一阶
	}
	// P6 B3：结构版本迁移（老档 schema_ver=0 逐级升到 CharSchemaVer）。
	// 上面两条兜底保留=迁移链之外的"运行期不炸"保证，二者语义不同，别删。
	upgraded, stuck := migrateChar(ch)
	if stuck && m.log != nil {
		m.log.Printf("WARN 存档版本无法升到 v%d（停在 v%d）name=%q：按现有字段进场，别写回旧结构以外的假设", CharSchemaVer, ch.SchemaVer, cred)
	}
	if upgraded {
		ch.Dirty = true // 迁移过就尽快以新版重写（不等 5s 脏批，也撑住"只读一次"的场景）
	}
	if ch.ClassID != cls.ID {
		return nil, fmt.Errorf("角色 %s 是职业 %d，请用对应职业进入", cred, ch.ClassID)
	}
	if ch.Level < 1 {
		ch.Level = 1
	}
	return ch, nil
}

// persistChar 同步落盘（离场/挂起/关服/关键操作）。MapKey 一并记录（重连路由）。
func (m *Map) persistChar(e *Entity) error {
	if e.char == nil {
		return nil
	}
	if m.cstore == nil {
		return nil // 手搓图（单测里的裸 Map）没有存盘后端：跳过而不是 panic——
	} // 耐久/强化这类"顺手落一盘"的路径不该因为测试环境把整局打断
	ch := e.char
	ch.X, ch.Y = e.X, e.Y
	ch.MapKey = m.Key
	ch.Dirty = false
	ch.SchemaVer = CharSchemaVer
	ch.Rev++ // P6 B3：写次序号（对账/回滚定位用；每次落盘 +1，与内容是否变化无关）
	b, err := json.MarshalIndent(ch, "", " ")
	if err != nil {
		return err
	}
	return m.cstore.Save(ch.Name, b)
}

// persistCritical P6 B3：强化/转职/交易这类"丢了要赔"的操作即时落盘（不等 5s 脏批）。
// 失败必须留痕：静默失败=玩家重启后装备回档，比掉线严重得多。
func (m *Map) persistCritical(e *Entity, why string) {
	t0 := time.Now()
	err := m.persistChar(e)
	m.noteSave(1, time.Since(t0))
	if err != nil && m.log != nil {
		m.log.Printf("WARN 存档即时落盘失败 name=%q why=%s rev=%d: %v", e.char.Name, why, e.char.Rev, err)
	}
}

func (m *Map) saveDirty() {
	t0 := time.Now()
	n := 0
	for _, e := range m.entitiesSnapshot() {
		if e.char != nil && e.char.Dirty {
			m.persistChar(e)
			n++
		}
	}
	m.noteSave(n, time.Since(t0)) // P6 B4：存档耗时进指标行（盘慢=卡顿元凶之一）
}

func (m *Map) saveAll() {
	for _, e := range m.entitiesSnapshot() {
		if e.char != nil {
			m.persistChar(e)
		}
	}
}
