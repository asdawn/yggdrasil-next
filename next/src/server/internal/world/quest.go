// quest.go — C2-2 任务最小框架（服务端侧）。
//
// 单链线性：CharData.Quest = 当前任务 id（0=新号未接，进场自动接 1；>链长=链毕），
// CharData.QuestProg = kill 型计数（随角色 JSON 落盘，断线可续）。
// 三个挂点全走既有权威裁决，不新增协议 op：
//
//	reach → doEnter 统一进场序列（登录/跳图同口径，questEnter）；
//	kill  → killEntity 玩家杀怪分支（questKill，与转职试炼计数同位）；
//	offer → onNpcTalk（questTalk：验背包扣物品，复用 bag_delta 下发）。
//
// 客户端只收 quest_sync 做显示，任务逻辑一字不在客户端（防改包跳任务）。
package world

import (
	"fmt"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/gen"
)

// questTypeIDs 与 proto.toml quest_sync.type 注释同序（协议只增不改）。
var questTypeIDs = map[string]uint8{"reach": 1, "kill": 2, "offer": 3}

// questCur 当前进行中的任务；新号（Quest==0）就地自动接 q1。nil = 链毕。
func (e *Entity) questCur(snap *dataspec.Snapshot) *dataspec.Quest {
	ch := e.char
	if ch.Quest == 0 {
		ch.Quest = 1
		ch.QuestProg = 0
		ch.Dirty = true
	}
	return snap.QuestByID(ch.Quest)
}

// sendQuestSync 推当前任务帧（进场全量 + 进度/交付变化时）。
func (m *Map) sendQuestSync(e *Entity) {
	if e.sink == nil {
		return
	}
	snap := m.spec.Get()
	if snap.QuestCount() == 0 {
		return
	}
	q := e.questCur(snap)
	msg := &gen.QuestSync{}
	if q != nil {
		msg.Id = uint16(q.ID)
		msg.Type = questTypeIDs[q.Type]
		msg.Need = uint16(q.Need)
		msg.Title = q.Name
		msg.Text = q.Text
		if q.Type == "kill" {
			msg.Prog = uint16(min(e.char.QuestProg, q.Need))
		}
	} else {
		msg.Done = 1 // 越过尾条 = 整链毕
	}
	e.sink.Send(gen.MsgQuestSync, enc(msg))
}

// questEnter doEnter 尾部调用：reach 型就地交付，否则全量推一次当前任务。
func (m *Map) questEnter(e *Entity) {
	snap := m.spec.Get()
	if snap.QuestCount() == 0 {
		return
	}
	q := e.questCur(snap)
	if q != nil && q.Type == "reach" && q.Map == m.Key {
		m.questComplete(e, q)
		return
	}
	m.sendQuestSync(e)
}

// questKill killEntity 玩家杀怪分支调用：目标图 kill 型计数，达标即交付。
func (m *Map) questKill(e *Entity) {
	snap := m.spec.Get()
	q := e.questCur(snap)
	if q == nil || q.Type != "kill" || q.Map != m.Key {
		return
	}
	e.char.QuestProg++
	e.char.Dirty = true
	if e.char.QuestProg >= q.Need {
		m.questComplete(e, q)
		return
	}
	m.sendQuestSync(e)
}

// questTalk onNpcTalk 调用：offer 型与目标 NPC 对话时验背包交付。
// 数量不够只给 toast 提示（不拦菜单——行商本身还卖货）。
func (m *Map) questTalk(e *Entity, npcKey string) {
	snap := m.spec.Get()
	q := e.questCur(snap)
	if q == nil || q.Type != "offer" || q.Npc != npcKey {
		return
	}
	it := snap.ItemByKey(q.Item)
	if it == nil {
		return
	}
	have := countBagItem(e.char, it.ID)
	if have < q.Need {
		NoticeSink(e.sink, fmt.Sprintf("【%s】还差 %d 枚%s（打低段野兽会掉）", q.Name, q.Need-have, it.Name), 1, 0)
		return
	}
	consumeBagItem(m, e, it.ID, q.Need)
	m.questComplete(e, q)
}

// questComplete 发奖→推链→toast 收尾文案→重推任务帧与面板。
func (m *Map) questComplete(e *Entity, q *dataspec.Quest) {
	ch := e.char
	ch.Quest = q.ID + 1
	ch.QuestProg = 0
	ch.Dirty = true
	if q.RewardExp > 0 {
		m.addExp(e, q.RewardExp)
	}
	if q.RewardGold > 0 {
		m.addGold(e, q.RewardGold, "quest", q.Key)
	}
	NoticeSink(e.sink, fmt.Sprintf("任务完成·%s：%s", q.Name, q.DoneText), 1, 0)
	m.sendQuestSync(e)
	e.sink.Send(gen.MsgCharInfo, enc(e.charInfoMsg()))
	m.persistChar(e)
}

// countBagItem 背包某物品总数（堆叠格累加）。
func countBagItem(ch *CharData, itemID int) int {
	n := 0
	for _, bs := range ch.Bag {
		if bs.Item == itemID && bs.Qty > 0 {
			n += int(bs.Qty)
		}
	}
	return n
}

// consumeBagItem 扣 n 个（逐格扣空即删，逐格 bag_delta 下发；调用方已验够数）。
func consumeBagItem(m *Map, e *Entity, itemID, n int) {
	ch := e.char
	for slot := 1; slot <= BagCap && n > 0; slot++ {
		bs, ok := ch.Bag[slot]
		if !ok || bs.Item != itemID || bs.Qty <= 0 {
			continue
		}
		take := min(int(bs.Qty), n)
		bs.Qty -= take
		n -= take
		if bs.Qty <= 0 {
			delete(ch.Bag, slot)
			m.bagSend(e, 0, slot, BagSlot{})
		} else {
			ch.Bag[slot] = bs
			m.bagSend(e, 0, slot, bs)
		}
	}
	ch.Dirty = true
}
