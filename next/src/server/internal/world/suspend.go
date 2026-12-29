// suspend.go — P2 断线 60s SUSPENDED 托管（服务端详细设计 §2 会话状态机）。
// 纪律：挂起=实体保留在场（他端可见、可被怪打），仅摘除网络出口（noopSink）并停 AI 意图；
//
//	接管=同 cred EnterPlayer 命中 susp 表 → 换回真 sink + 清 vis（新端全量重推）；
//	到期=detachPlayer 正常离场（此前已落盘，状态无损）。
package world

import (
	"time"

	"reliquia/server/internal/gen"
	"reliquia/server/internal/store"
)

// noopSink 挂起期的丢弃出口（保留 tier，接管时订阅上限等语义不变）。
type noopSink struct{ tier uint8 }

func (noopSink) Send(uint16, []byte) { return }
func (n noopSink) Tier() uint8       { return n.tier }
func (noopSink) SetMap(*Map)         {}
func (noopSink) SetEID(uint32)       {}

func (m *Map) onSuspend(c cmd) {
	m.mu.RLock()
	e := m.entities[c.eid]
	m.mu.RUnlock()
	if e == nil || e.char == nil || e.sink == nil {
		if c.reply != nil {
			c.reply <- nil
		}
		return
	}
	ttl := m.spec.Get().Config.Session.SuspendTTL
	if ttl <= 0 {
		ttl = 60
	}
	e.sink = noopSink{tier: e.sink.Tier()}
	e.fighting = false
	e.Dir = 8
	e.suspEnd = time.Now().Add(time.Duration(ttl) * time.Second).UnixNano()
	m.mu.Lock()
	m.susp[store.NormCred(e.Name)] = e
	delete(m.byCred, store.NormCred(e.Name)) // P3：挂起=暂摘在线索引（队伍成员保留，重连接管回挂）
	m.mu.Unlock()
	if m.mgr != nil {
		m.mgr.DirLeave(e.Name) // 出口摘除：world 聊天/花名册不再投递；队伍注册表不动
	}
	m.persistChar(e) // 断线点=重连点，先落盘防进程退出丢状态
	if c.reply != nil {
		c.reply <- nil // P6 B1：SuspendSync 等这条（成功/提前返回都要回）
	}
}

func (m *Map) onResume(c cmd) {
	e := c.e
	if e == nil || e.char == nil {
		if c.reply != nil {
			c.reply <- errNoMap
		}
		return
	}
	e.sink = c.sink
	e.sink.SetEID(e.EID) // P2：接管的新 Session 需同步命令键（其 eid 字段初值 0）
	e.suspEnd = 0
	e.vis = nil // 新端一无所知：aoiTick 下 tick 全量 add（≤50ms）
	m.mu.Lock()
	m.byCred[store.NormCred(e.Name)] = e // P3：重连接管回挂在线索引
	m.mu.Unlock()
	if m.mgr != nil {
		m.mgr.DirJoin(e.Name, e.Name, e.sink) // 出口重登记（world 聊天/花名册恢复可达）
	}
	if c.reply != nil {
		c.reply <- nil
	}
	// P2 统一进场序列（与 cmdEnter 同序）：客户端见 enter_scene 即清场重建
	e.sink.Send(gen.MsgEnterScene, enc(&gen.EnterScene{MapId: m.ID, X: quant(e.X), Y: quant(e.Y), Tick: m.Tick()}))
	m.SendMapInfoLayer(e) // P5：世界层随进场重发（挂起期间表可能已热载）
	e.sink.Send(gen.MsgCharInfo, enc(e.charInfoMsg()))
	e.sink.Send(gen.MsgEntitySelf, enc(&gen.EntitySelf{Eid: e.EID, X: quant(e.X), Y: quant(e.Y)}))
	e.sink.Send(gen.MsgSelfUpdate, enc(e.selfUpdate(0)))
	if e.char.Pk > 0 { // P6 B6：与 cmdEnter 同口径，接管后自己的红名颜色立刻对上
		m.sendPkState(e, m.spec.Get())
	}
	m.sendBagDump(e)
	m.syncSkillCd(e) // P6 B6-2：托管期 CD 照走（unix ms），接管时必须把剩余推给新端
	m.syncBuffs(e)   // P6 B6-4：托管期 buff 同样照走，新端得知道还剩几条
	e.cast = 0       // 挂起前残留的 tick 硬直不该在新端继续挡手
	e.atkReady = 0
}

// suspTick 到期清扫（每 tick O(挂起数)，常态 0~2 个，成本忽略）。
func (m *Map) suspTick() {
	now := time.Now().UnixNano()
	m.mu.Lock()
	var expired []*Entity
	for k, e := range m.susp {
		if e.suspEnd != 0 && now >= e.suspEnd {
			delete(m.susp, k)
			expired = append(expired, e)
		}
	}
	m.mu.Unlock()
	for _, e := range expired {
		m.detachPlayer(e.EID, true)
	}
}
