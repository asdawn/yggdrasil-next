// lua.go — P3 公式层迁移 gopher-lua（零 CGO）：combat 结算走 Lua 脚本表，热载生效。
// 契约：脚本定义全局纯函数 roll_hit / roll_damage / crit_roll（必需）+ atk_delay（P5 可选）；
//
//	随机数 r∈[0,1) 由 Go 侧
//	注入（RNG 归服务端 tick，Lua 只做算术，保证热载无状态、可复现）。
//	加载失败或调用报错 → 回退 Go 内置式（combat.go），不影响在线玩家。
package world

import (
	"math"
	"sync"

	"github.com/yuin/gopher-lua"
)

// luaCombat 一份只读 Lua 状态。多图 tick goroutine 共享同一实例 → 调用必须加锁
// （LState 非并发安全）；纯算术调用极快，锁竞争可忽略。热载换新实例，旧实例不 Close
// （在途调用持有引用，跑完自然 GC）。
type luaCombat struct {
	mu       sync.Mutex
	L        *lua.LState
	rollHit  *lua.LFunction
	rollDmg  *lua.LFunction
	critRoll *lua.LFunction
	atkDelay *lua.LFunction // P5 可选钩子：缺省（脚本未定义）= 用 combat.go/char.go 的 Go 式
}

// loadLuaCombat 编译脚本并抽取三个必需结算函数（缺任一即视为无效，返回 error 调用方回退）；
// P5 的 atk_delay 为可选钩子（未定义=用 Go 内置攻速式）。
func loadLuaCombat(path string) (*luaCombat, error) {
	L := lua.NewState()
	if err := L.DoFile(path); err != nil {
		L.Close()
		return nil, err
	}
	lc := &luaCombat{L: L}
	for name, dst := range map[string]**lua.LFunction{
		"roll_hit": &lc.rollHit, "roll_damage": &lc.rollDmg, "crit_roll": &lc.critRoll,
	} {
		f, ok := L.GetGlobal(name).(*lua.LFunction)
		if !ok {
			L.Close()
			return nil, &luaErr{"missing global function " + name}
		}
		*dst = f
	}
	// P5 可选钩子：atk_delay 未定义不算无效脚本（Go 内置式兜底）
	if f, ok := L.GetGlobal("atk_delay").(*lua.LFunction); ok {
		lc.atkDelay = f
	}
	return lc, nil
}

// luaOf 取当前公式表；m/mgr 未就绪（竖切/单测路径）返回 nil = 走 Go 内置式。
func luaOf(m *Map) *luaCombat {
	if m == nil || m.mgr == nil {
		return nil
	}
	return m.mgr.Lua()
}

type luaErr struct{ s string }

func (e *luaErr) Error() string { return "lua: " + e.s }

// call1 调一个返回单值的 Lua 函数（数值/布尔），pcall 失败返回 ok=false。加锁串行化。
func (lc *luaCombat) call1(fn *lua.LFunction, args ...lua.LValue) (lua.LValue, bool) {
	lc.mu.Lock()
	defer lc.mu.Unlock()
	if err := lc.L.CallByParam(lua.P{Fn: fn, NRet: 1, Protect: true}, args...); err != nil {
		return lua.LNil, false
	}
	ret := lc.L.Get(-1)
	lc.L.Pop(1)
	return ret, true
}

// rollHitLua 命中判定；ok=false 表示 Lua 调用失败（调用方回退 Go 式）。
func (lc *luaCombat) rollHitLua(sr, block int, r float64) (bool, bool) {
	v, ok := lc.call1(lc.rollHit, lua.LNumber(sr), lua.LNumber(block), lua.LNumber(r))
	if !ok {
		return false, false
	}
	return truthy(v), true
}

// rollDamageLua 伤害式；ok=false 回退。
func (lc *luaCombat) rollDamageLua(lo, hi int, mult float64, def int, r float64) (int, bool) {
	v, ok := lc.call1(lc.rollDmg, lua.LNumber(lo), lua.LNumber(hi), lua.LNumber(mult), lua.LNumber(def), lua.LNumber(r))
	if !ok {
		return 0, false
	}
	n, isNum := v.(lua.LNumber)
	if !isNum {
		return 0, false
	}
	d := int(n)
	if d < 1 {
		d = 1
	}
	return d, true
}

// critRollLua 必杀判定；ok=false 回退。
func (lc *luaCombat) critRollLua(agi int, r float64) (bool, bool) {
	v, ok := lc.call1(lc.critRoll, lua.LNumber(agi), lua.LNumber(r))
	if !ok {
		return false, false
	}
	return truthy(v), true
}

// atkDelayLua P5：出手间隔 ms（base=职业基准 AS，agi=有效敏捷，spd=装备攻速合计，
// season=赛季闸门，agiDiv=职业敏捷换算档）。ok=false = 未挂钩子或调用失败 → 调用方用 Go 式。
func (lc *luaCombat) atkDelayLua(base, agi, spd, season, agiDiv int) (int, bool) {
	if lc == nil || lc.atkDelay == nil {
		return 0, false
	}
	v, ok := lc.call1(lc.atkDelay, lua.LNumber(base), lua.LNumber(agi), lua.LNumber(spd),
		lua.LNumber(season), lua.LNumber(agiDiv))
	if !ok {
		return 0, false
	}
	n, isNum := v.(lua.LNumber)
	if !isNum {
		return 0, false
	}
	return int(math.Round(float64(n))), true
}

func truthy(v lua.LValue) bool {
	if b, ok := v.(lua.LBool); ok {
		return bool(b)
	}
	if n, ok := v.(lua.LNumber); ok {
		return float64(n) >= 1
	}
	return v != lua.LNil && v != lua.LFalse
}
