// Package dataspec 加载数值表（唯一事实源），支持 RCU 式原子换表与热载（服务端详细设计 §1.1）。
// 纪律：id 不可变不复用；本包只做解析/校验/索引，业务语义在 world/combat。
package dataspec

import (
	"crypto/sha256"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"

	"github.com/BurntSushi/toml"
)

// ---------- 表结构（与 dataspec agent 的 schema 契约一致） ----------

type JobChange struct {
	Stage    int
	Level    int
	ExpBonus float64 `toml:"exp_bonus"`
	Fee      int64
}
type Skill struct {
	Key    string
	Name   string
	Mult   float64
	Hits   int
	MP     int `toml:"mp"`
	Shape  string
	Cast   string
	Tier   int
	Radius int `toml:"radius_tiles_extra"` // circle 半径（0=单体）
	// P6 B6-2 逐技能节奏（替掉全局 cdSkillTick=10 tick）：
	//   delay_ms = 施法公共硬直（这段时间平A 与其他槽都不能出手；0=瞬发，只吃该槽 CD）
	//   cd_ms    = 该槽位再施冷却（只挡这一槽）；0/缺省 = 回落 [skill].default_cd_ms
	// 0.97k Skill.txt 的 Delay 列全表为 0（设定/11 §3.1），所以这两个值是**首发原创档** `[新设]`：
	// 掌机 B 键只有一条技能位、PC 只有 1~4 键，节奏必须由表说了算而不是写死在战斗函数里。
	DelayMs int `toml:"delay_ms"`
	CdMs    int `toml:"cd_ms"`
	// C2-3：以下五个字段此前只写在表里没人读（"假承诺"），二转批落成真行为——
	//   move_tiles_extra      施放时朝目标（无目标=朝面向）突进的格数（跃斩/风之步）
	//   buff_attack_pct_extra 自身攻击增益：按施放时面板攻均值折算成加算点数（战吼/血怒，
	//                         走 B6-4 增益同一条加算通道，不开乘法区）
	//   buff_duration_s_extra 增益持续秒（受 [buff].max_dur_s 钳制）
	//   slow_pct_extra        命中目标的移速削减 %（冰陨；怪与玩家同一口径）
	//   invuln_s_extra        施放者无敌秒数（风之步；applyHit 直接 miss）
	MoveTilesExtra     int     `toml:"move_tiles_extra"`
	BuffAttackPctExtra int     `toml:"buff_attack_pct_extra"`
	BuffDurationSExtra int     `toml:"buff_duration_s_extra"`
	SlowPctExtra       int     `toml:"slow_pct_extra"`
	InvulnSExtra       float64 `toml:"invuln_s_extra"`
}
type Class struct {
	ID                 int
	Key                string
	Name               string
	MuProto            string `toml:"mu_proto"`
	Appearance         string `toml:"appearance"`
	Str, Agi, Vit, Spi int
	HP, MP             int
	HPPerLev           float64     `toml:"hp_per_lev"`
	MPPerLev           float64     `toml:"mp_per_lev"`
	VitToHP            float64     `toml:"vit_to_hp"`
	SpiToMP            float64     `toml:"spi_to_mp"`
	ValidAxes          []string    `toml:"valid_axes"`
	FreePointsPerLev   int         `toml:"free_points_per_lev"`
	JobChange          []JobChange `toml:"job_change"`
	Skills             []Skill     `toml:"skill"`
	MoveSpeed          float64     `toml:"move_speed"` // tile/s，缺省用 config 值
	AgiDiv             int         `toml:"agi_div"`    // P5 攻速：AS += agi/agi_div（0.97k DEX/N，缺省 20）
	BaseAS             int         `toml:"base_as"`    // P5 攻速：职业基准 AS（缺省 0）
}
type Classes struct{ Class []Class }

type Monster struct {
	ID       int
	Key      string
	Name     string
	MuProto  string `toml:"mu_proto"`
	Map      string
	Level    int
	HP       int
	DmgMin   int `toml:"dmg_min"`
	DmgMax   int `toml:"dmg_max"`
	Def      int
	ML       int `toml:"ml"`
	IRPermil int `toml:"ir_permil"`
	AI       string
	Elite    bool
	Boss     bool
	// WorldBoss：图上的常驻世界 Boss（B6-6）。必须同时 Boss=true，且在 spawns.toml
	// 以 world=true 的行布点——刷新秒、伤害排行发盒、经验按份额结算都挂在这个标志上。
	WorldBoss bool    `toml:"world_boss"`
	ExpMult   float64 `toml:"exp_mult"`
	AtkDelay  int     `toml:"atk_delay"` // P5 攻速：出手间隔 tick（0=按 AI 档位回退）
}
type Monsters struct{ Monster []Monster }

// MobSkill C2-4 怪技能表（04 号 §4 行动列的裁决落地）：kind 六行为，
// charge 冲撞（dash+一击）/ poison 毒近战（挂 DoT）/ summon 召唤 / ring 环形 AoE（可带减速）/
// root 根缚（强减速）/ phases 阶段亢奋（被动：血线到了抬攻抬速）。
// 结算全复用 C2-3 原语（dashToward/setSlow/pendingHit/applyHit），不新造伤害通道。
type MobSkill struct {
	Monster   string
	Kind      string
	CdS       float64 `toml:"cd_s"`
	Mult      float64 // charge/ring 伤害倍率（0=1.0）
	Tiles     int     // charge 突进格数
	Radius    float64 // ring 半径（格）
	Pct       int     // root 减速百分比 / ring 附带减速百分比
	Dps       int     // poison 每秒毒伤
	DurS      float64 `toml:"dur_s"` // poison/root 持续秒
	Minion    string  // summon 怪 key
	Count     int     // summon 同场上限
	AtHpPct   int     `toml:"at_hp_pct"` // phases：HP 跌破此百分比触发
	DmgMult   float64 `toml:"dmg_mult"`
	SpeedMult float64 `toml:"speed_mult"`
}
type MobSkills struct {
	Skill []MobSkill `toml:"mob_skill"`
}

// Item 装备主表条目（P0）。slot: 1=武器 2=头 3=身 4=腿 5=手 6=脚（7=翅膀预留）。
// cls: 0=通用 1/2/3=职业限定。req_* 穿戴需求；bonus_* 穿戴直接加属性。
// plus_atk/plus_def: 强化每级追加攻击/防御（面板 = 基础 + 系数×plus）。
// P1：slot=0 为消耗品/材料（stack>0 可堆叠）或技能书（skill=技能槽 2..4）。
type Item struct {
	ID       int
	Key      string
	Name     string
	MuProto  string `toml:"mu_proto"`
	Slot     int
	Cls      int
	Level    int
	Stack    int `toml:"stack"` // >0 = 可堆叠上限（材料/书=99）
	Skill    int // >0 = 技能书：读后学会该技能槽
	ReqStr   int `toml:"req_str"`
	ReqAgi   int `toml:"req_agi"`
	ReqVit   int `toml:"req_vit"`
	ReqSpi   int `toml:"req_spi"`
	DmgMin   int `toml:"dmg_min"`
	DmgMax   int `toml:"dmg_max"`
	Spd      int `toml:"spd"` // P5 攻速：武器攻速值（0.97k Item.txt "spd" 语义，越大越快；非武器=0）
	PlusAtk  int `toml:"plus_atk"`
	Def      int
	PlusDef  int `toml:"plus_def"`
	BonusStr int `toml:"bonus_str"`
	BonusAgi int `toml:"bonus_agi"`
	BonusVit int `toml:"bonus_vit"`
	BonusSpi int `toml:"bonus_spi"`
	BonusSpd int `toml:"bonus_spd"` // P5：穿戴直接加攻速（手套/附魔位，缺省 0）
	Price    int64
	Model    int
	Recall   int `toml:"recall"` // P2：>0 = 回城卷轴（bag_op op=4 使用跳城镇出生点）
	// Dur P6 B6-3：装备的**基线耐久**（强化追加另见 [durability].plus_tier）。
	// 只有 slot 1..6 的装备允许填；材料/书（slot=0）恒 0 = 不参与耐久。
	Dur int `toml:"dur"`
	// P6 B6-4 消耗品（只允许 slot=0 的件填，校验期拦死；装备填了直接拒表）：
	// 使用通道 = bag_op op=4，结算顺序见 world/buff.go useConsumable。
	HealHP   int   `toml:"heal_hp"`    // >0 = 立即回 HP（点，夹到 MaxHP）
	HealMP   int   `toml:"heal_mp"`    // >0 = 立即回 MP（点，夹到 MaxMP）
	BuffKind uint8 `toml:"buff_kind"`  // 1=攻 2=防 3=攻速（0=无增益）
	BuffVal  int   `toml:"buff_val"`   // 增益点数（加算，不是乘区）
	BuffDurS int   `toml:"buff_dur_s"` // 增益秒数（夹到 [buff].max_dur_s）
	UseCd    int   `toml:"use_cd"`     // 本件使用冷却 ms；0=用全局 potion_cd_ms，负数=不吃公共冷却
	// P6 B6-5：伤害吸收（%）。**不在 items.toml 里写**——只有 [[wing]] 行的
	// damage_absorb_* 会在载入期注入（翅膀是它唯一的来源，写成两件装备的通用字段
	// 就会长出第二个真源）。受击结算见 world/combat.go applyHit。
	Absorb       int `toml:"-"`
	AbsorbPerLev int `toml:"-"`
}
type Items struct{ Item []Item }

// ---------- P1：掉落 / 强化 / NPC / 商店 ----------

// DropRoll 独立材料 roll（drops.toml [[roll]]）。key 与 items.key 同名
// （特殊值 "skill_book" = 按击杀者职业随机掉一本技能书）。
type DropRoll struct {
	Key            string
	Name           string
	RateWan        int `toml:"rate_wan"`
	EliteRateWan   int `toml:"elite_rate_wan"`
	MinLevel       int `toml:"min_level"`
	MaxLevel       int `toml:"max_level"` // C2-2：0=不限；任务料只掉低段用
	Season         int
	BossGuaranteed bool `toml:"boss_guaranteed"`
	BossBoxRateWan int  `toml:"boss_box_rate_wan"`
}
type Drops struct {
	Roll   []DropRoll
	Pickup struct {
		FirstS int `toml:"first_s"`
		PartyS int `toml:"party_s"`
	}
	Mult struct {
		EliteDropMult float64 `toml:"elite_drop_mult"`
		BossDropMult  float64 `toml:"boss_drop_mult"`
	}
	Zen struct {
		PerLevelMin int `toml:"zen_per_level_min"`
		PerLevelMax int `toml:"zen_per_level_max"`
	} `toml:"zen"`
	PostRoll struct {
		LuckPct int `toml:"luck_pct"`
	} `toml:"post_roll"`
	// BossBox = drops.toml [boss_box]（B6-6）。取代原 [boss_drop_rules] 那两句没人读的散文串，
	// 也被 [[roll]].boss_box_rate_wan 这条此前从未被消费的键配上（世界 Boss 盒的技能书 30%）。
	// 口径（04 号 §3.1）：区域 Boss 必出 RegionGuaranteed 件装备 + 正常 IR 概率池；
	// 世界 Boss 按伤害榜前 N 名各发一盒、尾刀额外一盒，每盒 WorldItems 件装备 + 盒专属 roll。
	BossBox struct {
		RegionGuaranteed int `toml:"region_guaranteed"`
		WorldItems       int `toml:"world_items"`
	} `toml:"boss_box"`
}

// MatRef 强化材料引用：gem = items.key（支持 bless→gem_bless 前缀回退）。
type MatRef struct {
	Gem  string
	Item string
	N    int
}

// ResolvedMat 加载期把 gem 名解析为 items.id。
type ResolvedMat struct {
	ItemID int
	N      int
}
type EnhanceRow struct {
	Mode      string
	Level     int
	Gem       string
	Materials []MatRef `toml:"materials"`
	Rate      int
	Fail      string
	Cost      int64
	Season    int
	// Resolved 加载期算好：materials + bless_direct 单 gem 归一（ItemID 已解析）。
	Resolved []ResolvedMat `toml:"-"`
}
type Enhances struct {
	Enhance []EnhanceRow `toml:"enhance"`
	// P6 B6-5：翅膀三代与属性帧（同文件 [[wing]] / [wing_meta]，此前从未被解析=纯文档表）。
	Wing     []WingRow `toml:"wing"`
	WingMeta WingMeta  `toml:"wing_meta"`
}

type Npc struct {
	ID    int
	Key   string
	Name  string
	Map   string
	X, Y  int
	Func  string
	Model int
}
type Npcs struct{ Npc []Npc }

// ---------- P2：传送口 / 转职试炼 ----------

// Portal 传送口（portals.toml）：kind=5 实体布点；level=进入 to 图门槛。
type Portal struct {
	ID    int
	Key   string
	Name  string
	Map   string
	X, Y  int
	To    string `toml:"to"`
	ToX   int    `toml:"to_x"`
	ToY   int    `toml:"to_y"`
	Level int
}
type Portals struct{ Portal []Portal }

// Job 转职试炼行（jobs.toml，数值/01 §4 三表：接受→计数→交付）。
// 文案 %L/%C/%G/%F/%K = 等级/职业名/击杀目标/费用/当前计数 占位。
type Job struct {
	Stage        int
	Name         string
	Level        int
	Fee          int64   `toml:"fee"`
	KillGoal     int     `toml:"kill_goal"`
	ExpBonus     float64 `toml:"exp_bonus"`
	TextLock     string  `toml:"text_lock"`
	TextOffer    string  `toml:"text_offer"`
	TextProgress string  `toml:"text_progress"`
	TextDeliver  string  `toml:"text_deliver"`
	TextDone     string  `toml:"text_done"`
}
type Jobs struct{ Job []Job }

// Quest 任务链行（quests.toml，C2-2 最小框架）。链序 = ID 升序且必须从 1 连续，
// 新号进场自动接 ID=1；交付后推进到 ID+1，越过尾条即链毕。
// Type 三型：reach=进入 Map 即交付；kill=在 Map 击杀计数；offer=与 Npc 对话扣 Item×Need 交付。
type Quest struct {
	ID         int
	Key        string
	Name       string
	Type       string
	Map        string
	Npc        string
	Item       string
	Need       int
	RewardExp  int64 `toml:"reward_exp"`
	RewardGold int64 `toml:"reward_gold"`
	Text       string
	DoneText   string `toml:"done_text"`
}
type Quests struct{ Quest []Quest }

// QuestTypes 任务三型枚举（载入期校验用，客户端 tracker 同口径显示图标位）。
var QuestTypes = map[string]bool{"reach": true, "kill": true, "offer": true}

// ---------- P5：建筑与障碍 / 攻速 ----------

// Structure 建筑/障碍矩形（structures.toml）。X/Y = **左下角** tile（y 北正，与 entity 同系），
// 覆盖格集合 = [X, X+W) × [Y, Y+H)（左下闭、右上开）。三端栅格化必须同定义（world/terrain.go 为基准）。
// Kind = 客户端占位绘制风格；Key = 贴图键 assets/buildings/<key>.png（缺图退占位）。
type Structure struct {
	ID     int
	Map    string
	Kind   string
	Key    string
	Name   string
	X, Y   int
	W, H   int
	Block  bool
	Height int
}
type Structures struct{ Structure []Structure }

// Covers 矩形是否覆盖 tile (ix,iy)（左下闭、右上开）。
func (s *Structure) Covers(ix, iy int) bool {
	return ix >= s.X && ix < s.X+s.W && iy >= s.Y && iy < s.Y+s.H
}

// StructureKinds 客户端占位色板已实现的种类（新种先加色板再入库，避免"未知即隐形"）。
var StructureKinds = map[string]bool{
	"house": true, "wall": true, "tower": true, "tree": true, "rock": true,
	"well": true, "statue": true, "altar": true, "arch": true, "tent": true,
	"crystal": true, "fountain": true, "fence": true,
}

// StructureKindIDs 协议 map_struct.kind 的枚举值（proto.toml 注释同序，三端共用）。
// 新增 kind 只在表尾追加编号，禁止复用/重排（协议只增不改）。
var StructureKindIDs = map[string]uint8{
	"house": 1, "wall": 2, "tower": 3, "tree": 4, "rock": 5, "well": 6, "statue": 7,
	"altar": 8, "arch": 9, "tent": 10, "crystal": 11, "fountain": 12, "fence": 13,
}

// KindID 结构 kinds 枚举 → 协议编号（未知=0，客户端退占位）。
func (s *Structure) KindID() uint8 { return StructureKindIDs[s.Kind] }

type Shop struct {
	Npc   string
	Items []string
}
type Shops struct{ Shop []Shop }

type Map struct {
	ID     int
	Key    string
	Name   string
	W, H   int
	Biome  string
	Safe   bool
	BirthX int  `toml:"birth_x"`
	BirthY int  `toml:"birth_y"`
	Floors int  // C2-5：多层图的层数（tower=10/cave=3/event_bc=6）。**首发只跑单层**——层间电梯/逐层刷怪未实现，字段仅声明，别当"塔有 10 层可爬"的承诺（见 maps.toml tower 注）。
	OpenPv bool `toml:"open_pvp"`
	// OpenSeason C2-5 赛季开关表：<=Config.Season 才在首发开放；> = 锁定（首发不做，留待后续赛季）。
	// 缺省 1。锁定图不许有传送口指向（validateMapSeasons），进场只给"赛季 X 开放"文案而非空图。
	OpenSeason int `toml:"open_season"`
}
type Maps struct {
	Map  []Map
	Meta struct {
		ViewRange int `toml:"view_range"`
	} `toml:"map_meta"`
}

// Spawn 一行布点 = 某图上某物种的常驻数与**环形布点带**（B6-6）。
// BandMin/BandMax 以入图落点（map birth）为心、单位格：越深越硬的设计口径由这两个数表达，
// 取代以前 mob.go 写死的"出生点 8~28 一圈"（那张图上所有等级的怪都挤在门口）。
// Ring 键已删除：旧值只被 spawnPoint 拿去和 20 取 min，实际不起作用（半死配置）。
type Spawn struct {
	Map      string
	Monster  string
	Count    int
	RespawnS int  `toml:"respawn_s"` // 0=取 [spawn_meta].respawn_default_s；world 行必须留空
	BandMin  int  `toml:"band_min"`
	BandMax  int  `toml:"band_max"`
	World    bool // 本行是世界 Boss 实例（怪行须 world_boss+boss）
}
type Spawns struct {
	Spawn []Spawn
	Meta  SpawnMeta `toml:"spawn_meta"`
}

type ExpFormula struct {
	BaseDiv         int     `toml:"base_div"`
	BaseAdd         int     `toml:"base_add"`
	DamageThreshold int     `toml:"damage_threshold"`
	HighCompLevel   int     `toml:"high_comp_level"`
	GlobalMult      float64 `toml:"global_mult"`
	NewbieBuffMult  float64 `toml:"newbie_buff_mult"`
	NewbieBuffLevel int     `toml:"newbie_buff_level"`
}
type Config struct {
	Season     int        `toml:"season"` // P1：赛季闸门（缺省 1；+12~15/霜羽等按此关闭）
	LevelCap   int        `toml:"level_cap"`
	TickHz     int        `toml:"tick_hz"`
	ExpFormula ExpFormula `toml:"exp_formula"`
	ExpMult    struct {
		Elite float64 `toml:"elite"`
		// WorldBossParty：世界 Boss 参与者经验倍率（04 号 §3.1"按伤害份额 ×2.5"）。
		// B6-6 之前这个键在表里但没人读（死配置），现在由 world/boss.go 消费。
		WorldBossParty float64 `toml:"world_boss_party"`
	} `toml:"exp_mult"`
	// WorldBoss = config.toml [world_boss]（B6-6 起有消费者：刷新秒/伤害榜发盒/实例数对账）。
	WorldBoss     WorldBoss `toml:"world_boss"`
	AoiRadiusTile int       `toml:"aoi_radius_tile"`
	PlayerSpeed   float64   `toml:"player_speed"` // tile/s
	MapGlobal     struct {
		ViewRange int `toml:"view_range"`
	} `toml:"map_global"`
	TierMax struct {
		High int `toml:"high"` // 端订阅上限（服务端详细设计 §3.2）：PC/中配/掌机
		Mid  int `toml:"mid"`
		Low  int `toml:"low"`
	} `toml:"tier_max"`
	Session struct {
		SuspendTTL int    `toml:"suspend_ttl_s"` // P2：断线 SUSPENDED 托管秒数（缺省 60）
		TownMap    string `toml:"town_map"`      // P2：回城卷轴目标图（缺省 royalia）
	} `toml:"session"`
	// P3 组队（01 号 §3；config.toml 顶层键，无表改动 digest 不变）
	PartyExpBonusPerMember float64 `toml:"party_exp_bonus_per_member"`
	PartyMemberCap         int     `toml:"party_member_cap"`
	// P5 攻速（设定/15 §1.4 攻击间隔基准 800−5.33·AS 的**首发档**变体：基准下移保手感）
	Atk AtkParams `toml:"atk"`
	// P6 B6 死亡惩罚（config.toml [death_penalty]，02 号 §7 D6 定稿）。
	// 以前 combat.go 里硬编码 2%，表改了不生效——B3 审计只会看到"经验凭空少了 2%"，查不到来源。
	Death DeathPenalty `toml:"death_penalty"`
	// P6 B6 最小 PK（config.toml [pk]，D6=A：只做"能不能打、打了什么代价"，不做公会/竞技场）。
	Pk PkParams `toml:"pk"`
	// P6 B6-2 技能槽上限（01 号 §5"每职业主动技能上限 6"）。以前只写在 config.toml 里没被读，
	// 是死配置；现在既用于加载期校验（超上限=表错，直接 fatal），也是技能书面板的显示上限。
	SkillSlotCap int `toml:"skill_slot_cap"`
	// P6 B6-2 逐技能节奏的全局参数（config.toml [skill]）。
	Skill SkillTiming `toml:"skill"`
	// P6 B6-3 耐久与修理（config.toml [durability]）。原 enhance.toml 的 durability_rule
	// 只是一句没人读的注释串（死配置），现在规则搬进本表并被 world 真读。
	Dur Durability `toml:"durability"`
	// P6 B6-4 消耗品与临时增益（config.toml [buff]）。加成栈的三条闸（位上限/公共冷却/
	// 时长上限）都在这，item 表只声明"这颗药给什么"，不声明规则——规则散在物品表里
	// 就没法整体调节奏（B6-2 的 [skill] 同思路）。
	Buff BuffRule `toml:"buff"`
}

// SkillTiming 逐技能 delay/cooldown 的全局兜底（config.toml [skill]）。
type SkillTiming struct {
	DefaultCdMs  int `toml:"default_cd_ms"`   // 表内未写 cd_ms 的技能回落档（旧行为=500ms）
	LowTierCdPct int `toml:"low_tier_cd_pct"` // 掌机 tier=2 的 CD 放大百分比（150=×1.5，01 号 §5 风之步条目的全局化）
	MaxDelayMs   int `toml:"max_delay_ms"`    // 公共硬直上限（防表里写出 5s 蓄力把玩家钉住）
}

// DeathPenalty 死亡惩罚（02 号 §7 定稿：白名 2% / 红名 5% + 概率爆装）。
type DeathPenalty struct {
	White float64 `toml:"white"` // 白名：扣当前级需求经验比例
	Red   float64 `toml:"red"`   // 红名：扣经验比例（并触发爆装判定）
	// 黑名（深红）才可能爆强化装。本批只做白/红两档，字段留着让表意完整，
	// 落地时不必再改结构（见 pvp.go 的 redDrop 注释）。
	BlackDropsEnhanced bool    `toml:"black_drops_enhanced"`
	AfkModeMult        float64 `toml:"afk_mode_mult"`      // 掌机挂机模式惩罚再减半（F 线，PC 端不用）
	DisconnectGuardS   int     `toml:"disconnect_guard_s"` // 断线托管保护秒数（与 session.suspend_ttl_s 同义，保留表口径）
}

// PkParams 最小 PK 参数（数值取自 03 号 §2"安全区仅王都"+ 02 号 §7 惩罚分档）。
type PkParams struct {
	Enabled       bool `toml:"enabled"`         // 关 = 全服玩家互不可伤（P5 行为，回归/掌机链路零风险）
	RedOnKill     bool `toml:"red_on_kill"`     // true=一次击杀即红名；false=按 pk_value_kill 累加过阈值
	LevelWindow   int  `toml:"level_window"`    // 非开放图：|等级差| > 此值打不动（防大号屠小号）
	PkValueKill   int  `toml:"pk_value_kill"`   // 击杀一名玩家 +多少 pk 值
	PkValueHit    int  `toml:"pk_value_hit"`    // 命中一名玩家 +多少（持续施压也涨，不靠补刀定名）
	RedThreshold  int  `toml:"red_threshold"`   // pk 值 ≥ 此即红名
	DecayS        int  `toml:"decay_s"`         // 每多少秒无 PK 行为 -1（红名洗白耗时）
	RedDropChance int  `toml:"red_drop_chance"` // 红名被杀爆 1 件装备的百分比
	// PvpHitOption PvP 命中的全局系数（设定/15 §1.2 的 g_fSuccessAttackRateOption，100=原样）。
	// 玩家互殴不复用对怪命中式：同段位用怪式只有 ~5% 命中，PK 等于没开（B6 取证实测 60 挥 5 中）。
	PvpHitOption int `toml:"pvp_hit_option"`
}

// DefaultPkParams P6 B6：表未写 [pk] 时的兜底（**默认关**——老测试与掌机链路不能被新玩法意外点亮）。
func DefaultPkParams() PkParams { return defaultPk }

// DefaultDeathPenalty 02 号 §7 D6 定稿值。
func DefaultDeathPenalty() DeathPenalty { return defaultDeath }

// AtkParams P5 攻速→出手间隔参数（config.toml [atk]）。
// AS = base_as + 有效敏捷÷职业 agi_div + Σ装备(spd/bonus_spd)，封顶 ASCap；
// delay_ms = clamp(BaseMS − Coef·AS, MinMS, MaxMS)；tick 数 = round(delay_ms ÷ (1000/tick_hz))。
type AtkParams struct {
	BaseMS int     `toml:"base_ms"` // AS=0 时的出手间隔 ms
	Coef   float64 `toml:"as_coef"` // 每点 AS 削减 ms（0.97k gDecTimePerAttackSpeed=5.33）
	MinMS  int     `toml:"min_ms"`  // 出手间隔下限 ms（0.97k gMinimumAttackSpeedTime=200）
	MaxMS  int     `toml:"max_ms"`  // 上限 ms（空手/重武器封顶）
	ASCap  int     `toml:"as_cap"`  // AS 有效上限（防敏装堆爆）
}

// DefaultAtkParams 表缺省兜底（与 Load 内应用的缺省一致，供无快照的竖切路径复用）。
func DefaultAtkParams() AtkParams {
	return AtkParams{BaseMS: defaultAtkBaseMS, Coef: defaultAtkCoef,
		MinMS: defaultAtkMinMS, MaxMS: defaultAtkMaxMS, ASCap: defaultAtkASCap}
}

// DefaultTierCap P5 B5：AOI 订阅上限缺省（服务端详细设计 §3.2）——0=High PC 200 /
// 1=Mid 120 / 2=Low 掌机 24。表里 [tier_max] 未填或填 0 时由 world 侧兜底调用。
func DefaultTierCap(tier uint8) int {
	switch tier {
	case 2:
		return defaultTierLow
	case 1:
		return defaultTierMid
	}
	return defaultTierHigh
}

// 客户端档位（hello.tier，与 world 侧 Sink.Tier() 同源）：0=High PC / 1=Mid / 2=Low 掌机。
const (
	TierHigh uint8 = 0
	TierMid  uint8 = 1
	TierLow  uint8 = 2
)

// MaxSkillSlots P6 B6-2：服务端为每角色保留冷却槽的物理上限（world 用它开数组）。
// skill_slot_cap 是**表口径**上限（首发 6），本常量是**实现口径**上限：表里写超过 16 直接载入失败，
// 免得运行期"槽位合法但数组越界"变成静默不冷却。
const MaxSkillSlots = 16

// SkillCdMS P6 B6-2：该技能在此端档位的再施冷却（毫秒）。
// 只有 Low（ESP32 掌机）按 [skill].low_tier_cd_pct 放大——01 号 §5 只给了"风之步 掌机端 CD 加长 50%"
// 一条样本，本批把它升成全局规则（对 PC 零影响）。表没写 cd_ms 的技能回落 default_cd_ms（=旧 500ms 档）。
func (c *Config) SkillCdMS(sk Skill, tier uint8) int {
	cd := sk.CdMs
	if cd <= 0 {
		cd = c.Skill.DefaultCdMs
	}
	if cd <= 0 {
		cd = defaultSkillCdMS
	}
	if tier == TierLow && c.Skill.LowTierCdPct > 100 {
		cd = cd * c.Skill.LowTierCdPct / 100
	}
	return cd
}

// SkillDelayMS P6 B6-2：施法公共硬直（毫秒，Load 已夹进 [0, max_delay_ms]）。
// 故意**不**按档位放大：delay 对应一段看得见的施法动作，拉长只会让掌机手感变黏；
// 机会成本由 CD 承担（SkillCdMS 会放大）。
func (c *Config) SkillDelayMS(sk Skill) int {
	if sk.DelayMs < 0 {
		return 0
	}
	return sk.DelayMs
}

// Ticks P6 B6-2：毫秒 → tick（四舍五入；缺 tick_hz 时按 20Hz 兜底）。
func (c *Config) Ticks(ms int) int64 {
	hz := c.TickHz
	if hz <= 0 {
		hz = 20
	}
	if ms <= 0 {
		return 0
	}
	return int64(math.Round(float64(ms) * float64(hz) / 1000.0))
}

// ClampAS 把 AS 收进 [0, ASCap]。
func (a AtkParams) ClampAS(as int) int {
	if as < 0 {
		return 0
	}
	if a.ASCap > 0 && as > a.ASCap {
		return a.ASCap
	}
	return as
}

// DelayMS AS → 出手间隔 ms（含上下限 clamp）。
func (a AtkParams) DelayMS(as int) int {
	ms := float64(a.BaseMS) - a.Coef*float64(a.ClampAS(as))
	if ms < float64(a.MinMS) {
		ms = float64(a.MinMS)
	}
	if a.MaxMS > 0 && ms > float64(a.MaxMS) {
		ms = float64(a.MaxMS)
	}
	return int(math.Round(ms))
}

// 缺省值（数值文档未覆盖的运行时参数；设计红线见服务端详细设计 §4/§5）
const (
	defaultAoiRadiusTile = 15  // 03 号 §2：视野 15 格三端一致
	defaultPlayerSpeed   = 4.0 // tile/s，M0 暂定
	defaultTierHigh      = 200
	defaultTierMid       = 120
	defaultTierLow       = 24 // high/mid/low AOI 实体上限
	// P5 攻速缺省档（表未写 [atk] 时兜底；基准取 0.97k 判定线下移一档，见设定/15 §1.4）
	defaultAtkBaseMS = 520
	defaultAtkCoef   = 5.33
	defaultAtkMinMS  = 180
	defaultAtkMaxMS  = 900
	defaultAtkASCap  = 80
	// P6 B6-2 逐技能节奏缺省（表未写 [skill] 或某技能没填 cd_ms 时兜底）。
	// defaultSkillCdMS=500ms 就是旧全局 cdSkillTick=10 tick 的等价档：没填的技能和以前一模一样，
	// 逐技能档只改"表里真写了的"，避免一次调表把所有手感推倒重来。
	defaultSkillSlotCap    = 6
	defaultSkillCdMS       = 500
	defaultLowTierCdPct    = 150 // 掌机 CD ×1.5（01 号 §5"风之步 掌机端 CD 加长 50%"）
	defaultSkillMaxDelayMS = 3000
)

// P6 B6 缺省表（[death_penalty] / [pk] 键缺失或写成 0 时兜底；Enabled 不在这里兜，见 Load 注）。
var (
	defaultDeath = DeathPenalty{White: 0.02, Red: 0.05, BlackDropsEnhanced: true,
		AfkModeMult: 0.5, DisconnectGuardS: 60}
	defaultPk = PkParams{Enabled: false, RedOnKill: false, LevelWindow: 10,
		PkValueKill: 60, PkValueHit: 2, RedThreshold: 60, DecayS: 60, RedDropChance: 30,
		PvpHitOption: 100}
)

// ---------- 加载与热载 ----------

type Snapshot struct {
	Classes      *Classes
	Monsters     *Monsters
	Items        *Items
	Maps         *Maps
	Spawns       *Spawns
	Drops        *Drops
	Enhance      *Enhances
	Npcs         *Npcs
	Shops        *Shops
	Portals      *Portals              // P2
	Jobs         *Jobs                 // P2
	Quests       *Quests               // C2-2 任务链（单链线性，三型 reach/kill/offer）
	MobSkills    *MobSkills            // C2-4 怪技能（六行为）
	MobSkillMap  map[string][]MobSkill // monster key → 技能行（载入期建索引，tick 现取）
	Structures   *Structures           // P5 建筑/障碍（外观层：贴图键/占地/遮挡高度）
	Terrain      []*TerrainGrid
	TerrainBy    map[string]*TerrainGrid // mapKey → 逐格权威（无文件的图为 nil = 全可走）
	TerrainNotes []string                // P5 加载期漂移提示（矩形阻挡 vs 逐格可走的差异说明）
	Config       *Config
	Digest       string // sha256(表文件内容)，登录握手用
	Loaded       string // 时间戳，可观测
}

type Store struct{ v atomic.Pointer[Snapshot] }

// Get 返回当前快照（tick 边界读一次，整帧使用——RCU 语义）。
func (s *Store) Get() *Snapshot { return s.v.Load() }

// Load 解析 dir 下全部表；任何校验失败返回 error 且**不替换**旧快照。
func (s *Store) Load(dir string) error {
	files := []string{"classes.toml", "monsters.toml", "items.toml", "maps.toml", "spawns.toml",
		"drops.toml", "enhance.toml", "npcs.toml", "shops.toml", "portals.toml", "jobs.toml",
		"structures.toml", "config.toml", "quests.toml", "mob_skills.toml"}
	h := sha256.New()
	var names []string
	for _, f := range files {
		p := filepath.Join(dir, f)
		b, err := os.ReadFile(p)
		if err != nil {
			return fmt.Errorf("dataspec: %w", err)
		}
		names = append(names, f+":"+fmt.Sprint(len(b)))
		h.Write(b)
	}
	// P5 逐格地形：目录内全部文件参与 digest（改名/增删图=可观测的数据变更）
	tfiles, err := TerrainFiles(dir)
	if err != nil {
		return err
	}
	for _, p := range tfiles {
		b, err := os.ReadFile(p)
		if err != nil {
			return fmt.Errorf("dataspec: terrain: %w", err)
		}
		names = append(names, filepath.Base(p)+":"+fmt.Sprint(len(b)))
		h.Write(b)
	}

	var classes Classes
	if _, err := toml.DecodeFile(filepath.Join(dir, "classes.toml"), &classes); err != nil {
		return fmt.Errorf("classes.toml: %w", err)
	}
	var monsters Monsters
	if _, err := toml.DecodeFile(filepath.Join(dir, "monsters.toml"), &monsters); err != nil {
		return fmt.Errorf("monsters.toml: %w", err)
	}
	var items Items
	if _, err := toml.DecodeFile(filepath.Join(dir, "items.toml"), &items); err != nil {
		return fmt.Errorf("items.toml: %w", err)
	}
	var maps Maps
	if _, err := toml.DecodeFile(filepath.Join(dir, "maps.toml"), &maps); err != nil {
		return fmt.Errorf("maps.toml: %w", err)
	}
	var spawns Spawns
	if _, err := toml.DecodeFile(filepath.Join(dir, "spawns.toml"), &spawns); err != nil {
		return fmt.Errorf("spawns.toml: %w", err)
	}
	var drops Drops
	if _, err := toml.DecodeFile(filepath.Join(dir, "drops.toml"), &drops); err != nil {
		return fmt.Errorf("drops.toml: %w", err)
	}
	var enhances Enhances
	if _, err := toml.DecodeFile(filepath.Join(dir, "enhance.toml"), &enhances); err != nil {
		return fmt.Errorf("enhance.toml: %w", err)
	}
	var npcs Npcs
	if _, err := toml.DecodeFile(filepath.Join(dir, "npcs.toml"), &npcs); err != nil {
		return fmt.Errorf("npcs.toml: %w", err)
	}
	var shops Shops
	if _, err := toml.DecodeFile(filepath.Join(dir, "shops.toml"), &shops); err != nil {
		return fmt.Errorf("shops.toml: %w", err)
	}
	var portals Portals // P2
	if _, err := toml.DecodeFile(filepath.Join(dir, "portals.toml"), &portals); err != nil {
		return fmt.Errorf("portals.toml: %w", err)
	}
	var jobs Jobs // P2
	if _, err := toml.DecodeFile(filepath.Join(dir, "jobs.toml"), &jobs); err != nil {
		return fmt.Errorf("jobs.toml: %w", err)
	}
	var quests Quests // C2-2
	if _, err := toml.DecodeFile(filepath.Join(dir, "quests.toml"), &quests); err != nil {
		return fmt.Errorf("quests.toml: %w", err)
	}
	var structures Structures // P5
	if _, err := toml.DecodeFile(filepath.Join(dir, "structures.toml"), &structures); err != nil {
		return fmt.Errorf("structures.toml: %w", err)
	}
	var mobSkills MobSkills // C2-4
	if _, err := toml.DecodeFile(filepath.Join(dir, "mob_skills.toml"), &mobSkills); err != nil {
		return fmt.Errorf("mob_skills.toml: %w", err)
	}
	var cfg Config
	if _, err := toml.DecodeFile(filepath.Join(dir, "config.toml"), &cfg); err != nil {
		return fmt.Errorf("config.toml: %w", err)
	}
	// P6 B6-3：耐久规则先归一（装备行的 dur 上限校验要用 plus 阶梯，必须在 items 校验之前）
	if err := cfg.Dur.Normalize(); err != nil {
		return err
	}
	// P6 B6-4：增益规则同理（消耗品行的 buff_val/buff_dur_s 上限来自 [buff]）
	if err := cfg.Buff.Normalize(); err != nil {
		return err
	}
	// P6 B6-6：布点元参数与世界 Boss 口径先归一（缺省值就是 04 号定稿的那组数），
	// 之后 LinkTerrain 完了才做布点校验——band 上限要拿图内切半径换算。
	if err := spawns.Meta.Normalize(); err != nil {
		return err
	}
	if err := cfg.WorldBoss.Normalize(); err != nil {
		return err
	}
	snap := &Snapshot{Classes: &classes, Monsters: &monsters, Items: &items, Maps: &maps, Spawns: &spawns,
		Drops: &drops, Enhance: &enhances, Npcs: &npcs, Shops: &shops, Portals: &portals, Jobs: &jobs,
		Quests:     &quests,
		MobSkills:  &mobSkills,
		Structures: &structures, Config: &cfg, Digest: fmt.Sprintf("%x", h.Sum(nil))[:16]}
	msm := map[string][]MobSkill{}
	for _, sk := range mobSkills.Skill {
		msm[sk.Monster] = append(msm[sk.Monster], sk)
	}
	snap.MobSkillMap = msm

	// 校验：id 唯一、tick 合理
	seen := map[int]string{}
	for _, c := range classes.Class {
		if dup, ok := seen[c.ID]; ok {
			return fmt.Errorf("duplicate class id %d (%s/%s)", c.ID, dup, c.Key)
		}
		seen[c.ID] = c.Key
	}
	// 校验：装备表 id 唯一不复用、槽位/职业合法、武器有攻、防具有防
	seenItem := map[int]string{}
	for _, it := range items.Item {
		if it.ID <= 0 || it.Key == "" {
			return fmt.Errorf("item bad id/key: %+v", it)
		}
		if dup, ok := seenItem[it.ID]; ok {
			return fmt.Errorf("duplicate item id %d (%s/%s)", it.ID, dup, it.Key)
		}
		seenItem[it.ID] = it.Key
		if it.Slot < 0 || it.Slot > SlotWing {
			return fmt.Errorf("item %s bad slot %d", it.Key, it.Slot)
		}
		// P6 B6-5 翅膀（slot 7）只许声明身份：id/key/name/price/model/slot。
		// 等级·攻防·吸收全部由 [[wing]] + [wing_meta] 在载入期注入——两处都写数值，
		// 改表时必然只改一处，然后玩家面板与配方说明长期不一致。
		if it.Slot == SlotWing {
			if it.Level != 0 || it.Def != 0 || it.DmgMin != 0 || it.DmgMax != 0 ||
				it.PlusAtk != 0 || it.PlusDef != 0 || it.Spd != 0 || it.Dur != 0 || it.Stack != 0 {
				return fmt.Errorf("wing %s must not carry stats (数值归 [[wing]]/wing_meta 注入)", it.Key)
			}
			if it.Cls != 0 {
				return fmt.Errorf("wing %s cls %d（翅膀按本职业武器合成，产出件通用）", it.Key, it.Cls)
			}
			if it.Price <= 0 {
				return fmt.Errorf("wing %s has no price", it.Key)
			}
			continue // 下面那段是 1..6 装备的规则，翅膀不适用（无耐久、无武器攻速）
		}
		if it.Cls < 0 || it.Cls > 3 {
			return fmt.Errorf("item %s bad cls %d", it.Key, it.Cls)
		}
		if it.Slot == 0 {
			// P1 消耗品/技能书：材料须可堆叠，书须带合法技能槽与职业
			if it.Skill > 0 {
				if it.Cls < 1 || it.Cls > 3 {
					return fmt.Errorf("book %s bad cls %d", it.Key, it.Cls)
				}
				if it.Skill < 2 || it.Skill > 6 {
					return fmt.Errorf("book %s bad skill slot %d", it.Key, it.Skill)
				}
			} else if it.Stack <= 0 {
				return fmt.Errorf("slot0 item %s needs stack or skill", it.Key)
			}
			if it.Price <= 0 {
				return fmt.Errorf("item %s has no price", it.Key)
			}
		}
		if it.Skill > 0 && it.Slot != 0 {
			return fmt.Errorf("book %s must use slot 0", it.Key)
		}
		if it.Slot == 1 && it.DmgMin <= 0 {
			return fmt.Errorf("weapon %s has no dmg", it.Key)
		}
		// P5 攻速：武器必有 spd（1..60，越大越快）；非武器不得填；穿戴加值限 0..20
		if it.Slot == 1 && (it.Spd < 1 || it.Spd > 60) {
			return fmt.Errorf("weapon %s bad spd %d", it.Key, it.Spd)
		}
		if it.Slot != 1 && it.Spd != 0 {
			return fmt.Errorf("non-weapon %s has spd %d", it.Key, it.Spd)
		}
		if it.BonusSpd < 0 || it.BonusSpd > 20 {
			return fmt.Errorf("item %s bad bonus_spd %d", it.Key, it.BonusSpd)
		}
		if it.Slot > 1 && it.Def <= 0 {
			return fmt.Errorf("armor %s has no def", it.Key)
		}
		// P6 B6-3 耐久：装备必须有基线耐久（+15 追加后仍要塞进 bag_delta 的 u8 损耗字段），
		// 材料/书不得填。上限卡死在 255 是协议约束，不是数值偏好——想加高 dur 先改线格式。
		if it.Slot >= 1 {
			if it.Dur < 1 {
				return fmt.Errorf("equip %s has no dur", it.Key)
			}
			if it.Dur > DurCapU8 {
				return fmt.Errorf("equip %s dur %d > %d", it.Key, it.Dur, DurCapU8)
			}
			if it.Dur+cfg.Dur.PlusGain(15) > DurCapU8 {
				return fmt.Errorf("equip %s dur %d + 强化满级追加 %d = %d > u8 耐久字段上限 %d",
					it.Key, it.Dur, cfg.Dur.PlusGain(15), it.Dur+cfg.Dur.PlusGain(15), DurCapU8)
			}
		} else if it.Dur != 0 {
			return fmt.Errorf("non-equip %s has dur %d", it.Key, it.Dur)
		}
		// P6 B6-4 消耗品：heal/buff 只允许出现在 slot=0（装备上填了=第二套面板来源，拒）。
		if it.Slot >= 1 {
			if it.HealHP != 0 || it.HealMP != 0 || it.BuffKind != 0 || it.BuffVal != 0 || it.BuffDurS != 0 || it.UseCd != 0 {
				return fmt.Errorf("equip %s must not carry consumable fields", it.Key)
			}
		} else if it.HealHP != 0 || it.HealMP != 0 || it.BuffKind > 0 {
			// 判据用 !=0：写成 >0 时"heal_hp=-50"会整段跳过（负数照样进表，客户端显示成
			// 一个奇怪的 +4294967246），这条校验就白加了。
			if it.HealHP < 0 || it.HealMP < 0 {
				return fmt.Errorf("consumable %s has negative heal", it.Key)
			}
			if it.BuffKind > MaxBuffKind {
				return fmt.Errorf("consumable %s bad buff_kind %d (1..%d)", it.Key, it.BuffKind, MaxBuffKind)
			}
			if it.BuffKind > 0 {
				if it.BuffVal < 1 || it.BuffDurS < 1 {
					return fmt.Errorf("buff item %s needs buff_val/buff_dur_s", it.Key)
				}
				if it.BuffVal > cfg.Buff.MaxVal {
					return fmt.Errorf("buff item %s buff_val %d > buff.max_val %d", it.Key, it.BuffVal, cfg.Buff.MaxVal)
				}
				if it.BuffDurS > cfg.Buff.MaxDurS {
					return fmt.Errorf("buff item %s buff_dur_s %d > buff.max_dur_s %d", it.Key, it.BuffDurS, cfg.Buff.MaxDurS)
				}
			}
			// 药水至少要有个效果，否则"使用"这一路没有可断言的结果
			if it.HealHP+it.HealMP+it.BuffVal <= 0 {
				return fmt.Errorf("consumable %s has no effect", it.Key)
			}
		}
		if it.Level < 1 {
			return fmt.Errorf("item %s bad level req %d", it.Key, it.Level)
		}
	}
	// P1 引用校验：drop roll key → items.key（skill_book 例外=按职业随机书）
	for _, r := range drops.Roll {
		if r.Key == "skill_book" {
			continue
		}
		if it := findItemByKey(&items, r.Key); it == nil {
			return fmt.Errorf("drop roll %q references unknown item", r.Key)
		} else if it.Stack <= 0 {
			return fmt.Errorf("drop roll %q target not stackable", r.Key)
		}
	}
	if drops.Pickup.FirstS <= 0 {
		drops.Pickup.FirstS = 5
	}
	if drops.Pickup.PartyS <= 0 { // P3 队伍掉落保护窗口
		drops.Pickup.PartyS = 10
	}
	if drops.Zen.PerLevelMin <= 0 {
		drops.Zen.PerLevelMin, drops.Zen.PerLevelMax = 3, 6
	}
	// 强化表：模式/等级/概率合法；材料 gem 名解析到 items.key（bless→gem_bless 前缀回退）
	seenEnh := map[string]bool{}
	for i := range enhances.Enhance {
		row := &enhances.Enhance[i]
		if row.Mode != "bless_direct" && row.Mode != "chaos_mix" {
			return fmt.Errorf("enhance bad mode %q", row.Mode)
		}
		if row.Level < 1 || row.Level > 15 {
			return fmt.Errorf("enhance bad level %d", row.Level)
		}
		k := fmt.Sprintf("%s/%d", row.Mode, row.Level)
		if seenEnh[k] {
			return fmt.Errorf("duplicate enhance row %s", k)
		}
		seenEnh[k] = true
		if row.Rate < 1 || row.Rate > 100 {
			return fmt.Errorf("enhance %s bad rate %d", k, row.Rate)
		}
		switch row.Fail {
		case "none", "down1", "down_to_6", "down_to_7", "down2", "down3":
		default:
			return fmt.Errorf("enhance %s bad fail %q", k, row.Fail)
		}
		var resolved []ResolvedMat
		if row.Gem != "" {
			id := gemItemID(&items, row.Gem)
			if id == 0 {
				return fmt.Errorf("enhance %s gem %q unknown", k, row.Gem)
			}
			resolved = append(resolved, ResolvedMat{ItemID: id, N: 1})
		}
		for _, mt := range row.Materials {
			if mt.Item != "" {
				// 这个分支过去是"非宝石占位（class_weapon_plus9 等，仅翅膀用）→ continue"，
				// 等于**静默吞掉一个材料**：谁在 [[enhance]] 里手写一件装备，账单就少收一项。
				// P6 B6-5 起翅膀有自己的谓词材料语法（[[wing]].materials.need_slot），强化台不收装备投入。
				return fmt.Errorf("enhance %s material %q：强化台只收宝石，装备类投入属于 [[wing]]", k, mt.Item)
			}
			id := gemItemID(&items, mt.Gem)
			if id == 0 {
				return fmt.Errorf("enhance %s material %q unknown", k, mt.Gem)
			}
			resolved = append(resolved, ResolvedMat{ItemID: id, N: mt.N})
		}
		if row.Mode == "chaos_mix" && len(resolved) == 0 {
			return fmt.Errorf("enhance %s has no resolvable materials", k)
		}
		row.Resolved = resolved
	}
	// P6 B6-5 翅膀三代：解析 + 载入期把属性注入产出件 + 拦死表（判据=不留死表）。
	// 必须在 items/enhance 之后：要用 items 找 out 件、用 shops/drops 判"这料能不能弄到手"。
	if err := validateWings(&enhances, &items, &shops, &drops); err != nil {
		return err
	}
	// NPC：id/key 唯一、map 存在、func 合法
	mapExists := map[string]bool{}
	for _, mp := range maps.Map {
		mapExists[mp.Key] = true
	}
	seenNpcID := map[int]bool{}
	seenNpcKey := map[string]bool{}
	for _, n := range npcs.Npc {
		if n.ID <= 0 || n.Key == "" {
			return fmt.Errorf("npc bad id/key %+v", n)
		}
		if seenNpcID[n.ID] || seenNpcKey[n.Key] {
			return fmt.Errorf("duplicate npc %d/%s", n.ID, n.Key)
		}
		seenNpcID[n.ID] = true
		seenNpcKey[n.Key] = true
		if !mapExists[n.Map] {
			return fmt.Errorf("npc %s references unknown map %q", n.Key, n.Map)
		}
		switch n.Func {
		case "shop", "enhance", "book", "job", "mix": // P2 起 job = 转职导师；P6 B6-5 起 mix = 翅膀合成师
		default:
			return fmt.Errorf("npc %s bad func %q", n.Key, n.Func)
		}
	}
	// 商店：npc 存在且为 shop/book 功能；货架条目存在于装备表且价格>0
	for _, sh := range shops.Shop {
		var n *Npc
		for i := range npcs.Npc {
			if npcs.Npc[i].Key == sh.Npc {
				n = &npcs.Npc[i]
			}
		}
		if n == nil {
			return fmt.Errorf("shop references unknown npc %q", sh.Npc)
		}
		if n.Func != "shop" && n.Func != "book" {
			return fmt.Errorf("shop npc %q func %q cannot stock", sh.Npc, n.Func)
		}
		for _, key := range sh.Items {
			it := findItemByKey(&items, key)
			if it == nil || it.Price <= 0 {
				return fmt.Errorf("shop %q stocks unknown/unpriced item %q", sh.Npc, key)
			}
		}
	}
	// P6 B6-6：怪物行字段契约（id/key 唯一、正数、伤害区间、ai 枚举、IR 分档、world_boss⇒boss）。
	// 布点几何与 1→80 等级阶梯的校验在 LinkTerrain 之后（要用图尺寸与"有无逐格卷"）。
	for _, mo := range monsters.Monster {
		// P5 攻速：0=按 AI 档位回退；显式值限 4..24 tick（200ms~1200ms @20Hz）
		if mo.AtkDelay != 0 && (mo.AtkDelay < 4 || mo.AtkDelay > 24) {
			return fmt.Errorf("monster %s bad atk_delay %d", mo.Key, mo.AtkDelay)
		}
	}
	if err := validateMonsters(&monsters, mapExists); err != nil {
		return err
	}
	// P2 传送口：id/key 唯一、两图存在、落点在目标图界内
	seenPorID := map[int]bool{}
	seenPorKey := map[string]bool{}
	for _, p := range portals.Portal {
		if p.ID <= 0 || p.Key == "" {
			return fmt.Errorf("portal bad id/key %+v", p)
		}
		if seenPorID[p.ID] || seenPorKey[p.Key] {
			return fmt.Errorf("duplicate portal %d/%s", p.ID, p.Key)
		}
		seenPorID[p.ID] = true
		seenPorKey[p.Key] = true
		if !mapExists[p.Map] {
			return fmt.Errorf("portal %s on unknown map %q", p.Key, p.Map)
		}
		mo := mapsById(p.To, &maps)
		if mo == nil {
			return fmt.Errorf("portal %s → unknown map %q", p.Key, p.To)
		}
		if p.ToX < 1 || p.ToX > mo.W || p.ToY < 1 || p.ToY > mo.H {
			return fmt.Errorf("portal %s landing (%d,%d) outside %s %dx%d", p.Key, p.ToX, p.ToY, mo.Key, mo.W, mo.H)
		}
		if p.Level < 0 {
			return fmt.Errorf("portal %s bad level %d", p.Key, p.Level)
		}
	}
	// P2 转职：stage 唯一且 ≥2 递增、目标图有 job NPC、文案齐全
	seenJobStage := map[int]bool{}
	hasJobNpc := false
	for _, n := range npcs.Npc {
		if n.Func == "job" {
			hasJobNpc = true
		}
	}
	for _, j := range jobs.Job {
		if j.Stage < 2 || seenJobStage[j.Stage] {
			return fmt.Errorf("job bad/duplicate stage %d", j.Stage)
		}
		seenJobStage[j.Stage] = true
		if j.Level < 1 || j.KillGoal < 0 || j.Fee < 0 {
			return fmt.Errorf("job stage %d bad gates", j.Stage)
		}
		if j.TextOffer == "" || j.TextDeliver == "" {
			return fmt.Errorf("job stage %d missing dialog lines", j.Stage)
		}
	}
	if len(jobs.Job) > 0 && !hasJobNpc {
		return fmt.Errorf("jobs defined but no npc func=job")
	}
	// P2 回城卷轴：recall 仅 slot0 堆叠品
	for _, it := range items.Item {
		if it.Recall > 0 && (it.Slot != 0 || it.Stack <= 0) {
			return fmt.Errorf("recall item %s must be stackable slot0", it.Key)
		}
	}
	// P5 建筑/障碍：几何合法性 + 功能点（出生/NPC/传送口/传送落点）不得落在阻挡格
	if err := validateStructures(&structures, &maps, &npcs, &portals); err != nil {
		return err
	}
	// C2-2 任务链：三型枚举、id 从 1 连续、引用（图/NPC/物品）真存在、reach 不许挂安全区
	if err := validateQuests(&quests, &maps, &npcs, &items); err != nil {
		return err
	}
	if err := validateMobSkills(&mobSkills, &monsters); err != nil {
		return err
	}
	// P5 逐格地形（可走性权威）：装载 + 功能点校验 + 与矩形漂移对账
	if err := LinkTerrain(snap, dir); err != nil {
		return err
	}
	// C2-5 赛季开关表：open_season<=Season 的图才在首发开放；逐格模式下（terrain/ 目录存在）
	// 可开图必须有逐格 terrain（否则开成全可走空图＝"假 bug"）；open_season>Season 的图锁定——
	// 不许有传送口指向它（不留能敲的锁门），进场只给"赛季 X 开放"文案。
	if err := validateMapSeasons(snap, &maps, &portals, &cfg); err != nil {
		return err
	}
	// P6 B6-6 布点校验（必须在地形之后）：开放图密度 40~60、环形带几何、串图、
	// 世界 Boss 实例数对账，以及判据本体"1→80 每个等级都有同级差 ≤6 的可打怪"。
	if err := validateSpawnLayout(snap); err != nil {
		return err
	}
	if err := validateBossBox(&drops); err != nil {
		return err
	}
	if cfg.TickHz <= 0 || cfg.TickHz > 100 {
		return fmt.Errorf("bad tick_hz=%d", cfg.TickHz)
	}
	// 缺省回填：表里没写的运行时参数用设计默认，避免 0 值扩散到 world
	if cfg.AoiRadiusTile <= 0 {
		if cfg.MapGlobal.ViewRange > 0 {
			cfg.AoiRadiusTile = cfg.MapGlobal.ViewRange
		} else {
			cfg.AoiRadiusTile = defaultAoiRadiusTile
		}
	}
	if cfg.PlayerSpeed <= 0 {
		cfg.PlayerSpeed = defaultPlayerSpeed
	}
	if cfg.TierMax.High <= 0 {
		cfg.TierMax.High, cfg.TierMax.Mid, cfg.TierMax.Low = defaultTierHigh, defaultTierMid, defaultTierLow
	}
	if cfg.LevelCap <= 0 {
		cfg.LevelCap = 200
	}
	if cfg.Season <= 0 {
		cfg.Season = 1
	}
	if cfg.Session.SuspendTTL <= 0 {
		cfg.Session.SuspendTTL = 60 // 服务端详细设计 §2：断线挂起 60s
	}
	if cfg.Session.TownMap == "" {
		cfg.Session.TownMap = "royalia"
	}
	// P3 组队缺省：0.1/人、上限 3（01 号 §3 定稿；表缺键时兜底）
	if cfg.PartyExpBonusPerMember <= 0 {
		cfg.PartyExpBonusPerMember = 0.1
	}
	if cfg.PartyMemberCap <= 0 {
		cfg.PartyMemberCap = 3
	}
	// P5 攻速缺省档（表未写 [atk] 时兜底；0.97k 判定线 800−5.33·AS 的下移版，见 config.toml 注）
	if cfg.Atk.BaseMS <= 0 {
		cfg.Atk.BaseMS = defaultAtkBaseMS
	}
	if cfg.Atk.Coef <= 0 {
		cfg.Atk.Coef = defaultAtkCoef
	}
	if cfg.Atk.MinMS <= 0 {
		cfg.Atk.MinMS = defaultAtkMinMS
	}
	if cfg.Atk.MaxMS <= cfg.Atk.BaseMS {
		cfg.Atk.MaxMS = defaultAtkMaxMS
	}
	if cfg.Atk.ASCap <= 0 {
		cfg.Atk.ASCap = defaultAtkASCap
	}
	// P6 B6 死亡惩罚兜底：比例给 0 会让"死了不掉经验"，等于把惩罚静默关掉——
	// 表里写了就必须用，没写就取 02 号定稿值，而不是取零值。
	if cfg.Death.White <= 0 {
		cfg.Death.White = defaultDeath.White
	}
	if cfg.Death.Red <= 0 {
		cfg.Death.Red = defaultDeath.Red
	}
	if cfg.Death.AfkModeMult <= 0 {
		cfg.Death.AfkModeMult = defaultDeath.AfkModeMult
	}
	if cfg.Death.DisconnectGuardS <= 0 {
		cfg.Death.DisconnectGuardS = defaultDeath.DisconnectGuardS
	}
	// P6 B6 PK 兜底：只兜"数值"，不兜 Enabled——开不开由表说了算（缺省关）。
	if cfg.Pk.LevelWindow <= 0 {
		cfg.Pk.LevelWindow = defaultPk.LevelWindow
	}
	if cfg.Pk.PkValueKill <= 0 {
		cfg.Pk.PkValueKill = defaultPk.PkValueKill
	}
	if cfg.Pk.PkValueHit <= 0 {
		cfg.Pk.PkValueHit = defaultPk.PkValueHit
	}
	if cfg.Pk.RedThreshold <= 0 {
		cfg.Pk.RedThreshold = defaultPk.RedThreshold
	}
	if cfg.Pk.DecayS <= 0 {
		cfg.Pk.DecayS = defaultPk.DecayS
	}
	if cfg.Pk.RedDropChance <= 0 {
		cfg.Pk.RedDropChance = defaultPk.RedDropChance
	}
	if cfg.Pk.PvpHitOption <= 0 {
		cfg.Pk.PvpHitOption = defaultPk.PvpHitOption
	}
	// P5 职业攻速换算缺省：0.97k DEX/N 中间档（剑 15 / 法 20 / 弓 50），表未写按 20
	for i := range classes.Class {
		if classes.Class[i].AgiDiv <= 0 {
			classes.Class[i].AgiDiv = 20
		}
	}
	// P6 B6-2 逐技能节奏（单独成函数：回落/clamp/校验规则可单测，不必造整套表）
	if err := normalizeSkillTiming(&cfg, &classes); err != nil {
		return err
	}
	_ = names
	s.v.Store(snap)
	return nil
}

// normalizeSkillTiming P6 B6-2：技能槽上限 + 每技能 delay/cooldown 的缺省、clamp 与拒表。
// 顺序纪律：**先补全局档再补每技能**，否则 default_cd_ms 没填时回落值就是 0（=全部技能无冷却）；
// 以及 **先校槽位上限再逐条归一**，槽多出来是表写错，不该被"顺手截断"掩盖。
func normalizeSkillTiming(cfg *Config, classes *Classes) error {
	if cfg.SkillSlotCap <= 0 {
		cfg.SkillSlotCap = defaultSkillSlotCap
	}
	if cfg.SkillSlotCap > MaxSkillSlots {
		// world 侧冷却槽是定长数组（MaxSkillSlots），超出去会静默不冷却——宁可起不来。
		return fmt.Errorf("skill_slot_cap %d > MaxSkillSlots %d", cfg.SkillSlotCap, MaxSkillSlots)
	}
	if cfg.Skill.DefaultCdMs <= 0 {
		cfg.Skill.DefaultCdMs = defaultSkillCdMS
	}
	if cfg.Skill.LowTierCdPct < 100 {
		cfg.Skill.LowTierCdPct = defaultLowTierCdPct // 只许放大，不许缩到 1× 以下（掌机比 PC 松是设计意图）
	}
	if cfg.Skill.MaxDelayMs <= 0 {
		cfg.Skill.MaxDelayMs = defaultSkillMaxDelayMS
	}
	for i := range classes.Class {
		c := &classes.Class[i]
		if len(c.Skills) > cfg.SkillSlotCap {
			return fmt.Errorf("class %s has %d skills > skill_slot_cap %d", c.Key, len(c.Skills), cfg.SkillSlotCap)
		}
		for j := range c.Skills {
			sk := &c.Skills[j]
			if sk.CdMs <= 0 {
				sk.CdMs = cfg.Skill.DefaultCdMs
			}
			if sk.DelayMs < 0 {
				sk.DelayMs = 0
			}
			if sk.DelayMs > cfg.Skill.MaxDelayMs {
				sk.DelayMs = cfg.Skill.MaxDelayMs
			}
			// CD 短于公共硬直无意义：硬直结束时正是这一槽最早能再出手的时刻。
			if sk.CdMs < sk.DelayMs {
				sk.CdMs = sk.DelayMs
			}
			// C2-3：新行为字段全部钳进 sane 区间——表写飞了不该把玩家弹射穿墙/永久无敌。
			if sk.MoveTilesExtra < 0 || sk.MoveTilesExtra > 8 {
				return fmt.Errorf("skill %s move_tiles_extra %d 越界(0..8)", sk.Key, sk.MoveTilesExtra)
			}
			if sk.BuffAttackPctExtra < 0 || sk.BuffAttackPctExtra > 300 {
				return fmt.Errorf("skill %s buff_attack_pct_extra %d 越界(0..300)", sk.Key, sk.BuffAttackPctExtra)
			}
			if sk.SlowPctExtra < 0 || sk.SlowPctExtra > 90 {
				return fmt.Errorf("skill %s slow_pct_extra %d 越界(0..90)", sk.Key, sk.SlowPctExtra)
			}
			if sk.InvulnSExtra < 0 || sk.InvulnSExtra > 3 {
				return fmt.Errorf("skill %s invuln_s_extra %v 越界(0..3)", sk.Key, sk.InvulnSExtra)
			}
			if sk.BuffAttackPctExtra > 0 && sk.BuffDurationSExtra <= 0 {
				return fmt.Errorf("skill %s 有攻增益但 buff_duration_s_extra 缺失", sk.Key)
			}
		}
	}
	return nil
}

// validateStructures P5 建筑表校验：
//   - id/key 唯一、map 存在、kind 在客户端已实现集合内、尺寸 1..64、矩形不出图界；
//   - 阻挡矩形不得覆盖任何"功能点"：各图 birth、NPC 站位、传送口本体、传送落点——
//     这类错误会让玩家卡在墙里/找不到 NPC，属部署错误，加载期直接拒表。
func validateStructures(st *Structures, mp *Maps, np *Npcs, pr *Portals) error {
	seenID := map[int]bool{}
	seenKey := map[string]bool{}
	byMap := map[string][]*Structure{}
	for i := range st.Structure {
		s := &st.Structure[i]
		if s.ID <= 0 || s.Key == "" {
			return fmt.Errorf("structure bad id/key %+v", s)
		}
		if seenID[s.ID] || seenKey[s.Key] {
			return fmt.Errorf("duplicate structure %d/%s", s.ID, s.Key)
		}
		seenID[s.ID] = true
		seenKey[s.Key] = true
		m := mapsById(s.Map, mp)
		if m == nil {
			return fmt.Errorf("structure %s on unknown map %q", s.Key, s.Map)
		}
		if !StructureKinds[s.Kind] {
			return fmt.Errorf("structure %s unknown kind %q", s.Key, s.Kind)
		}
		if s.W < 1 || s.W > 64 || s.H < 1 || s.H > 64 {
			return fmt.Errorf("structure %s bad size %dx%d", s.Key, s.W, s.H)
		}
		if s.X < 0 || s.Y < 0 || s.X+s.W > m.W || s.Y+s.H > m.H {
			return fmt.Errorf("structure %s rect (%d,%d,%d,%d) outside %s %dx%d",
				s.Key, s.X, s.Y, s.W, s.H, m.Key, m.W, m.H)
		}
		byMap[s.Map] = append(byMap[s.Map], s)
	}
	blockedAt := func(mapKey string, x, y int) *Structure {
		for _, s := range byMap[mapKey] {
			if s.Block && s.Covers(x, y) {
				return s
			}
		}
		return nil
	}
	check := func(what, mapKey string, x, y int) error {
		if s := blockedAt(mapKey, x, y); s != nil {
			return fmt.Errorf("%s (%s @%d,%d) is inside blocked structure %d/%s", what, mapKey, x, y, s.ID, s.Key)
		}
		return nil
	}
	for i := range mp.Map {
		m := &mp.Map[i]
		if err := check("map birth", m.Key, m.BirthX, m.BirthY); err != nil {
			return err
		}
	}
	for _, n := range np.Npc {
		if err := check("npc "+n.Key, n.Map, n.X, n.Y); err != nil {
			return err
		}
	}
	for _, p := range pr.Portal {
		if err := check("portal "+p.Key, p.Map, p.X, p.Y); err != nil {
			return err
		}
		if err := check("portal landing "+p.Key, p.To, p.ToX, p.ToY); err != nil {
			return err
		}
	}
	return nil
}

func (s *Snapshot) ClassByKey(key string) *Class {
	for i := range s.Classes.Class {
		if s.Classes.Class[i].Key == key {
			return &s.Classes.Class[i]
		}
	}
	return nil
}
func (s *Snapshot) ClassByID(id int) *Class {
	for i := range s.Classes.Class {
		if s.Classes.Class[i].ID == id {
			return &s.Classes.Class[i]
		}
	}
	return nil
}

// Digest 供日志：排序后的表清单。
func (s *Snapshot) TableList() string {
	return strings.Join([]string{"classes", "monsters", "items", "maps", "spawns", "drops", "enhance", "npcs", "shops", "portals", "jobs", "structures", "terrain", "config"}, ",")
}

func (s *Snapshot) MonsterByKey(key string) *Monster {
	for i := range s.Monsters.Monster {
		if s.Monsters.Monster[i].Key == key {
			return &s.Monsters.Monster[i]
		}
	}
	return nil
}

func (s *Snapshot) ItemByID(id int) *Item {
	for i := range s.Items.Item {
		if s.Items.Item[i].ID == id {
			return &s.Items.Item[i]
		}
	}
	return nil
}

func (s *Snapshot) ItemByKey(key string) *Item {
	for i := range s.Items.Item {
		if s.Items.Item[i].Key == key {
			return &s.Items.Item[i]
		}
	}
	return nil
}

func (s *Snapshot) MapByKey(key string) *Map {
	for i := range s.Maps.Map {
		if s.Maps.Map[i].Key == key {
			return &s.Maps.Map[i]
		}
	}
	return nil
}

func (s *Snapshot) SpawnsFor(mapKey string) []Spawn {
	var out []Spawn
	for _, sp := range s.Spawns.Spawn {
		if sp.Map == mapKey {
			out = append(out, sp)
		}
	}
	return out
}

// ---------- P1 查询 ----------

func findItemByKey(in *Items, key string) *Item {
	for i := range in.Item {
		if in.Item[i].Key == key {
			return &in.Item[i]
		}
	}
	return nil
}

// gemItemID 强化/掉落表宝石名 → items.id（gem_x 前缀回退，enhance.toml 用短名 bless/soul/life）。
func gemItemID(in *Items, gem string) int {
	if it := findItemByKey(in, gem); it != nil {
		return it.ID
	}
	if it := findItemByKey(in, "gem_"+gem); it != nil {
		return it.ID
	}
	return 0
}

func (s *Snapshot) NpcsFor(mapKey string) []Npc {
	var out []Npc
	for _, n := range s.Npcs.Npc {
		if n.Map == mapKey {
			out = append(out, n)
		}
	}
	return out
}

func (s *Snapshot) NpcByKey(key string) *Npc {
	for i := range s.Npcs.Npc {
		if s.Npcs.Npc[i].Key == key {
			return &s.Npcs.Npc[i]
		}
	}
	return nil
}

// ShopEntry 货架行（item id + 买价）。
type ShopEntry struct {
	ItemID uint16
	Price  uint32
}

// ShopEntriesFor NPC 货架（书商按职业过滤由调用方做 cls 校验）。
func (s *Snapshot) ShopEntriesFor(npcKey string) []ShopEntry {
	for _, sh := range s.Shops.Shop {
		if sh.Npc != npcKey {
			continue
		}
		var out []ShopEntry
		for _, key := range sh.Items {
			if it := findItemByKey(s.Items, key); it != nil {
				out = append(out, ShopEntry{ItemID: uint16(it.ID), Price: uint32(it.Price)})
			}
		}
		return out
	}
	return nil
}

// ShopPriceOf 商品在任一货架的买价（服务端裁决 shop_buy 合法性）。
func (s *Snapshot) ShopPriceOf(itemID int) (uint32, bool) {
	for _, sh := range s.Shops.Shop {
		for _, key := range sh.Items {
			if it := findItemByKey(s.Items, key); it != nil && it.ID == itemID {
				return uint32(it.Price), true
			}
		}
	}
	return 0, false
}

// EnhanceRowFor 下一强化等级（1..15）对应行；+1~+9=bless_direct，+10~+15=chaos_mix。
func (s *Snapshot) EnhanceRowFor(level int) *EnhanceRow {
	mode := "bless_direct"
	if level >= 10 {
		mode = "chaos_mix"
	}
	for i := range s.Enhance.Enhance {
		r := &s.Enhance.Enhance[i]
		if r.Mode == mode && r.Level == level {
			return r
		}
	}
	return nil
}

// EquipPoolDrop 主装备池：穿戴件（slot 1..6）且需求等级 ≤ mobLv（下限 max(1, mobLv-30)）。
func (s *Snapshot) EquipPoolDrop(mobLv int) []*Item {
	lo := mobLv - 30
	if lo < 1 {
		lo = 1
	}
	var out []*Item
	for i := range s.Items.Item {
		it := &s.Items.Item[i]
		if it.Slot >= 1 && it.Slot <= 6 && it.Level >= lo && it.Level <= mobLv {
			out = append(out, it)
		}
	}
	if len(out) == 0 { // 低级怪兜底掉 T1
		for i := range s.Items.Item {
			it := &s.Items.Item[i]
			if it.Slot >= 1 && it.Slot <= 6 && it.Level <= 5 {
				out = append(out, it)
			}
		}
	}
	return out
}

// BooksForClass 职业可读书（含通用 cls=0 预留）。
func (s *Snapshot) BooksForClass(cls int) []*Item {
	var out []*Item
	for i := range s.Items.Item {
		it := &s.Items.Item[i]
		if it.Skill > 0 && (it.Cls == 0 || it.Cls == cls) {
			out = append(out, it)
		}
	}
	return out
}

// ---------- P2 查询 ----------

func mapsById(key string, m *Maps) *Map {
	for i := range m.Map {
		if m.Map[i].Key == key {
			return &m.Map[i]
		}
	}
	return nil
}

// PortalsFor 本图传送口布点（seedPortals 用）。
func (s *Snapshot) PortalsFor(mapKey string) []Portal {
	var out []Portal
	for _, p := range s.Portals.Portal {
		if p.Map == mapKey {
			out = append(out, p)
		}
	}
	return out
}

// StructuresFor 本图建筑/障碍矩形（栅格化与 map_struct 下发用；保持表内顺序，三端确定性一致）。
func (s *Snapshot) StructuresFor(mapKey string) []Structure {
	var out []Structure
	for _, st := range s.Structures.Structure {
		if st.Map == mapKey {
			out = append(out, st)
		}
	}
	return out
}

// JobForStage 转职试炼行（stage=目标阶段；nil=已达最高段）。
func (s *Snapshot) JobForStage(stage int) *Job {
	for i := range s.Jobs.Job {
		if s.Jobs.Job[i].Stage == stage {
			return &s.Jobs.Job[i]
		}
	}
	return nil
}

var _ = sort.Ints // 预留：分片加载时排序用

// ---------- C2-2 任务链 ----------

// validateMobSkills C2-4 载入期不变式：kind 只许六行为、monster/minion 必须真存在、
// 各行为的关键参数有界、phases 的血线必须**递降**（表序=触发序，乱序会让二阶段永远不来）。
func validateMobSkills(ms *MobSkills, mons *Monsters) error {
	byKey := map[string]bool{}
	for _, mo := range mons.Monster {
		byKey[mo.Key] = true
	}
	lastPhase := map[string]int{}
	for i, sk := range ms.Skill {
		if sk.Monster == "" || !byKey[sk.Monster] {
			return fmt.Errorf("mob_skills[%d] unknown monster %q", i, sk.Monster)
		}
		if sk.Mult < 0 {
			return fmt.Errorf("mob_skills[%d] %s negative mult", i, sk.Monster)
		}
		switch sk.Kind {
		case "charge":
			if sk.CdS <= 0 || sk.Tiles < 1 || sk.Tiles > 6 {
				return fmt.Errorf("mob_skills[%d] %s charge 需 cd_s>0 且 tiles 1..6", i, sk.Monster)
			}
		case "poison":
			if sk.CdS <= 0 || sk.Dps <= 0 || sk.DurS <= 0 || sk.DurS > 30 {
				return fmt.Errorf("mob_skills[%d] %s poison 需 cd_s>0 dps>0 dur_s 1..30", i, sk.Monster)
			}
		case "summon":
			if sk.CdS <= 0 || sk.Count < 1 || sk.Count > 4 || !byKey[sk.Minion] {
				return fmt.Errorf("mob_skills[%d] %s summon 需 cd_s>0 count 1..4 且 minion 存在", i, sk.Monster)
			}
		case "ring":
			if sk.CdS <= 0 || sk.Radius < 1 || sk.Radius > 12 || sk.Pct < 0 || sk.Pct > 95 {
				return fmt.Errorf("mob_skills[%d] %s ring 需 cd_s>0 radius 1..12 pct 0..95", i, sk.Monster)
			}
		case "root":
			if sk.CdS <= 0 || sk.Pct < 1 || sk.Pct > 95 || sk.DurS <= 0 || sk.DurS > 10 {
				return fmt.Errorf("mob_skills[%d] %s root 需 cd_s>0 pct 1..95 dur_s 1..10", i, sk.Monster)
			}
		case "phases":
			if sk.AtHpPct < 1 || sk.AtHpPct > 99 || (sk.DmgMult <= 0 && sk.SpeedMult <= 0) {
				return fmt.Errorf("mob_skills[%d] %s phases 需 at_hp_pct 1..99 且至少一个倍率", i, sk.Monster)
			}
			if prev, ok := lastPhase[sk.Monster]; ok && sk.AtHpPct >= prev {
				return fmt.Errorf("mob_skills[%d] %s phases 血线必须递降（%d ≥ %d）", i, sk.Monster, sk.AtHpPct, prev)
			}
			lastPhase[sk.Monster] = sk.AtHpPct
		default:
			return fmt.Errorf("mob_skills[%d] %s bad kind %q（charge/poison/summon/ring/root/phases）", i, sk.Monster, sk.Kind)
		}
	}
	return nil
}

// validateMapSeasons C2-5 赛季开关表的载入期不变式（"首发不做"必须锁得明白，不许看起来像 bug）：
//  1. open_season 缺省回填 1（表里没写＝首发图）；
//  2. 逐格地形模式（terrain/ 目录存在＝len(TerrainBy)>0）下，当前赛季可开（open_season<=Season）
//     的图**必须有逐格 terrain**——否则会开成全可走空图（无怪无阻无摆位锚），玩家进去以为游戏坏了；
//     要么补 terrain，要么把 open_season 推后锁上。注：无 terrain/ 目录（P5 前数据目录）＝可走性
//     回退矩形栅格（LinkTerrain 早返回 nil），是合法模式，此条不触发（见 terrain_test.go）；
//  3. 赛季锁定（open_season>Season）的图**不许被任何传送口指向**——不留"能敲的锁门"；
//     锁定图只有一种进法：传送口根本不存在 + GM goto 被 performJump 以"赛季 X 开放"挡回。
func validateMapSeasons(snap *Snapshot, mp *Maps, pr *Portals, cfg *Config) error {
	season := cfg.Season
	if season <= 0 {
		season = 1
	}
	// perMapTerrain：terrain/ 目录存在且落了至少一张逐格表＝逐格模式（缺表可开图＝空图 bug）；
	// 空＝P5 前矩形回退模式（LinkTerrain 已早返回），可走性由阻挡矩形给出，不该逼逐格表。
	perMapTerrain := len(snap.TerrainBy) > 0
	seasonOf := map[string]int{}
	for i := range mp.Map {
		m := &mp.Map[i]
		if m.OpenSeason <= 0 {
			m.OpenSeason = 1 // 缺省回填：表里没写＝首发图
		}
		seasonOf[m.Key] = m.OpenSeason
		if perMapTerrain && m.OpenSeason <= season && snap.TerrainBy[m.Key] == nil {
			return fmt.Errorf("maps.toml: 图 %s open_season=%d 当前赛季 %d 可开，却没有 terrain/ 文件——会开成全可走空图（看起来像 bug）；要么补 terrain，要么把 open_season 推到 %d+ 锁上", m.Key, m.OpenSeason, season, season+1)
		}
	}
	for _, p := range pr.Portal {
		if s, ok := seasonOf[p.To]; ok && s > season {
			return fmt.Errorf("portals.toml: 传送口 %s（%s→%s）指向赛季锁定图（open_season=%d > 当前赛季 %d）——锁定图不该留传送口", p.Key, p.Map, p.To, s, season)
		}
	}
	return nil
}

// validateQuests 任务最小框架的载入期不变式：
//  1. id 从 1 连续递增（链序即 id 序，断号=链断，重号=双链）；key 不复用；
//  2. type 在三型枚举内；need≥1；奖励非负；name/text/done_text 非空（客户端 tracker 直接显示）；
//  3. reach/kill 的 map 真存在且**非安全区**（安全区 reach 新号进场秒过，kill 则永远打不到怪）；
//  4. offer 的 npc 与 item 真存在（表里写错 key = 玩家永远交不了，比没这条任务更糟）。
func validateQuests(qs *Quests, mp *Maps, np *Npcs, it *Items) error {
	if len(qs.Quest) == 0 {
		return fmt.Errorf("quests.toml: 空任务链（C2-2 起至少一条）")
	}
	mapSafe := map[string]bool{}
	mapExists := map[string]bool{}
	for _, m := range mp.Map {
		mapExists[m.Key] = true
		mapSafe[m.Key] = m.Safe
	}
	npcExists := map[string]bool{}
	for _, n := range np.Npc {
		npcExists[n.Key] = true
	}
	itemExists := map[string]bool{}
	for _, i := range it.Item {
		itemExists[i.Key] = true
	}
	seenKey := map[string]bool{}
	for idx, q := range qs.Quest {
		if q.ID != idx+1 {
			return fmt.Errorf("quests.toml: 第 %d 行 id=%d，链必须从 1 连续递增", idx+1, q.ID)
		}
		if seenKey[q.Key] {
			return fmt.Errorf("quests.toml: duplicate quest key %s", q.Key)
		}
		seenKey[q.Key] = true
		if !QuestTypes[q.Type] {
			return fmt.Errorf("quests.toml: quest %s type %q not in reach/kill/offer", q.Key, q.Type)
		}
		if q.Need < 1 {
			return fmt.Errorf("quests.toml: quest %s need=%d 必须 ≥1", q.Key, q.Need)
		}
		if q.Name == "" || q.Text == "" || q.DoneText == "" {
			return fmt.Errorf("quests.toml: quest %s 文案三件（name/text/done_text）不许空", q.Key)
		}
		if q.RewardExp < 0 || q.RewardGold < 0 {
			return fmt.Errorf("quests.toml: quest %s 奖励为负", q.Key)
		}
		switch q.Type {
		case "reach", "kill":
			if !mapExists[q.Map] {
				return fmt.Errorf("quests.toml: quest %s 引用不存在的图 %q", q.Key, q.Map)
			}
			if mapSafe[q.Map] {
				return fmt.Errorf("quests.toml: quest %s 目标图 %s 是安全区（reach 秒过/kill 无怪）", q.Key, q.Map)
			}
		case "offer":
			if !npcExists[q.Npc] {
				return fmt.Errorf("quests.toml: quest %s 引用不存在的 npc %q", q.Key, q.Npc)
			}
			if !itemExists[q.Item] {
				return fmt.Errorf("quests.toml: quest %s 引用不存在的物品 %q", q.Key, q.Item)
			}
		}
	}
	return nil
}

// QuestByID 链上第 id 条（0 或越界 = nil；调用方把 nil 当"链毕/未接"）。
func (s *Snapshot) QuestByID(id int) *Quest {
	if s.Quests == nil || id < 1 || id > len(s.Quests.Quest) {
		return nil
	}
	return &s.Quests.Quest[id-1]
}

// QuestCount 链长（客户端"链毕"判定 = 当前 id > 链长）。
func (s *Snapshot) QuestCount() int {
	if s.Quests == nil {
		return 0
	}
	return len(s.Quests.Quest)
}
