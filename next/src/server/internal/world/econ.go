// econ.go — P6 B3：金币变动的唯一入口 + 流水。
//
// 为什么要收口：内测最怕的工单是"我金币少了 N"，而金币在 6 处被改（打怪/商店买卖/
// 强化费/转职费/GM）。散着写就只能靠猜。现在所有增减都过 addGold，顺手落一条 JSONL，
// 对账口径变成"按 who 把 delta 累加 == 当前 gold - 初始 gold"。
// 纪律：新增改金币的代码必须走这里；直接 `ch.Gold +=` 视为 bug。
package world

// addGold 变更金币并记流水。reason=用途（kill/shop_buy/shop_sell/enhance/job_fee/gm…），
// ref=可追溯对象（怪物名、物品 id、GM 参数），可为空。
// 返回变更后的余额，便于调用方直接下发面板。
func (m *Map) addGold(e *Entity, delta int64, reason, ref string) int64 {
	if e == nil || e.char == nil || delta == 0 {
		if e != nil && e.char != nil {
			return e.char.Gold
		}
		return 0
	}
	before := e.char.Gold
	e.char.Gold += delta
	if e.char.Gold < 0 {
		e.char.Gold = 0 // 兜底：扣费路径都先校验过余额，真到负数说明有 bug，宁可少扣也别记负账
	}
	m.au.Ev("gold", e.char.Name, map[string]any{
		"delta":  delta,
		"before": before,
		"after":  e.char.Gold,
		"reason": reason,
		"ref":    ref,
		"map":    m.Key,
		"level":  e.char.Level,
		"rev":    e.char.Rev,
	})
	e.char.Dirty = true
	return e.char.Gold
}

// setGold GM 直接设值（绝对量）：记 before/after 与差值，别伪装成一次普通增减。
func (m *Map) setGold(e *Entity, n int64, reason, ref string) int64 {
	if e == nil || e.char == nil {
		return 0
	}
	if n < 0 {
		n = 0
	}
	before := e.char.Gold
	if before == n {
		return n
	}
	e.char.Gold = n
	m.au.Ev("gold", e.char.Name, map[string]any{
		"delta":  n - before,
		"before": before,
		"after":  n,
		"reason": reason,
		"ref":    ref,
		"map":    m.Key,
		"level":  e.char.Level,
		"set":    true, // 绝对设定（GM），对账时要排除"增量"语义
		"rev":    e.char.Rev,
	})
	e.char.Dirty = true
	return n
}
