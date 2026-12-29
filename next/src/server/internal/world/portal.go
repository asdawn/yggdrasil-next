// portal.go — P2 传送口（kind=5，portals.toml）与跳图迁移。
// 纪律：跳图在旧图 actor 内 detach（先落盘目标归属），进图 cmd 异步投给新图 actor
//
//	（不阻塞等待 reply，杜绝双 actor 互等死锁）；EID 在新图命名空间重分配，
//	玩家端靠 enter_scene+entity_self 全量重建，他端只见旧 EID 的 entity_del。
package world

import (
	"strconv"
	"time"

	"reliquia/server/internal/gen"
)

// seedPortals 建图布点（同 seedNPCs：先于 run()）。
func (m *Map) seedPortals() {
	snap := m.spec.Get()
	ps := snap.PortalsFor(m.Key)
	for i := range ps {
		p := &ps[i]
		m.mu.Lock()
		eid := m.allocEID(KindPortal)
		m.mu.Unlock()
		e := &Entity{
			EID: eid, Kind: KindPortal, Name: "⇄ " + p.Name, Model: 3105,
			X: clampTile(float64(p.X), m.W), Y: clampTile(float64(p.Y), m.H),
			Dir: 8, portal: p, HP: 1, MaxHP: 1,
		}
		m.mu.Lock()
		m.entities[eid] = e
		m.order = append(m.order, eid)
		m.mu.Unlock()
	}
	if len(ps) > 0 && m.log != nil {
		m.log.Printf("map %s seeded %d portals", m.Key, len(ps))
	}
}

func (m *Map) mgrMapByKey(key string) *Map {
	if m.mgr == nil {
		return nil
	}
	return m.mgr.Map(key)
}

// jumpDeniedErr C2-5：目标图没开时的错误码与文案，GM goto 与 performJump 共用（口径一致）。
// 赛季锁定图（maps.toml 声明了但 open_season>当前赛季＝首发不做）给"赛季 X 才开"的明确文案
// （对齐 wing.go），而不是笼统"未开放"让人以为是 bug；其余未开图给通用文案（gmStyle 保留 GM 旧口径）。
func (m *Map) jumpDeniedErr(destKey string, gmStyle bool) (uint16, string) {
	snap := m.spec.Get()
	if mp := snap.MapByKey(destKey); mp != nil && mp.OpenSeason > snap.Config.Season {
		return ErrSeasonLocked, mp.Name + " 要到赛季 " + itoa(mp.OpenSeason) + " 才开（当前 " + itoa(snap.Config.Season) + "）"
	}
	if gmStyle {
		return ErrJumpDenied, "map not open: " + destKey
	}
	return ErrJumpDenied, "目标图未开放"
}

// onJumpReq map_jump：目标为 kind=5 实体、距离 ≤3.5 格、等级达 portal.level。
func (m *Map) onJumpReq(c cmd) {
	e := m.findPlayer(c)
	if e == nil {
		return
	}
	m.mu.RLock()
	po := m.entities[c.target]
	m.mu.RUnlock()
	if po == nil || po.Kind != KindPortal || po.portal == nil {
		bagErr(e, ErrJumpDenied, "无此传送口")
		return
	}
	if dist(e, po) > 3.5 {
		bagErr(e, ErrJumpDenied, "距离过远")
		return
	}
	if po.portal.Level > 0 && e.Level < po.portal.Level {
		bagErr(e, ErrJumpDenied, "需 "+strconv.Itoa(po.portal.Level)+" 级可行 "+po.portal.Name)
		return
	}
	m.performJump(e, po.portal.To, float64(po.portal.ToX), float64(po.portal.ToY), po.portal.Name)
}

// performJump 跨图迁移（portal/回城卷轴/GM goto 共用）。gate=false 跳自身图=直接失败。
//
// P6 B2 有界交接：detach 之后必须在"投递有上限、reply 一定被消费"的前提下交人，
// 否则 dest.cmds 排满时 goroutine 会永久挂起（每跳一次漏一条），
// 玩家也会悬在两张图之间（谁都不存他的档）。失败退回原图。
func (m *Map) performJump(e *Entity, destKey string, x, y float64, label string) {
	dest := m.mgrMapByKey(destKey)
	if dest == nil {
		code, msg := m.jumpDeniedErr(destKey, false)
		bagErr(e, code, msg)
		return
	}
	if dest == m {
		bagErr(e, ErrJumpDenied, "已在此图")
		return
	}
	okey, ox, oy := m.Key, e.X, e.Y
	ch := e.char
	// P6 C3 race 修：handoff 之后实体归目标图 actor（那边随时可能改 char），
	// 源图这之后打日志/审计只许用摘走前的本地拷贝，不许再摸 e.char。
	oname, olvl := ch.Name, ch.Level
	ch.MapKey = destKey
	ch.X, ch.Y = x, y
	ch.Dirty = true
	m.persistChar(e) // 先写目标归属，进程崩溃也不丢"人在哪"
	m.detachPlayer(e.EID, false)
	go m.handoffJump(e, dest, x, y, okey, ox, oy)
	if m.log != nil {
		m.log.Printf("jump %s: %s → %s (%.0f,%.0f)", oname, m.Key, destKey, x, y)
	}
	// P6 B3：跳图流水（"人在哪、什么时候进的这张图"是回滚与盗号排查的第一现场）
	m.au.Ev("jump", oname, map[string]any{
		"from": okey, "to": destKey, "x": x, "y": y, "via": label, "level": olvl,
	})
	_ = label
}

// handoffJump 在目标图 actor 队列外交接实体（唯一改 e.EID 的地方，串行安全）。
func (m *Map) handoffJump(e *Entity, dest *Map, x, y float64, okey string, ox, oy float64) {
	dest.mu.Lock()
	e.EID = dest.allocEID(KindPlayer)
	dest.mu.Unlock()
	e.X = clampTile(x, dest.W)
	e.Y = clampTile(y, dest.H)
	e.vis = nil
	e.fighting = false
	e.Dir = 8
	// P6 B6-2：tick 每图独立起算，旧图的施法硬直/平A 时点在 dest 里毫无意义
	// （老图 tickNo 大、新图小 → 玩家会被"硬直中"锁几十分钟）。技能 CD 记的是 unix ms，天然跨图。
	e.cast = 0
	e.atkReady = 0
	reply := make(chan error, 1)
	if err := dest.postCritical(cmd{kind: cmdEnter, e: e, jump: true, reply: reply}); err != nil {
		m.rollbackJump(e, okey, ox, oy, err) // 一条命令都没进去，安全退回
		return
	}
	select {
	case err := <-reply:
		if err != nil {
			m.rollbackJump(e, okey, ox, oy, err) // 满图/拒绝：实体仍在 dest 队列外
		}
	case <-time.After(3 * time.Second):
		// actor 3s 没回：命令已在队列里，稍后仍会入图。此时回滚会造成"两张图各一份"，
		// 所以只留日志（B4 指标会把它算进 tick 超时），客户端表现为一次略长的过图。
		if m.log != nil {
			m.log.Printf("WARN jump %s → %s 回执超时 3s（actor 饱和，实体已投递不回滚）", e.Name, dest.Key)
		}
	}
}

// rollbackJump 交接失败退回原图（重新分配 EID + 落归属），并告诉客户端原因。
func (m *Map) rollbackJump(e *Entity, okey string, ox, oy float64, cause error) {
	home := m.mgrMapByKey(okey)
	if home == nil {
		home = m
	}
	if e.sink != nil {
		e.sink.Send(gen.MsgError, enc(&gen.Error{Code: ErrBusy, Message: "过图失败（目标图人数已满），已回到原地"}))
	}
	if cause != nil && home.log != nil {
		home.log.Printf("WARN jump %s 退回 %s：%v", e.Name, home.Key, cause)
	}
	if ch := e.char; ch != nil {
		ch.MapKey = home.Key
		ch.X, ch.Y = ox, oy
		ch.Dirty = true
		home.persistChar(e)
	}
	home.mu.Lock()
	e.EID = home.allocEID(KindPlayer)
	home.mu.Unlock()
	e.X, e.Y = clampTile(ox, home.W), clampTile(oy, home.H)
	e.vis = nil
	e.Dir = 8
	e.cast = 0 // P6 B6-2：同 handoffJump，退回原图也要抹掉旧图 tick 基准的硬直
	e.atkReady = 0
	reply := make(chan error, 1)
	if err := home.postCritical(cmd{kind: cmdEnter, e: e, jump: true, reply: reply}); err != nil {
		if home.log != nil {
			home.log.Printf("WARN jump %s 退回投递失败 %v → 断开该连接（重连按存档图进场）", e.Name, err)
		}
		if e.sink != nil {
			e.sink.Send(gen.MsgKick, enc(&gen.Kick{Reason: 2, Text: "过图失败，请重新连接"}))
		}
		return
	}
	select {
	case err := <-reply:
		if err != nil && home.log != nil {
			home.log.Printf("WARN jump %s 退回仍被拒：%v", e.Name, err)
		}
	case <-time.After(3 * time.Second):
	}
}

// townJump 回城卷轴：跳 manager 城镇图出生点（config.session.town_map）。
func (m *Map) townJump(e *Entity) {
	if m.mgr == nil {
		bagErr(e, ErrJumpDenied, "单图模式无回城目标")
		return
	}
	town := m.mgr.Town()
	if town == nil || town == m {
		bagErr(e, ErrJumpDenied, "已在城镇")
		return
	}
	m.performJump(e, town.Key, town.Birth[0], town.Birth[1], town.Key)
}
