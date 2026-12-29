// chat.go — P3 聊天：nearby（AOI 内同图）/ world（全服在线，走 dir 出口登记）。
// 纪律：冷却 500ms/人（err25）；控制字符剥离、96 字截断；发送者自己也收 chat_pack（本地回显统一路径）。
// 快捷词表在客户端（F 键面板），发出即普通 chat 帧——服务端不感知"快捷"与手打差异。
package world

import (
	"strings"
	"time"

	"reliquia/server/internal/gen"
	"reliquia/server/internal/store"
)

const chatCooldownMs = 500
const chatMaxRunes = 96

// sanitizeChat 去控制字符/首尾空白，按 rune 截断。返回 "" 表示丢弃。
func sanitizeChat(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r == 0x7f || (r < 0x20 && r != '\n') {
			continue
		}
		b.WriteRune(r)
	}
	t := strings.TrimSpace(strings.ReplaceAll(b.String(), "\n", " "))
	if t == "" {
		return ""
	}
	if len([]rune(t)) > chatMaxRunes {
		t = string([]rune(t)[:chatMaxRunes])
	}
	return t
}

// onChat cmdChat：cmd 已在发起图 actor 内。
func (m *Map) onChat(c cmd) {
	m.mu.RLock()
	e := m.entities[c.eid]
	m.mu.RUnlock()
	if e == nil || e.char == nil || e.Dead {
		return
	}
	now := time.Now().UnixMilli()
	if now-e.lastChat < chatCooldownMs {
		e.sink.Send(gen.MsgError, enc(&gen.Error{Code: ErrChatFast, Message: "说太快了"}))
		return
	}
	text := sanitizeChat(c.gm)
	if text == "" {
		return
	}
	e.lastChat = now
	// P6 C4 反馈闭环：/report 进审计流水、不进公聊频道——反馈不是聊天：广播出去
	// 既刷屏又把反馈者的原话漏给路人。判据「一条反馈能从日志追到角色与时间」= kind=report 行。
	if strings.HasPrefix(text, "/report") {
		feedback := strings.TrimSpace(strings.TrimPrefix(text, "/report"))
		if feedback == "" {
			e.sink.Send(gen.MsgChatPack, enc(&gen.ChatPack{Channel: 1, SrcEid: e.EID, SrcName: "SYS",
				Text: "用法：/report 一句话反馈（只有你和值守看得到；日志带角色名与时间）"}))
			return
		}
		if m.au != nil {
			m.au.Ev("report", e.char.Name, map[string]any{"text": feedback})
		}
		e.sink.Send(gen.MsgChatPack, enc(&gen.ChatPack{Channel: 1, SrcEid: e.EID, SrcName: "SYS",
			Text: "反馈已收到，谢谢。值守每天晨检会看（带你的角色名与时间）。"}))
		return
	}
	body := enc(&gen.ChatPack{Channel: c.dir, SrcEid: e.EID, SrcName: e.Name, Text: text})
	if c.dir == 2 { // world：全服在线出口（含本图）
		for _, s := range m.mgr.party.dirSinks() {
			s.Send(gen.MsgChatPack, body)
		}
		return
	}
	// nearby：AOI 半径内玩家（含自己）
	m.forEachVisible(e, func(o *Entity) {
		if o.sink != nil && o.Kind == KindPlayer && !o.Dead {
			o.sink.Send(gen.MsgChatPack, body)
		}
	})
}

// onPartyOp cmdParty：注册表在 Manager；一切下发走 dir/Dispatch（跨图安全）。
func (m *Map) onPartyOp(c cmd) {
	m.mu.RLock()
	e := m.entities[c.eid]
	m.mu.RUnlock()
	if e == nil || e.char == nil {
		return
	}
	cred := store.NormCred(e.Name)
	mgr := m.mgr
	if mgr == nil {
		return
	}
	cfg := m.spec.Get().Config
	reject := func(msg string) {
		e.sink.Send(gen.MsgError, enc(&gen.Error{Code: ErrPartyGate, Message: msg}))
	}
	switch c.bagOp { // op 复用 bagSlot 前的 bagOp 字段（见 Map.PartyOp）
	case 1: // 创建
		p, err := mgr.party.create(cred)
		if err != nil {
			reject("已在队伍中或操作无效")
			return
		}
		mgr.sendPartyTo(cred, gen.MsgPartyState, enc(&gen.PartyState{Event: 2, Leader: p.Leader, Size: 1, Name: e.Name, Text: "队伍已创建"}))
		mgr.rosterSync(cred)
	case 2: // 邀请
		p, err := mgr.party.invite(cred, c.gm, cfg.PartyMemberCap)
		if err != nil {
			reject("无法邀请（需队长/在线/未满/不在队）")
			return
		}
		mgr.sendPartyTo(c.gm, gen.MsgPartyState, enc(&gen.PartyState{
			Event: 1, Leader: p.Leader, Size: uint8(p.size()), Name: e.Name, Text: e.Name + " 邀请你加入队伍",
		}))
	case 3: // 接受
		p, err := mgr.party.accept(cred)
		if err != nil {
			reject("无待确认邀请")
			return
		}
		mgr.notifyMembers(p, cred, 2, e.Name, "加入队伍")
		mgr.rosterSync(cred)
		mgr.rosterSync(p.Leader)
	case 4: // 拒绝
		p, ok := mgr.party.reject(cred)
		if !ok {
			return
		}
		mgr.notifyMembers(p, "", 6, e.Name, "拒绝邀请")
	case 5: // 离开（队长走=解散）
		p, disbanded, rest := mgr.party.leave(cred)
		if p == nil {
			reject("不在队伍中")
			return
		}
		if disbanded {
			for _, mem := range rest {
				mgr.sendPartyTo(mem, gen.MsgPartyState, enc(&gen.PartyState{Event: 4, Name: e.Name, Text: "队长离开，队伍解散"}))
			}
			return
		}
		mgr.notifyMembers(p, "", 3, e.Name, "离开队伍")
	case 6: // 查询
		if mgr.party.partyOf(cred) == nil {
			reject("不在队伍中")
			return
		}
		mgr.rosterSync(cred)
	default:
		reject("未知队伍操作")
	}
}
