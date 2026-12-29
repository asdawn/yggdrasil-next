-- scripts/combat.lua — P3 战斗结算公式表（gopher-lua 热载；服务端详细设计 §，数值 15 §1.1 / 01 §2）
-- 契约：三个必需全局纯函数 + P5 可选 atk_delay；随机数 r∈[0,1) 由 Go 侧注入（RNG 归服务端 tick，Lua 只做算术）。
-- 改本表即改战斗手感；GM `reloadlua` 或重启生效，加载失败自动回退 Go 内置式。
-- 口径与 combat.go 内置式一致（迁移期对拍用），数值文档定稿后以本表为准。

-- roll_hit：命中判定（设定 15 §1.1 结构，SR vs block）。
--   sr=攻方命中 rating，block=守方格挡 rating，r=随机数。返回 true=命中。
function roll_hit(sr, block, r)
  if sr <= 0 then sr = 1 end
  if sr < block then
    return (r * 100) < 5          -- 全 miss 分支保底 5%
  end
  return (r * sr) >= block
end

-- roll_damage：伤害式（数值 01 §2 定稿：面板×技能倍率 − 目标防御×0.5，下限 1）。
--   lo/hi=攻击区间，mult=技能倍率，def=目标防御，r=随机数。返回伤害整数。
function roll_damage(lo, hi, mult, def, r)
  local roll = lo
  if hi > lo then
    roll = lo + math.floor(r * (hi - lo + 1))
  end
  local d = roll * mult - def * 0.5
  if d < 1 then d = 1 end
  return math.floor(d)
end

-- crit_roll：必杀判定（4% + 敏/200%，×2 在 Go 侧施加）。agi=敏捷，r=随机数。
function crit_roll(agi, r)
  return (r * 10000) < (400 + agi * 50)
end

-- atk_delay：P5 平A 出手间隔（返回 ms）。契约=char.go attackRate 的 Go 内置式，
--   base=职业基准 AS（classes.toml base_as），agi=有效敏捷（含装备 bonus），
--   spd=装备攻速合计（武器 spd + 手套 bonus_spd），season=赛季闸门，agi_div=职业敏捷档。
--   口径：设定/03 §6（剑 敏/15、法 敏/20、弓 敏/50）+ 设定/15 §1.4（间隔 = 基准 − 5.33·AS）。
--   首发档基准 520ms、下限 180ms、上限 900ms、AS 封顶 80（dataspec/config.toml [atk]，
--   Go 侧缺省同值；本表返回的 ms 仍受 Go 的 tick 换算与 ≥1 tick 保护）。
--   改本函数即改全局出手手感；返回 nil/非数 = 回退 Go 式。
local ATK_BASE_MS  = 520
local ATK_COEF     = 5.33
local ATK_MIN_MS   = 180
local ATK_MAX_MS   = 900
local ATK_AS_CAP   = 80

function atk_delay(base, agi, spd, season, agi_div)
  if agi_div == nil or agi_div < 1 then agi_div = 20 end
  local as = base + math.floor(agi / agi_div) + spd
  if as > ATK_AS_CAP then as = ATK_AS_CAP end
  if as < 0 then as = 0 end
  local ms = ATK_BASE_MS - ATK_COEF * as
  if ms < ATK_MIN_MS then ms = ATK_MIN_MS end
  if ms > ATK_MAX_MS then ms = ATK_MAX_MS end
  return math.floor(ms + 0.5)
end
