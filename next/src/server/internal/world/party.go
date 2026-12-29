// party.go — P3 队伍：Manager 级注册表（cred 键，跨图/跳图稳定）+ 经验加成/掉落保护消费。
// 纪律：注册表自带锁（独立锁域，不与 map actor 争）；一切"读实体字段/发消息给自己 sink"
// 的动作经 Dispatch 投递回该实体所在图 actor 执行——跨 actor 只传闭包，不碰实体。
// 组队配置：config.toml party_exp_bonus_per_member / party_member_cap；掉落保护 drops.toml group.party_s。
package world

import (
	"errors"
	"sync"

	"reliquia/server/internal/gen"
	"reliquia/server/internal/store"
)

// 队伍错误码（0x4xxx 段）
const (
	ErrPartyGate uint16 = 24 // 不在队/已满/目标非法/重复操作
	ErrChatFast  uint16 = 25 // 聊天冷却
)

// Party 队伍注册表条目（成员=norm cred 集；显示数据经各成员 actor 现取现发）。
type Party struct {
	ID      uint32
	Leader  string
	Members map[string]bool
}

func (p *Party) size() int { return len(p.Members) }

// partyBook Manager 侧全部队伍状态（一把锁保护）。
type partyBook struct {
	mu       sync.Mutex
	byCred   map[string]*Party // norm cred → 所在队
	invites  map[string]*Party // norm cred(受邀者) → 邀请方
	nextID   uint32
	dir      map[string]Sink // norm cred → 当前出口（enter/resume 置、suspend/leave 清）
	dirName  map[string]string
	dirGuard sync.Mutex // dir 与 parties 分开：dir 读写点更多（chat world 广播）
}

func newPartyBook() *partyBook {
	return &partyBook{
		byCred:  map[string]*Party{},
		invites: map[string]*Party{},
		dir:     map[string]Sink{},
		dirName: map[string]string{},
	}
}

// ---- 在线出口登记（chat world 广播 / 队伍跨图下发共用） ----

func (pb *partyBook) dirJoin(cred, name string, s Sink) {
	pb.dirGuard.Lock()
	pb.dir[store.NormCred(cred)] = s
	pb.dirName[store.NormCred(cred)] = name
	pb.dirGuard.Unlock()
}

func (pb *partyBook) dirLeave(cred string) {
	pb.dirGuard.Lock()
	delete(pb.dir, store.NormCred(cred))
	delete(pb.dirName, store.NormCred(cred))
	pb.dirGuard.Unlock()
}

// dirSinks 当前全部在线出口快照（world 广播用；调用方自行编码 body）。
func (pb *partyBook) dirSinks() []Sink {
	pb.dirGuard.Lock()
	defer pb.dirGuard.Unlock()
	out := make([]Sink, 0, len(pb.dir))
	for _, s := range pb.dir {
		out = append(out, s)
	}
	return out
}

func (pb *partyBook) sinkOf(cred string) (Sink, bool) {
	pb.dirGuard.Lock()
	defer pb.dirGuard.Unlock()
	s, ok := pb.dir[store.NormCred(cred)]
	return s, ok && s != nil
}

// ---- 队伍操作（返回受影响 cred 集，由 map actor 负责下发） ----

var (
	errPartyGate = errors.New("队伍操作被拒")
)

func (pb *partyBook) create(cred string) (*Party, error) {
	n := store.NormCred(cred)
	pb.mu.Lock()
	defer pb.mu.Unlock()
	if pb.byCred[n] != nil {
		return nil, errPartyGate
	}
	pb.nextID++
	p := &Party{ID: pb.nextID, Leader: n, Members: map[string]bool{n: true}}
	pb.byCred[n] = p
	return p, nil
}

// invite 需要 target 在线（dir 有出口）且不在任何队。
func (pb *partyBook) invite(inviter, target string, cap int) (*Party, error) {
	ni, nt := store.NormCred(inviter), store.NormCred(target)
	pb.dirGuard.Lock()
	_, online := pb.dir[nt]
	pb.dirGuard.Unlock()
	pb.mu.Lock()
	defer pb.mu.Unlock()
	p := pb.byCred[ni]
	if p == nil || p.Leader != ni || nt == ni || !online {
		return nil, errPartyGate
	}
	if pb.byCred[nt] != nil || len(p.Members) >= cap {
		return nil, errPartyGate
	}
	pb.invites[nt] = p
	return p, nil
}

func (pb *partyBook) accept(cred string) (*Party, error) {
	n := store.NormCred(cred)
	pb.mu.Lock()
	defer pb.mu.Unlock()
	p := pb.invites[n]
	if p == nil {
		return nil, errPartyGate
	}
	delete(pb.invites, n)
	if pb.byCred[n] != nil {
		return nil, errPartyGate
	}
	p.Members[n] = true
	pb.byCred[n] = p
	return p, nil
}

func (pb *partyBook) reject(cred string) (inviterParty *Party, ok bool) {
	n := store.NormCred(cred)
	pb.mu.Lock()
	defer pb.mu.Unlock()
	p := pb.invites[n]
	if p == nil {
		return nil, false
	}
	delete(pb.invites, n)
	return p, true
}

// leave 离开/被移除：队长走则解散。返回 (party, 是否解散, 剩余成员)。
func (pb *partyBook) leave(cred string) (*Party, bool, []string) {
	n := store.NormCred(cred)
	pb.mu.Lock()
	defer pb.mu.Unlock()
	p := pb.byCred[n]
	if p == nil {
		return nil, false, nil
	}
	delete(pb.byCred, n)
	delete(pb.invites, n)
	if p.Leader == n || len(p.Members) == 0 {
		rest := make([]string, 0, len(p.Members))
		for m := range p.Members {
			rest = append(rest, m)
			delete(pb.byCred, m)
		}
		p.Members = map[string]bool{}
		return p, true, rest
	}
	delete(p.Members, n)
	rest := make([]string, 0, len(p.Members))
	for m := range p.Members {
		rest = append(rest, m)
	}
	return p, false, rest
}

func (pb *partyBook) partyOf(cred string) *Party {
	pb.mu.Lock()
	defer pb.mu.Unlock()
	return pb.byCred[store.NormCred(cred)]
}

func (pb *partyBook) memberList(p *Party) []string {
	pb.mu.Lock()
	defer pb.mu.Unlock()
	out := make([]string, 0, len(p.Members))
	for m := range p.Members {
		out = append(out, m)
	}
	return out
}

// ---- Manager 门面 ----

// DirJoin/DirLeave 实体上线/下线（enter/resume 与 suspend/detach 钩子调用）。
func (mg *Manager) DirJoin(cred, name string, s Sink) { mg.party.dirJoin(cred, name, s) }
func (mg *Manager) DirLeave(cred string)              { mg.party.dirLeave(cred) }

// PartyOf 只读快照（killEntity/tryPickup 消费；返回指针后成员集不再被调用方并发写——
// 注册表写只在 pb.mu 内换成员，读侧容忍"刚退队仍算在队"一帧内的宽松语义）。
func (mg *Manager) PartyOf(cred string) *Party { return mg.party.partyOf(cred) }

func (mg *Manager) PartyIDOf(cred string) uint32 {
	if p := mg.party.partyOf(cred); p != nil {
		return p.ID
	}
	return 0
}

// Dispatch 把闭包投递到 cred 当前所在图 actor 执行（找不到=静默丢弃）。
// 跨图安全：actor 内才碰实体字段；sink 出口经 dir 登记取（自带锁）。
func (mg *Manager) Dispatch(cred string, fn func(*Map, *Entity)) {
	n := store.NormCred(cred)
	for _, m := range mg.mapsSnapshot() {
		// P6 B2：post 不阻塞——调用方可能是某张图的 actor 或 agent 读循环，
		// 为一张本就不含该玩家的图排队 200ms 不值；满则丢（noteDrop 有采样告警）。
		m.post(cmd{kind: cmdDispatch, gm: n, fn: fn})
	}
}

// sendPartyTo 向 cred 的当前出口发一帧（出口登记态才发；挂起/离场=丢弃）。
func (mg *Manager) sendPartyTo(cred string, msgID uint16, body []byte) {
	if s, ok := mg.party.sinkOf(cred); ok {
		s.Send(msgID, body)
	}
}

// rosterSync 花名册同步：先给 viewer 发 party_state(event=5) 头帧，
// 再对每个成员 Dispatch——成员所在 actor 现取自身显示数据，发给 viewer 出口。
// 同图成员天然有序；跨图成员行与头帧存在极小乱序窗口（客户端按 name upsert 容错）。
func (mg *Manager) rosterSync(viewerCred string) {
	p := mg.party.partyOf(viewerCred)
	if p == nil {
		return
	}
	members := mg.party.memberList(p)
	mg.sendPartyTo(viewerCred, gen.MsgPartyState, enc(&gen.PartyState{
		Event: 5, Leader: p.Leader, Size: uint8(len(members)),
	}))
	for _, mem := range members {
		mem, viewer := mem, viewerCred
		mg.Dispatch(mem, func(mp *Map, e *Entity) {
			mp.mu.RLock() // 本 actor 内读，但保持与既有代码一致的加锁风格
			id := mp.ID
			mp.mu.RUnlock()
			mg.sendPartyTo(viewer, gen.MsgPartyMember, enc(&gen.PartyMember{
				Name: e.Name, Level: uint16(e.Level), Hp: uint16(max(0, e.HP)),
				Maxhp: uint16(e.MaxHP), Cls: uint8(e.char.ClassID),
				MapId: id, Self: u8b(mem == store.NormCred(viewer)),
			}))
		})
	}
}

// notifyMembers 给全队（除 except）发 party_state 事件帧（actor 外调用安全：只走 dir 出口）。
func (mg *Manager) notifyMembers(p *Party, except string, event uint8, name, text string) {
	for _, m := range mg.party.memberList(p) {
		if m == store.NormCred(except) {
			continue
		}
		mg.sendPartyTo(m, gen.MsgPartyState, enc(&gen.PartyState{
			Event: event, Leader: p.Leader, Size: uint8(p.size()), Name: name, Text: text,
		}))
	}
}

// PartyLeaveByCred 断线/离场钩子（suspend/detach 内调用；解散=4，离队=3 通知）。
func (mg *Manager) PartyLeaveByCred(cred string) {
	p, disbanded, rest := mg.party.leave(cred)
	if p == nil {
		return
	}
	if disbanded {
		for _, m := range rest {
			mg.sendPartyTo(m, gen.MsgPartyState, enc(&gen.PartyState{Event: 4, Name: p.Leader, Text: "队长离开，队伍解散"}))
		}
		return
	}
	for _, m := range rest {
		mg.sendPartyTo(m, gen.MsgPartyState, enc(&gen.PartyState{
			Event: 3, Leader: p.Leader, Size: uint8(p.size()), Name: store.NormCred(cred), Text: "队友离开",
		}))
	}
}
