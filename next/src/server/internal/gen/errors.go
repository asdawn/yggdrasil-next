package gen

// 错误码目录（error 帧 code 字段，服务端详细设计 §4/§9）。
// 这里是**编号**的唯一说明表；文案在客户端 godot/ui_data.gd::ERRORS
// （由 tools/godot/uidata2gd.mjs 转写），TestClientErrorTableMatchesCatalog 对账，
// 新增码忘了配文案 = 测试红。
const (
	ErrProtoVer        uint16 = 1  // hello.proto_ver 与服务端不符
	ErrProto           uint16 = 2  // 协议层：帧畸形 / 状态机不符（dispatch 返回 error）
	ErrBadClass        uint16 = 3  // char_enter 职业 id 非法
	ErrEnterDenied     uint16 = 4  // 进场被 world 拒绝（存档/容量/职业不符）
	ErrBadSkillSlot    uint16 = 5  // 技能槽越界
	ErrNotEnoughMP     uint16 = 6  // MP 不足
	ErrGMDisabled      uint16 = 7  // 服务端未开 -allow-gm，或开了但不在 -gm-accounts 白名单
	ErrAuthFailed      uint16 = 8  // P6：认证失败（凭证不符 / 角色名与已登录账号不绑定）→ 断连
	ErrAuthNeeded      uint16 = 9  // P6 B1：账号模式下未 login/register 就发 char_enter
	ErrNameTaken       uint16 = 10 // P6 B1：注册昵称已被占用（账号名全局唯一）
	ErrItemUnknown     uint16 = 11 // 未知物品 key（GM give）
	ErrItemReq         uint16 = 12 // 职业/等级/属性需求不满足
	ErrBagFull         uint16 = 13 // 背包无空格
	ErrBagSlotEmpty    uint16 = 14 // 指定格子为空
	ErrNotEnoughGold   uint16 = 15 // 金币不足
	ErrShopUnknown     uint16 = 16 // 非当前货架商品
	ErrDropProtected   uint16 = 17 // 掉落首拾保护
	ErrSeasonLocked    uint16 = 18 // 内容被赛季闸门锁住（强化档位 / 翅膀代数）
	ErrNeedMaterial    uint16 = 19 // 强化材料不足
	ErrAlreadyLearned  uint16 = 20 // 技能已学会
	ErrSkillNotLearned uint16 = 21 // 施放未学习的技能槽
	ErrJobGate         uint16 = 22 // 转职条件不足
	ErrJumpDenied      uint16 = 23 // 不可传送（口缺失/距离/等级/目标图未开）
	ErrPartyGate       uint16 = 24 // 组队闸门（不在队/已满/目标非法/重复操作）
	ErrChatFast        uint16 = 25 // 聊天冷却（500ms）
	ErrLuaReload       uint16 = 26 // GM reloadlua 失败（坏表，服务端保旧表）
	ErrAccountUnknown  uint16 = 27 // P6 B1：login 的昵称没有账号（客户端可转去 register）
	ErrBadPassword     uint16 = 28 // P6 B1：口令错误（不轮换 token、不断连，留给客户端重试；爆破由 B2 限流兜）
	ErrBadName         uint16 = 29 // P6 B1：昵称不合法（长度/字符集）
	ErrGMParam         uint16 = 30 // P6 B1：GM 参数越界（gold/level/give/drop 上限校验）
	ErrBusy            uint16 = 31 // P6 B2：连接数或每图人数达上限（-max-conns / -map-cap），稍后再试
	ErrRateLimited     uint16 = 32 // P6 B2：入站帧超令牌桶，窗口内累计超限 → 先丢后断
	ErrUpdateNeeded    uint16 = 33 // P6 B5：数值表/资源版本不符（hello 闸门），伴随 0x8005 redirect_update
	ErrPvpDenied       uint16 = 34 // P6 B6：PK 裁决拒绝（安全区/图未开放/等级窗不符/服务端关闭），附带原因文案
	ErrSkillCool       uint16 = 35 // P6 B6-2：该技能槽还在冷却（文案带剩余秒；HUD 遮罩应已提前挡键，出现即说明客户端漏帧）
	ErrNothingToRepair uint16 = 36 // P6 B6-3：修理请求里没有一件真的掉了耐久（面板过期/重复点击的常见结果）
	ErrUseDenied       uint16 = 37 // P6 B6-4：使用被拒（血蓝已满没有可回的量 / 该件当前用不了）
	ErrUseCool         uint16 = 38 // P6 B6-4：消耗品公共冷却未过（文案带剩余毫秒；HUD 应已提前挡键）
	ErrBuffFull        uint16 = 39 // P6 B6-4：增益位已满（[buff].max_slots），先等一条到期或补同类
	ErrMixKeyBad       uint16 = 40 // P6 B6-5：mix_op 指定的关键格不合配方（空格/不是那条材料要的装备/强化等级不够）
	ErrMixGenBad       uint16 = 41 // P6 B6-5：目标代数在 [[wing]] 表里不存在（两端表不一致才会出现，不是玩家错误）
	ErrCloseConfirm    uint16 = 42 // P6 C0-5：注销的打字确认串与账号名不符（防误触删数据，不是给外人猜的暗号）
	ErrInviteBad       uint16 = 43 // P6 C4：内测邀请码缺失或不对（白名单闸门，判据"非白名单连不上且有明确文案"）
	ErrBanned          uint16 = 44 // P6 C4：账号被封禁（GM ban；重登进不来且有明确文案，在线则先吃 kick reason=3）
)

// ErrorCatalog 编号 → 服务端语义（对账用，不进文案链路）。
var ErrorCatalog = map[uint16]string{
	ErrProtoVer: "proto_ver mismatch", ErrProto: "protocol", ErrBadClass: "bad class id",
	ErrEnterDenied: "enter denied", ErrBadSkillSlot: "bad skill slot", ErrNotEnoughMP: "not enough MP",
	ErrGMDisabled: "gm disabled", ErrAuthFailed: "auth failed",
	ErrAuthNeeded: "login required", ErrNameTaken: "name taken",
	ErrItemUnknown: "unknown item", ErrItemReq: "item requirement", ErrBagFull: "bag full",
	ErrBagSlotEmpty: "empty slot", ErrNotEnoughGold: "not enough gold", ErrShopUnknown: "not in shop",
	ErrDropProtected: "drop protected", ErrSeasonLocked: "season locked", ErrNeedMaterial: "need material",
	ErrAlreadyLearned: "already learned", ErrSkillNotLearned: "skill not learned",
	ErrJobGate: "job gate", ErrJumpDenied: "jump denied", ErrPartyGate: "party gate",
	ErrChatFast: "chat too fast", ErrLuaReload: "lua reload failed",
	ErrAccountUnknown: "no such account", ErrBadPassword: "wrong password",
	ErrBadName: "invalid name", ErrGMParam: "gm argument out of range",
	ErrBusy: "server busy (conn/map capacity)", ErrRateLimited: "rate limited, disconnected",
	ErrUpdateNeeded:    "client too old (dataspec digest / asset ver mismatch)",
	ErrPvpDenied:       "pvp denied (safe zone / map not open / level window)",
	ErrSkillCool:       "skill cooling (per-slot cd_ms / cast delay_ms)",
	ErrNothingToRepair: "nothing to repair (item undamaged)",
	ErrUseDenied:       "use denied (nothing to restore / not usable here)",
	ErrUseCool:         "consumable shared cooldown not elapsed",
	ErrBuffFull:        "buff slots full (wait for one to expire)",
	ErrMixKeyBad:       "mix key item does not match the recipe (empty slot / wrong gear / plus too low)",
	ErrMixGenBad:       "no such wing generation in dataspec (client and server tables diverged)",
	ErrCloseConfirm:    "close_account confirmation word does not match the account name",
	ErrInviteBad:       "invite code missing or invalid (closed-beta whitelist)",
	ErrBanned:          "account banned (GM ban; kick reason=3 if online)",
}
