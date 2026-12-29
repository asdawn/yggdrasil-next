// Package world 地图世界：单进程 actor（服务端详细设计 §4）。
// tick 顺序：排命令 → 移动 → 怪物 AI/战斗 → AOI 同步 → 脏存盘。
package world

import (
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"math/rand"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"reliquia/server/internal/audit"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/gen"
	"reliquia/server/internal/store"
)

// Sink 是 session 的发送出口（agent 实现）。
type Sink interface {
	Send(msgID uint16, body []byte)
	Tier() uint8
	SetMap(m *Map)     // P2：跳图后 agent 的路由指针随实体迁移
	SetEID(eid uint32) // P2：跳图后 EID 在新图命名空间重分配，agent 命令键随之更新
}

// LivenessProbe Sink 的可选能力（C3 混沌批）：连接是否已经终止。
// 跳图 handoff 有个天然窗口——实体已从源图 detach、还没在目标图 SetMap/SetEID，
// 此刻断线时 agent 的 Close 只能把 Suspend 发往**旧图旧 EID**（空转），目标图随后
// 收下一个 sink 已死的"幽灵在线位"。doEnter 落地后查一次本探针即可封死该窗口：
// 探针说死了就当场挂起（TTL/落盘/接管位全部走既有 SUSPENDED 口径，不新造状态）。
type LivenessProbe interface {
	Finished() <-chan struct{}
}

const (
	KindPlayer  = 1
	KindMonster = 2
	KindNPC     = 3
	KindDrop    = 4
	KindPortal  = 5 // P2 传送口（kind=5，Model=3105）
)

// Entity 世界内实体（玩家与怪同构；差异在 Char/Mob 指针）。
type Entity struct {
	EID   uint32
	Kind  uint8
	Name  string
	Model uint16
	X, Y  float64
	Dir   uint8
	Dead  bool
	HP    int
	MaxHP int
	MP    int
	MaxMP int
	Level int

	sink     Sink // 玩家专属
	char     *CharData
	mob      *MobData
	drop     *DropData        // kind=4（P1）
	npcKey   string           // kind=3（P1，npcs.toml.key）
	portal   *dataspec.Portal // kind=5（P2，portals.toml 行；跳图目标）
	suspEnd  int64            // P2：SUSPENDED 到期时刻（unix ns，actor 内使用）
	autopick bool             // P1 挂机白名单自动拾（GM/会话开关，服务端逻辑就位）
	lastChat int64            // P3：上次 chat 的 unix ms（冷却）
	speed    float64
	spec     *dataspec.Class
	store    *dataspec.Store // P0：recalc 查装备表（RCU 快照在 recalc 内现取）

	// 战斗状态（tick 计）
	atkReady int64           // 下一次可出手的 tick
	cast     int64           // 技能硬直结束 tick
	fighting bool            // act=1 智能战斗挂起
	fightTgt uint32          // 0=自动选最近
	lastHit  uint32          // 被谁打（经验归属）
	hitCD    int64           // 怪物受击仇恨节流
	vis      map[uint32]bool // 玩家：已下发 entity_add 的实体集（AOI 进出场）

	// C2-3 tier-4 技能行为态（unix ms；怪与玩家同一口径，都不落盘——几十秒的临时态）
	slowPct     int   // 移速削减 %（冰陨命中；0=无）
	slowUntil   int64 // 减速到期
	invulnUntil int64 // 无敌到期（风之步；applyHit 直接 miss）
	// C2-4 怪技能受体侧：毒 DoT（dotTick 每秒结算，施法者死=毒散）与阶段亢奋倍率
	// （dmgMult/speedMult 零值当 1，免得一忘初始化就把伤害打成 0）。
	poisonDps   int
	poisonUntil int64
	poisonSrc   uint32
	dmgMult     float64
	speedMult   float64
}

var dirDX = [8]float64{0, 0.7071, 1, 0.7071, 0, -0.7071, -1, -0.7071}
var dirDY = [8]float64{1, 0.7071, 0, -0.7071, -1, -0.7071, 0, 0.7071}

// 攻击距离（tile，[新设·暂定]：战 2 / 法弓 6，掌机端由服务器代选目标弥补）
func reachOf(e *Entity) float64 {
	if e.Kind == KindMonster {
		switch e.mob.spec.AI {
		case "ranged", "magic", "fixed":
			return 5
		default:
			return 1.8
		}
	}
	if e.spec != nil && e.spec.Key == "warrior" {
		return 2.0
	}
	return 6.0
}

type cmdKind int

const (
	cmdEnter cmdKind = iota
	cmdMove
	cmdLeave
	cmdAction
	cmdAlloc
	cmdGm
	cmdRespawn
	cmdBagOp
	cmdNpcTalk
	cmdShopBuy
	cmdShopSell
	cmdEnhance
	cmdJumpReq  // P2：map_jump（target=传送口 eid）
	cmdSuspend  // P2：断线挂起（保留实体，sink 换 noop）
	cmdResume   // P2：重连接管（换回真 sink，清 vis 重推）
	cmdJobOp    // P2：job_op（op=1接受 2交付 3查询）
	cmdChat     // P3：chat（dir=channel，gm=text）
	cmdParty    // P3：party_op（bagOp=op，gm=target）
	cmdDispatch // P3：跨图投递（gm=norm cred，fn=actor 内执行的闭包）
	cmdRepair   // P6 B6-3：repair_op（target=npc eid，repScope/repZone/repSlot）
	cmdMix      // P6 B6-5：mix_op（target=npc eid，mixGen/mixKey）
	cmdCall     // P6 C3：actor 内同步执行 fn0（测试/工具读现场用——实体字段禁止跨协程裸摸）
)

type cmd struct {
	kind   cmdKind
	e      *Entity
	eid    uint32
	dir    uint8
	act    uint8
	target uint32
	skill  uint8
	axis   uint8
	points uint16
	gm     string
	reply  chan error
	// qdead P6 C4 满员排队：等待方的"我走了"旗（超时/断线置位；泵跳过并摘除，防幽灵进场）
	qdead *atomic.Bool
	// qres P6 C4：泵与等待方的胜负旗（CAS；泵放行前必须先赢，等待方放弃前必须先赢）
	qres *atomic.Bool
	// cmdBagOp（P0）
	bagOp   uint8 // 1=equip 2=unequip 3=丢弃 4=使用/读书 9=全量下发
	bagSlot uint8 // 背包格 1..64
	equipSl uint8 // 装备槽 1..7（7=翅膀，P6 B6-5）
	// P1 商店/强化
	shopItem uint16
	shopQty  uint8
	// P2 会话/转职
	sink     Sink // cmdResume：新连接的出口
	jobStage uint8
	jump     bool // cmdEnter 由跳图迁移触发：世界侧自发自收全量进场帧
	// P6 B6-3 修理
	repScope uint8 // 1=指定格 2=装备全部 3=背包全部 4=角色全部
	repZone  uint8 // scope=1：0=背包 1=装备
	repSlot  uint8 // scope=1：格号/槽号
	// P6 B6-5 翅膀合成（cmdMix）
	mixGen uint8 // [[wing]].gen
	mixKey uint8 // 关键件背包格（0=服务端按配方挑最优件）
	// P3 社交
	fn func(*Map, *Entity) // cmdDispatch：目标 actor 内执行（跨图只传闭包）
	// P6 C3
	fn0 func(*Map) // cmdCall：actor 内同步执行（测试/工具用）
}

// Map 单张地图 actor。
type Map struct {
	ID      uint16
	Key     string
	W, H    float64
	Birth   [2]float64
	terr    *Terrain // P5：阻挡栅格（建图期构造，运行期只读）
	spec    *dataspec.Store
	allowGM bool
	saveDir string
	cstore  store.BlobStore // P2：存盘抽象（JSON/SQLite/内存）
	mgr     *Manager        // P2：多图路由（跳图回查；单图测试可为 nil）

	mu        sync.RWMutex
	entities  map[uint32]*Entity
	order     []uint32
	susp      map[string]*Entity // P2：cred(小写)→挂起实体（TTL 内重连接管）
	byCred    map[string]*Entity // P3：norm cred→在线玩家（dispatch/roster 命中；挂起/离场即摘）
	cmds      chan cmd
	stop      chan struct{}
	done      chan struct{}
	dropped   atomic.Uint64 // P6 B2：actor 饱和时丢弃的命令数（采样日志 + 指标）
	h         tickHist      // P6 B4：tick 耗时直方图（actor 写，指标行读）
	saveN     atomic.Uint64 // P6 B4：脏批落盘次数
	saveSumNS atomic.Int64
	saveMaxNS atomic.Int64
	capPlay   int // P6 B2：每图在线上限（0=用默认 120；压测/小图可调）
	// P6 C4 满员排队（三项都只在 actor 线程读写，queueLen 例外——指标行跨线程读，走原子）
	queue       []*queuedEnter
	queueLen    atomic.Int64
	queueWaitNS atomic.Int64 // 最长排队等待 ns（<0=不排队直接 ErrMapFull；actor 与等待方两个 goroutine 都读，走原子）
	pending     []pendingHit // P3 弹道延迟结算（仅 actor 线程读写）
	tickNo      atomic.Uint64
	nextID      uint32
	rng         *rand.Rand
	log         *log.Logger
	au          *audit.Log   // P6 B3：关键操作流水（nil 安全）
	tickDly     atomic.Int64 // P6 B4：每帧人造忙碌 ns（C3 -race 修：actor 外写、actor 内读，走原子）
}

// Options 建图参数。
type Options struct {
	ID      uint16
	Key     string
	Spec    *dataspec.Store
	AllowGM bool
	SaveDir string // "" = 不持久化（Store 为 nil 时生效）
	Store   store.BlobStore
	Mgr     *Manager
	Logger  *log.Logger
	// MaxPlayers P6 B2 每图在线上限（0=默认 DefaultMaxPlayers）。超限 EnterPlayer 回 ErrMapFull，
	// 客户端得到 err31 的明确文案，而不是"进不去但不知道为啥"。
	MaxPlayers int
	// CmdQueue P6 B2：actor 命令队列深度（0=默认 1024）。单测用小队列复现"actor 饱和"，
	// 验 post 的契约：满则丢 + 采样告警，绝不把调用方（agent 读循环/别的图 actor）拖住。
	CmdQueue int
	// QueueWait P6 C4 满员排队的最长等待（0=DefaultQueueWait=120s；<0=不排队，
	// 满员立刻 ErrMapFull——保留老口径的开关，压测/单图派对模式可能就是要硬拒）。
	QueueWait time.Duration
	// Audit P6 B3：关键操作流水（nil = 不记）。金币/强化/跳图/转职/GM 走它，
	// 与 stdout 日志解耦——日志会被节流与轮转，流水要能按人按时间反查。
	Audit *audit.Log
	// TickDelay P6 B4：建图即让每帧额外忙这么久（0=正常）。压测与指标自检用——
	// 没有它就没法在测试里证明"指标行真能指出哪张图在吃帧预算"。
	// 也可运行期用 Map.SetTickDelay 调（多图测试里只让一张图慢）。
	TickDelay time.Duration
}

// SetTickDelay P6 B4：运行期给人造忙碌（压测/自检）。C3 -race 修：原来是裸字段
// "最坏多睡一帧"——race detector 不认这种口头保证，改原子后语义不变。
func (m *Map) SetTickDelay(d time.Duration) { m.tickDly.Store(int64(d)) }

// DefaultMaxPlayers 每图默认在线上限（内测 20~30 人足够宽，压测时才调小）。
const DefaultMaxPlayers = 120

// DefaultCmdQueue actor 命令队列深度：20Hz tick 每轮最多吃 8 条 = 160 cmd/s，
// 1024 格约等于"图卡死 6 秒"的缓冲；再深只是把延迟藏起来，所以不做配置项，只做测试钩子。
const DefaultCmdQueue = 1024

func NewMap(opt Options) *Map {
	mp := opt.Spec.Get().MapByKey(opt.Key)
	var w, h float64 = 256, 256
	birth := [2]float64{128, 128}
	if mp != nil {
		w, h = float64(mp.W), float64(mp.H)
		birth = [2]float64{float64(mp.BirthX), float64(mp.BirthY)}
	}
	cs := opt.Store
	if cs == nil {
		if opt.SaveDir != "" {
			js, err := store.NewJSON(opt.SaveDir)
			if err != nil {
				panic(fmt.Sprintf("world: json store: %v", err)) // 建图期目录不可用=部署错误，快速失败
			}
			cs = js
		} else {
			cs = store.NewMem()
		}
	}
	qs := opt.CmdQueue
	if qs <= 0 {
		qs = DefaultCmdQueue
	}
	m := &Map{
		ID: opt.ID, Key: opt.Key, W: w, H: h, Birth: birth,
		spec: opt.Spec, allowGM: opt.AllowGM, saveDir: opt.SaveDir,
		cstore: cs, mgr: opt.Mgr, au: opt.Audit,
		entities: map[uint32]*Entity{},
		susp:     map[string]*Entity{},
		byCred:   map[string]*Entity{},
		cmds:     make(chan cmd, qs),
		stop:     make(chan struct{}),
		done:     make(chan struct{}),
		capPlay:  opt.MaxPlayers,
		rng:      rand.New(rand.NewSource(int64(opt.ID)*7919 + 13)),
		log:      opt.Logger,
	}
	m.tickDly.Store(int64(opt.TickDelay))
	if m.log == nil { // 单测/内嵌用法不传 logger：给丢弃出口，别在 seedMobs 这类路径上空指针
		m.log = log.New(io.Discard, "", 0)
	}
	m.terr = buildTerrain(opt.Spec.Get(), opt.Key, int(w), int(h))
	if m.capPlay <= 0 {
		m.capPlay = DefaultMaxPlayers
	}
	m.SetQueueWait(opt.QueueWait)
	// 启动校验（同 dataspec 校验的双保险）：出生点不得落在阻挡格，否则部署错误快速失败。
	if !m.walkable(birth[0], birth[1]) {
		panic(fmt.Sprintf("world: map %s birth (%.0f,%.0f) is inside a blocked tile", opt.Key, birth[0], birth[1]))
	}
	if m.log != nil && m.terr.Count() > 0 {
		src := "rects(回退)"
		if m.terr.FromCells() {
			src = "cells"
		}
		m.log.Printf("map %s terrain: %s %d blocked tiles (%.1f%%), %d structs",
			opt.Key, src, m.terr.Count(),
			100*float64(m.terr.Count())/float64(m.terr.W*m.terr.H), len(m.terr.Rects()))
	}
	m.seedMobs()    // 建图即布点（tick 前完成，避免早期命令找不到怪）
	m.seedNPCs()    // P1：静态 NPC 同样先于 run()，进场 aoiTick 即可见
	m.seedPortals() // P2：传送口布点（同 NPC 纪律，先于 run()）
	go m.run()
	return m
}

func (m *Map) Stop() {
	select {
	case m.cmds <- cmd{kind: -1}: // 哨兵：先清场存盘
	case <-time.After(time.Second):
	}
	close(m.stop)
	<-m.done
	m.saveAll()
}

func quant(v float64) uint16 {
	q := int(math.Round(v * 4))
	if q < 0 {
		q = 0
	}
	if q > 65535 {
		q = 65535
	}
	return uint16(q)
}

func (m *Map) allocEID(kind uint8) uint32 {
	eid := uint32(kind)<<28 | m.nextID
	m.nextID++
	return eid
}

// ---------- 对外接口 ----------

// EnterPlayer 载入/创建角色并入场（阻塞至 tick 处理）。
// P2：优先接管本图 SUSPENDED 实体（同 cred，TTL 内）——eid 不变，他端无感知。
func (m *Map) EnterPlayer(sink Sink, cred string, classID int) (*Entity, error) {
	m.mu.Lock()
	if e := m.susp[store.NormCred(cred)]; e != nil && e.char != nil {
		delete(m.susp, store.NormCred(cred))
		m.mu.Unlock()
		if e.char.ClassID != classID {
			return nil, fmt.Errorf("角色 %s 是职业 %d，请用对应职业进入", cred, e.char.ClassID)
		}
		reply := make(chan error, 1)
		if err := m.postWait(cmd{kind: cmdResume, e: e, sink: sink, reply: reply}, 2*time.Second); err != nil {
			return nil, err
		}
		return e, nil
	}
	m.mu.Unlock()
	snap := m.spec.Get()
	cls := snap.ClassByID(classID)
	if cls == nil {
		return nil, fmt.Errorf("bad class %d", classID)
	}
	ch, err := m.loadChar(cred, cls)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	eid := m.allocEID(KindPlayer)
	m.mu.Unlock()
	e := &Entity{
		EID: eid, Kind: KindPlayer, Name: cred, Model: uint16(classID),
		Dir: 8, sink: sink, char: ch, spec: cls, store: m.spec,
		speed: snap.Config.PlayerSpeed,
	}
	e.recalc(m)
	e.HP = e.MaxHP
	e.MP = e.MaxMP
	if ch.X != 0 || ch.Y != 0 {
		// P5：旧存档坐标可能落在新增阻挡格里（布局迭代）→ 就近挪到可走格
		e.X, e.Y = m.freeSpotNear(ch.X, ch.Y, 3)
	} else {
		e.X, e.Y = m.Birth[0], m.Birth[1]
	}
	// P6 C4：满员不再立刻拒——reply 缓冲 64 装泵的位次推送与终局；qdead/resolved 双旗做交接握手。
	reply := make(chan error, 64)
	dead := &atomic.Bool{}
	// 与泵共用：谁先 CAS 成功谁定结局（泵赢了=正在放行，等待方赢了=放弃），随 cmd 交给 actor
	res := &atomic.Bool{}
	if err := m.postCritical(cmd{kind: cmdEnter, e: e, reply: reply, qdead: dead, qres: res}); err != nil {
		return nil, err
	}
	return m.waitEnter(e, reply, dead, res, sink)
}

// waitEnter 等 actor 的进场终局（直通时首帧就是 nil；满员时先收位次、腾位后收 nil）。
// 阻塞期间读循环不跑：QueueWait 回调让 session 续心跳；queueCancelled 让断线即时退队。
func (m *Map) waitEnter(e *Entity, reply chan error, dead, res *atomic.Bool, sink Sink) (*Entity, error) {
	var cancel <-chan struct{}
	if qc, ok := sink.(interface{ queueCancelled() <-chan struct{} }); ok {
		cancel = qc.queueCancelled()
	}
	var qs interface{ QueueWait(int) }
	if q, ok := sink.(interface{ QueueWait(int) }); ok {
		qs = q
	}
	pos := 0
	qw := m.queueWaitDur()
	deadline := time.Now().Add(qw)
	tk := time.NewTicker(time.Second)
	defer tk.Stop()
	for {
		select {
		case err := <-reply:
			switch {
			case err == nil:
				return e, nil
			case errors.Is(err, ErrMapFull):
				return nil, ErrMapFull // 实体硬上限（2000）之类不可排的拒绝
			default:
				var qp queuePosErr
				if errors.As(err, &qp) {
					if int(qp) != pos {
						pos = int(qp)
						NoticeSink(sink, fmt.Sprintf("该图满员，排队中：第 %d 位——有人离开即自动进入（最长等 %d 秒）",
							pos, int(qw/time.Second)), NoticeToast, 3)
					}
					if qs != nil {
						qs.QueueWait(pos)
					}
					continue
				}
				return nil, err
			}
		case <-tk.C:
			if time.Now().After(deadline) {
				dead.Store(true)
				if !res.CompareAndSwap(false, true) {
					// 与泵擦肩：actor 已在放行，等终局（doEnter 至多一帧的活）
					select {
					case err := <-reply:
						if err == nil {
							return e, nil
						}
					case <-time.After(3 * time.Second):
					}
				}
				return nil, ErrMapFull
			}
			if qs != nil {
				qs.QueueWait(pos) // 心跳续命：排队的人不是死人，别被 IdleTimeout 误杀
			}
		case <-cancel:
			dead.Store(true)
			if !res.CompareAndSwap(false, true) {
				select {
				case err := <-reply:
					if err == nil {
						m.LeaveSync(e.EID) // 进场与本端断线同拍发生：立刻摘掉，不留幽灵实体
					}
				case <-time.After(3 * time.Second):
				}
			}
			return nil, ErrQueueGone
		}
	}
}

// ---------- 命令投递（P6 B2） ----------

// ErrMapFull 图内在线人数达上限（-map-cap）。agent 侧映射为 err31，给玩家明确文案，
// 不再复用"进不去=神秘失败"的 ErrEnterDenied。
var ErrMapFull = errors.New("map full")

// P6 C4 满员排队：判据"`-map-cap 1` 下第二个号看到的是排队中而不是错误 31"。
// 公网首晚满员是常态，err31 硬拒等于把人劝退；排队的口径：
//   - FIFO，泵在每图 tick 里放行（离场/挂起腾位后 ≤1 tick 进人），直通与排队进场走同一个 doEnter，行为零分叉；
//   - 等待方（EnterPlayer）阻塞在自己的 reply chan 上，位次变化推 queuePosErr，转成 notice 帧给人看；
//   - 等满 QueueWait 仍无位 → 回落 ErrMapFull（agent 照旧 err31，文案说明是排队超时）；
//   - 等待方断线/超时用 qdead+resolved 双旗与泵做交接握手，杜绝"人走了实体却进场"的幽灵。

// DefaultQueueWait 满员排队最长等待（等满回落 err31；0 秒的"不排队"用 Options.QueueWait<0）。
const DefaultQueueWait = 120 * time.Second

// ErrQueueGone 排队期间等待方自己没了（断线/取消）：调用方静默收尾，别再往死连接发错误帧。
var ErrQueueGone = errors.New("queue waiter gone")

// queuePosErr 排队位次应答（EnterPlayer 与泵之间的内部协议，不出包；值=当前位次，从 1 数）。
type queuePosErr int

func (q queuePosErr) Error() string { return fmt.Sprintf("queued at position %d", int(q)) }

// queuedEnter 排队条目（queue 切片只在 actor 线程读写；跨线程握手旗随 cmd 带：
// qdead=等待方"我走了"，qres=CAS 定胜负，泵放行与等待方放弃只允许一边赢，防幽灵实体）。
type queuedEnter struct {
	c   cmd
	pos int // 上次已报位次（变了才推，防 20Hz 刷爆 reply 缓冲）
}

// ErrMapStopped 目标图已停（关服竞态窗口），调用方按"稍后再试"处理。
var ErrMapStopped = errors.New("map stopped")

// post 尽力投递：队列满/图已停就丢帧并采样告警。
// 纪律：读循环绝不等 actor——限流（agent 侧 40/s）挡住上游后，这里丢的是"已经病态"的连接，
// 而不是正常玩家；actor 卡住时宁可丢一个 move，也不能把 gate 的读循环拖死。
func (m *Map) post(c cmd) bool {
	select {
	case m.cmds <- c:
		return true
	case <-m.stop:
		m.noteDrop(c.kind, ErrMapStopped)
		return false
	default:
		m.noteDrop(c.kind, nil)
		return false
	}
}

// postCritical 关键命令（进场/接管/挂起/离场）允许短暂排队：这些一旦丢失，
// 实体会永远悬在图里（存档与在线表不一致），所以宁可让读循环等 200ms。
func (m *Map) postCritical(c cmd) error {
	select {
	case m.cmds <- c:
		return nil
	case <-m.stop:
		m.noteDrop(c.kind, ErrMapStopped)
		return ErrMapStopped
	case <-time.After(200 * time.Millisecond):
		m.noteDrop(c.kind, nil)
		return fmt.Errorf("actor busy")
	}
}

// postWait 关键命令 + 等 actor 回执（EnterPlayer 用；超时即失败，不留下半初始化实体）。
// doEnter 真正放行进场（actor 线程）。直通与排队泵放行共用这一份，行为零分叉：
// 挂索引 → 落点兜底 → 统一进场序列 → reply nil。调用前提：容量检查已过。
func (m *Map) doEnter(c cmd) {
	m.mu.Lock()
	m.entities[c.e.EID] = c.e
	m.order = append(m.order, c.e.EID)
	m.byCred[store.NormCred(c.e.Name)] = c.e // P3：在线索引（dispatch/roster）
	m.mu.Unlock()
	e := c.e
	// P5：进场/跳图落点兜底（actor 线程内改位，rng 无并发风险）
	if !m.walkable(e.X, e.Y) {
		e.X, e.Y = m.freeSpotNear(e.X, e.Y, 3)
	}
	e.sink.SetEID(e.EID) // 跳图重分配后 agent 命令键同步（正常进场同值无害）
	// P2 统一进场序列（正常/接管/跳图同一顺序，客户端 enter_scene 即可清场重建）：
	// enter_scene → map_info → char_info → entity_self → self_update → bag 全量
	e.sink.SetMap(m)
	e.sink.Send(gen.MsgEnterScene, enc(&gen.EnterScene{MapId: m.ID, X: quant(e.X), Y: quant(e.Y), Tick: m.Tick()}))
	m.SendMapInfoLayer(e) // P5：map_info + map_struct×n + map_cells×m（逐格可走性权威）
	e.sink.Send(gen.MsgCharInfo, enc(e.charInfoMsg()))
	e.sink.Send(gen.MsgEntitySelf, enc(&gen.EntitySelf{Eid: e.EID, X: quant(e.X), Y: quant(e.Y)}))
	e.sink.Send(gen.MsgSelfUpdate, enc(e.selfUpdate(0)))
	// P6 B6：老档带着 PK 值回来时，自己的名字颜色也要立刻对上——
	// 他人的颜色走 aoiTick 的 entity_add.pk，唯独自己不走那条路。
	if e.char.Pk > 0 {
		m.sendPkState(e, m.spec.Get())
	}
	m.sendBagDump(e)
	m.syncSkillCd(e) // P6 B6-2：跳图/重连落地后补发仍在转的槽（HUD 遮罩与真冷却对齐）
	m.syncBuffs(e)   // P6 B6-4：同理，否则表现为"属性还在涨但 UI 一条不显示"
	m.questEnter(e)  // C2-2：任务帧全量推 + reach 型就地交付（登录/跳图同口径）
	if m.mgr != nil && e.sink != nil {
		m.mgr.DirJoin(e.Name, e.Name, e.sink) // P3：登记在线出口（world 聊天/roster 下发）
	}
	// C3 混沌批：跳图 handoff 窗口内断线 → agent 的 Suspend 打不到本图，这里补挂。
	// 放在 SetMap/SetEID 之后：探针没命中时（连接还活着）后续 Close 必然路由到本图本 EID。
	if lp, ok := e.sink.(LivenessProbe); ok {
		select {
		case <-lp.Finished():
			// 本函数就在 actor 线程上：不能 m.Suspend 自投递（postCritical 等不到自己消费，
			// 200ms 超时=命令丢失=幽灵照留），直接走 cmdSuspend 的同一处理体。
			m.onSuspend(cmd{eid: e.EID})
		default:
		}
	}
	// 互见 entity_add 由 aoiTick 统一下发（≤1 tick）
	c.reply <- nil
}

// enqueueOrReject P6 C4 满员处置（actor 线程）：能排就 FIFO 入队并回位次，不能排就回落 err31 老口径。
// 不排队=QueueWait<0（运维开关）；无握手旗=老调用方没法异步等（防御位，正常链路 EnterPlayer 必带旗）。
func (m *Map) enqueueOrReject(c cmd) {
	if m.queueWaitDur() < 0 || c.qdead == nil || c.qres == nil || c.reply == nil {
		if c.reply != nil {
			c.reply <- ErrMapFull
		}
		return
	}
	m.queue = append(m.queue, &queuedEnter{c: c})
	n := len(m.queue)
	m.queueLen.Store(int64(n))
	replyPos(c.reply, n)
	if m.log != nil {
		m.log.Printf("map %s 满员（cap=%d），%q 排队第 %d 位", m.Key, m.capPlay, c.e.Name, n)
	}
}

// replyPos 位次应答：缓冲满就丢这一次更新（位次随后还会变，丢更新不丢终局；终局 nil 由 doEnter 阻塞发）。
func replyPos(reply chan error, pos int) {
	select {
	case reply <- queuePosErr(pos):
	default:
	}
}

// pumpQueue 排队泵（actor 线程，每 tick 一次）：先摘掉自己走掉的（超时/断线），
// 再按空位放行队头（qres CAS 赢了才 doEnter——等待方同拍放弃时宁可空一个 tick 也不出幽灵），
// 最后给剩下的人重算位次（变了才推，防 20Hz 刷爆 reply 缓冲）。
func (m *Map) pumpQueue() {
	if m.queueLen.Load() == 0 {
		return
	}
	live := m.queue[:0]
	for _, q := range m.queue {
		if q.c.qdead != nil && q.c.qdead.Load() {
			continue
		}
		live = append(live, q)
	}
	m.queue = live
	m.mu.Lock()
	n, hard := len(m.byCred), len(m.entities) >= 2000
	m.mu.Unlock()
	for !hard && n < m.capPlay && len(m.queue) > 0 {
		q := m.queue[0]
		m.queue = m.queue[1:]
		if q.c.qres == nil || !q.c.qres.CompareAndSwap(false, true) {
			continue // 等待方已放弃（超时/断线同拍），让位给下一个
		}
		m.doEnter(q.c)
		n++
	}
	for i, q := range m.queue {
		if q.pos != i+1 {
			q.pos = i + 1
			replyPos(q.c.reply, q.pos)
		}
	}
	m.queueLen.Store(int64(len(m.queue)))
}

// QueueLen 当前排队人数（指标/运维读；actor 之外只读原子）。
func (m *Map) QueueLen() int { return int(m.queueLen.Load()) }

// SetQueueWait P6 C4：运行期改满员排队最长等待（0=回默认 120s；<0=关排队，满员直接 ErrMapFull）。
// 与 SetPlayerCap 同型：等待方 goroutine 与 actor 都读这个值，所以走原子而不是裸字段。
func (m *Map) SetQueueWait(d time.Duration) {
	if d == 0 {
		d = DefaultQueueWait
	}
	m.queueWaitNS.Store(int64(d))
}

func (m *Map) queueWaitDur() time.Duration { return time.Duration(m.queueWaitNS.Load()) }

func (m *Map) postWait(c cmd, d time.Duration) error {
	if err := m.postCritical(c); err != nil {
		return err
	}
	select {
	case err := <-c.reply:
		return err
	case <-time.After(d):
		return fmt.Errorf("actor timeout")
	}
}

// noteDrop 丢弃计数 + 采样日志（每 256 次一行，避免压测时刷爆磁盘）。
func (m *Map) noteDrop(kind cmdKind, cause error) {
	n := m.dropped.Add(1)
	if n == 1 || n%256 == 0 {
		if m.log != nil {
			m.log.Printf("WARN map %s 丢命令 kind=%d 累计=%d queue=%d %v（actor 饱和或已停图）",
				m.Key, kind, n, len(m.cmds), cause)
		}
	}
}

// Dropped 累计丢弃的命令数（B4 指标行 / 压测断言）。
func (m *Map) Dropped() uint64 { return m.dropped.Load() }

// SetPlayerCap P6 B2：运行期改每图在线上限（≤0 回默认）。actor 读 capPlay 时持 m.mu，这里同锁。
func (m *Map) SetPlayerCap(n int) {
	if n <= 0 {
		n = DefaultMaxPlayers
	}
	m.mu.Lock()
	m.capPlay = n
	m.mu.Unlock()
}

// PlayerCap 当前每图在线上限。
func (m *Map) PlayerCap() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.capPlay
}

// PlayerCount 当前在线玩家数（不含 NPC/怪/传送口；cap 判定与指标共用）。
// 与 Players()（快照映射）同源，挂起实体不计。
func (m *Map) PlayerCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.byCred)
}

func (m *Map) Move(eid uint32, dir uint8) {
	m.post(cmd{kind: cmdMove, eid: eid, dir: dir})
}

func (m *Map) Action(eid uint32, act uint8, target uint32, skill uint8) {
	m.post(cmd{kind: cmdAction, eid: eid, act: act, target: target, skill: skill})
}

func (m *Map) Alloc(eid uint32, axis uint8, points uint16) {
	m.post(cmd{kind: cmdAlloc, eid: eid, axis: axis, points: points})
}

func (m *Map) GM(eid uint32, cmdStr string) {
	m.post(cmd{kind: cmdGm, eid: eid, gm: cmdStr})
}

// BagOp 背包操作（P0）：op 1=装备 2=卸下 3=丢弃 4=使用/读书。
func (m *Map) BagOp(eid uint32, op, bagSlot, equipSlot uint8) {
	m.post(cmd{kind: cmdBagOp, eid: eid, bagOp: op, bagSlot: bagSlot, equipSl: equipSlot})
}

// NpcTalk / ShopBuy / ShopSell / EnhanceOp（P1）。
func (m *Map) NpcTalk(eid, npcEid uint32) {
	m.post(cmd{kind: cmdNpcTalk, eid: eid, target: npcEid})
}

func (m *Map) ShopBuy(eid uint32, itemID uint16, qty uint8) {
	m.post(cmd{kind: cmdShopBuy, eid: eid, shopItem: itemID, shopQty: qty})
}

func (m *Map) ShopSell(eid uint32, bagSlot uint8) {
	m.post(cmd{kind: cmdShopSell, eid: eid, bagSlot: bagSlot})
}

func (m *Map) EnhanceOp(eid, npcEid uint32, bagSlot uint8) {
	m.post(cmd{kind: cmdEnhance, eid: eid, target: npcEid, bagSlot: bagSlot})
}

// RepairOp P6 B6-3：铁匠修理（花钱操作，NPC 与距离在世界 actor 内再判一次）。
func (m *Map) RepairOp(eid, npcEid uint32, scope, zone, slot uint8) {
	m.post(cmd{kind: cmdRepair, eid: eid, target: npcEid, repScope: scope, repZone: zone, repSlot: slot})
}

// MixOp P6 B6-5：翅膀合成（同 repair：NPC 与距离在 actor 内再判一次）。
func (m *Map) MixOp(eid, npcEid uint32, gen, keySlot uint8) {
	m.post(cmd{kind: cmdMix, eid: eid, target: npcEid, mixGen: gen, mixKey: keySlot})
}

func (m *Map) Leave(eid uint32) {
	m.postCritical(cmd{kind: cmdLeave, eid: eid})
}

// LeaveSync C0-5 注销：等 actor 真正把实体摘下（detachPlayer 含落盘）再返回。
// 与 SuspendSync 同一个理由：异步 Leave 后面紧跟删档会赛跑，表现成"注销了但下次还能登进来"。
func (m *Map) LeaveSync(eid uint32) bool {
	reply := make(chan error, 1)
	c := cmd{kind: cmdLeave, eid: eid, reply: reply}
	select {
	case m.cmds <- c:
	case <-time.After(2 * time.Second):
		return false
	}
	select {
	case <-reply:
		return true
	case <-time.After(2 * time.Second):
		return false
	}
}

// JumpReq P2：map_jump（target=kind=5 传送口实体）。
func (m *Map) JumpReq(eid, portalEid uint32) {
	m.post(cmd{kind: cmdJumpReq, eid: eid, target: portalEid})
}

// Suspend P2：断线挂起（实体保留 60s，可被同 cred EnterPlayer 接管）。
func (m *Map) Suspend(eid uint32) {
	m.postCritical(cmd{kind: cmdSuspend, eid: eid})
}

// SuspendSync P6 B1 顶号：等 actor 真正挂起并落盘再返回，
// 保证紧随其后的 EnterPlayer 命中接管位（异步 Suspend 会与新端进场赛跑，产生同账号双实体）。
func (m *Map) SuspendSync(eid uint32) bool {
	reply := make(chan error, 1)
	c := cmd{kind: cmdSuspend, eid: eid, reply: reply}
	select {
	case m.cmds <- c:
	case <-time.After(2 * time.Second):
		return false
	}
	select {
	case <-reply:
		return true
	case <-time.After(2 * time.Second):
		return false
	}
}

// JobOp P2：转职三表操作（1=接受 2=交付 3=查询）。
func (m *Map) JobOp(eid uint32, op, stage uint8) {
	m.post(cmd{kind: cmdJobOp, eid: eid, bagOp: op, jobStage: stage})
}

// Chat P3：聊天（channel 1=nearby 2=world；text 服务端净化）。
func (m *Map) Chat(eid uint32, channel uint8, text string) {
	m.post(cmd{kind: cmdChat, eid: eid, dir: channel, gm: text})
}

// PartyOp P3：队伍操作（op 1..6；target=受邀/接受者名）。
func (m *Map) PartyOp(eid uint32, op uint8, target string) {
	m.post(cmd{kind: cmdParty, eid: eid, bagOp: op, gm: target})
}

// onDispatch cmdDispatch：按 norm cred 命中本图玩家实体后执行闭包（actor 内安全）。
func (m *Map) onDispatch(c cmd) {
	if c.fn == nil {
		return
	}
	m.mu.RLock()
	e := m.byCred[c.gm]
	m.mu.RUnlock()
	if e != nil && e.Kind == KindPlayer && !e.Dead {
		c.fn(m, e)
	}
}

// ---------- tick ----------

func (m *Map) run() {
	defer close(m.done)
	hz := m.spec.Get().Config.TickHz
	if hz <= 0 {
		hz = 20
	}
	interval := time.Second / time.Duration(hz)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	saveAcc := 0
	for {
		select {
		case <-m.stop:
			return
		case c := <-m.cmds:
			m.handle(c)
		case <-ticker.C:
			t := int64(m.tickNo.Add(1))
			t0 := time.Now() // P6 B4：只量"干活"的时间，不含等待 ticker 的空闲
			for i := 0; i < 8; i++ {
				select {
				case c := <-m.cmds:
					m.handle(c)
				default:
					i = 8
				}
			}
			m.pumpQueue() // P6 C4：满员排队放行（离场/挂起腾位后 ≤1 tick 进人）
			m.step()
			m.mobAI(t)
			m.combatTick(t)
			m.mobSkillTick(t) // C2-4：怪技能（冲撞/毒/召唤/环/根缚）与普攻同拍裁决
			m.dotTick(t)      // C2-4：毒 DoT 每秒一跳（无敌窗内不跳）
			m.pkDecayTick(t)  // P6 B6：红名洗白计时（每分钟一次减法，其余帧几次比较即返回）
			m.buffTick(t)     // P6 B6-4：增益到期清理（同一拍、只遍历玩家）
			m.dropTick(t)
			m.suspTick()
			m.aoiTick()
			m.broadcastSync()
			if d := m.tickDly.Load(); d > 0 { // 只影响本图 actor，不动 tick 计数与时间戳
				time.Sleep(time.Duration(d))
			}
			saveAcc++
			if saveAcc >= 100 { // 5s @20Hz
				saveAcc = 0
				m.saveDirty()
			}
			m.noteTick(time.Since(t0), interval)
		}
	}
}

func (m *Map) handle(c cmd) {
	switch c.kind {
	case cmdEnter:
		m.mu.Lock()
		// P6 B2 每图在线上限：按玩家数（byCred）算，NPC/怪/传送口不占坑；
		// entities 总量仍留 2000 硬保险（脚本刷怪也撑不爆 actor）。
		if len(m.entities) >= 2000 {
			m.mu.Unlock()
			if c.reply != nil {
				c.reply <- fmt.Errorf("map full")
			}
			return
		}
		if len(m.byCred) >= m.capPlay {
			m.mu.Unlock()
			m.enqueueOrReject(c) // P6 C4：满员 → FIFO 排队（或关排队/无握手旗时硬拒）
			return
		}
		m.mu.Unlock()
		m.doEnter(c)
	case cmdMove:
		m.mu.RLock()
		e := m.entities[c.eid]
		m.mu.RUnlock()
		if e != nil && !e.Dead {
			if c.dir > 8 {
				c.dir = 8
			}
			e.Dir = c.dir
			if c.dir != 8 {
				e.fighting = false // 移动即脱离智能战斗（与掌机手感一致）
			}
		}
	case cmdAction:
		m.onActionCmd(c)
	case cmdAlloc:
		m.onAllocCmd(c)
	case cmdGm:
		if !m.allowGM {
			return
		}
		m.onGmCmd(c)
	case cmdBagOp:
		m.onBagOp(c)
	case cmdNpcTalk:
		m.onNpcTalk(c)
	case cmdShopBuy:
		m.onShopBuy(c)
	case cmdShopSell:
		m.onShopSell(c)
	case cmdEnhance:
		m.onEnhance(c)
	case cmdRepair:
		m.onRepairOp(c)
	case cmdMix:
		m.onMixOp(c)
	case cmdJumpReq:
		m.onJumpReq(c)
	case cmdSuspend:
		m.onSuspend(c)
	case cmdResume:
		m.onResume(c)
	case cmdJobOp:
		m.onJobOp(c)
	case cmdChat:
		m.onChat(c)
	case cmdParty:
		m.onPartyOp(c)
	case cmdDispatch:
		m.onDispatch(c)
	case cmdCall: // P6 C3：-race 修——测试协程要读实体字段，必须进来读，不许外面裸摸
		if c.fn0 != nil {
			c.fn0(m)
		}
		if c.reply != nil {
			c.reply <- nil
		}
	case cmdLeave:
		m.detachPlayer(c.eid, true)
		if c.reply != nil { // C0-5：LeaveSync 要等"真摘下"，否则紧随的删档会被下一帧写回
			c.reply <- nil
		}
	}
}

// detachPlayer 离场（cmdLeave 与 SUSPENDED 到期共用）：删实体+广播 del+存盘。
func (m *Map) detachPlayer(eid uint32, persist bool) {
	m.mu.Lock()
	e := m.entities[eid]
	if e == nil {
		m.mu.Unlock()
		return
	}
	delete(m.entities, eid)
	for i, id := range m.order {
		if id == eid {
			m.order = append(m.order[:i], m.order[i+1:]...)
			break
		}
	}
	if e.Kind == KindPlayer {
		delete(m.susp, store.NormCred(e.Name)) // 防残留接管位
		if m.byCred[store.NormCred(e.Name)] == e {
			delete(m.byCred, store.NormCred(e.Name)) // P3：在线索引摘除
		}
	}
	m.mu.Unlock()
	if e.char != nil && persist {
		m.persistChar(e)
		if m.mgr != nil {
			m.mgr.DirLeave(e.Name)         // P3：出口登记摘除
			m.mgr.PartyLeaveByCred(e.Name) // P3：离场即退队（队长走解散）
		}
	}
	m.forEachVisible(e, func(o *Entity) {
		if o.sink != nil {
			o.sink.Send(gen.MsgEntityDel, enc(&gen.EntityDel{Eid: e.EID}))
		}
	})
}

func (m *Map) onActionCmd(c cmd) {
	m.mu.RLock()
	e := m.entities[c.eid]
	m.mu.RUnlock()
	if e == nil || e.char == nil {
		return
	}
	switch c.act {
	case 1: // 智能攻击（挂起）
		if e.Dead {
			return
		}
		// P6 B6：指定目标是玩家时当场裁决。不裁决的话 act=1 会安静地退化成"打空气"，
		// 而客户端下一次 aoiTick 又会把该玩家从视野里删掉——玩家看到的是"点他没反应"。
		if c.target != 0 {
			if t := m.entities[c.target]; t != nil && t.Kind == KindPlayer {
				if reason := m.pvpRule(e, t); reason != "" {
					m.pvpDeny(e, reason)
					return
				}
			}
		}
		e.fighting = true
		e.fightTgt = c.target
	case 2: // 技能
		if e.Dead {
			return
		}
		e.fighting = false
		m.castSkill(e, c.skill, c.target)
	case 8: // 停止
		e.fighting = false
	case 9: // 复活
		if e.Dead {
			m.respawnPlayer(e)
		}
	case 10: // P1 拾取掉落（target=掉落实体）
		if !e.Dead {
			m.tryPickup(e, c.target)
		}
	default:
		e.fighting = false
	}
}

func (m *Map) onAllocCmd(c cmd) {
	m.mu.RLock()
	e := m.entities[c.eid]
	m.mu.RUnlock()
	if e == nil || e.char == nil {
		return
	}
	ch := e.char
	if c.points == 0 || int(c.points) > ch.Free {
		return
	}
	switch c.axis {
	case 1:
		ch.AllocStr += int(c.points)
	case 2:
		ch.AllocAgi += int(c.points)
	case 3:
		ch.AllocVit += int(c.points)
	case 4:
		ch.AllocSpi += int(c.points)
	default:
		return
	}
	ch.Free -= int(c.points)
	ch.Dirty = true
	e.recalc(m)
	if e.HP > e.MaxHP {
		e.HP = e.MaxHP
	}
	e.sink.Send(gen.MsgSelfUpdate, enc(e.selfUpdate(uint16(ch.Free))))
}

func (m *Map) step() {
	m.mu.RLock()
	ents := m.snapshotLocked()
	m.mu.RUnlock()
	for _, e := range ents {
		if e.Dead || e.Dir >= 8 {
			continue
		}
		// P5：位移经可走性裁决（阻挡 → 贴墙滑动 → 原地），不再裸 clampTile
		// C2-3：curSpeed 吃冰陨减速（怪与玩家同一口径）
		spd := e.curSpeed(time.Now().UnixMilli())
		m.tryStep(e, dirDX[e.Dir]*spd/20.0, dirDY[e.Dir]*spd/20.0)
	}
}

// curSpeed C2-3：当前移速（tile/s）。slowUntil 未到期按 slowPct 削减；到期自然恢复，
// 不另起清理协程——读到即算，与 buffGain 的"过期条目顺手视为 0"同一条纪律。
// C2-4：speedMult（阶段亢奋）先乘再吃减速——亢奋是怪的底色，减速是玩家的回应。
func (e *Entity) curSpeed(nowMs int64) float64 {
	s := e.speed
	if e.speedMult != 0 {
		s *= e.speedMult
	}
	if e.slowPct > 0 && nowMs < e.slowUntil {
		return s * float64(100-e.slowPct) / 100
	}
	return s
}

func (m *Map) snapshotLocked() []*Entity {
	out := make([]*Entity, 0, len(m.order))
	for _, id := range m.order {
		if e := m.entities[id]; e != nil {
			out = append(out, e)
		}
	}
	return out
}

// broadcastSync 位移变化 → entity_sync（跳过自己与静止者）。
func (m *Map) broadcastSync() {
	m.mu.RLock()
	ents := m.snapshotLocked()
	m.mu.RUnlock()
	for _, e := range ents {
		if e.Dir >= 8 || e.Dead {
			continue
		}
		if e.Kind == KindPlayer && e.char != nil && e.char.lastX == e.X && e.char.lastY == e.Y {
			continue
		}
		body := enc(&gen.EntitySync{Eid: e.EID, X: quant(e.X), Y: quant(e.Y), Dir: e.Dir})
		vis := m.visibleSet(e)
		for _, o := range vis {
			if o.EID == e.EID || o.sink == nil {
				continue
			}
			o.sink.Send(gen.MsgEntitySync, body)
		}
		// Low 档（掌机）不做本地预测：权威位置回显给自己，镜头才能"直连吸附"跟随。
		// High/Mid 靠本地预测 + 该回显会抖，故只发 tier=2。
		if e.Kind == KindPlayer && e.sink != nil && e.sink.Tier() == 2 {
			e.sink.Send(gen.MsgEntitySync, body)
		}
		if e.Kind == KindPlayer && e.char != nil {
			e.char.lastX, e.char.lastY = e.X, e.Y
		}
	}
}

// aoiTick 每玩家视野增删：进入 → entity_add（怪附 mob_hp），离开/死亡/掉出订阅预算 → entity_del。
// P5 B5：按 hello.tier 裁剪订阅集（服务端详细设计 §3.2，上限 200/120/24 来自 dataspec
// [runtime.tier_max] 缺省），优先级=类型（Boss>玩家>精英>普通怪>NPC/传送口>掉落）再距离。
// 掌机 Low 档因此不会撑爆 24 格实体池（fw_sim 回放 overflow 即本缺口的复现）。
func (m *Map) aoiTick() {
	m.mu.RLock()
	ents := m.snapshotLocked()
	m.mu.RUnlock()
	r := m.aoiRadius()
	for _, p := range ents {
		if p.Kind != KindPlayer || p.sink == nil {
			continue
		}
		if p.vis == nil {
			p.vis = make(map[uint32]bool, 32)
		}
		keep := m.subset(p, ents, r)
		for id := range p.vis {
			if keep.set[id] {
				continue
			}
			delete(p.vis, id)
			p.sink.Send(gen.MsgEntityDel, enc(&gen.EntityDel{Eid: id}))
		}
		for _, o := range keep.order {
			if p.vis[o.EID] {
				continue
			}
			p.vis[o.EID] = true
			p.sink.Send(gen.MsgEntityAdd, enc(m.entityAddMsg(o)))
			if o.Kind == KindMonster {
				p.sink.Send(gen.MsgMobHp, enc(&gen.MobHp{Eid: o.EID, Hp: uint16(o.HP), Max: uint16(o.MaxHP)}))
			}
		}
	}
}

// subKeep 订阅裁剪结果：set 供 O(1) 判定，order 按优先级远→近有序（add 下发顺序稳定）。
type subKeep struct {
	set   map[uint32]bool
	order []*Entity
}

// subset 视野内候选排序后截前 cap 个（cap 取玩家 sink 档位）。
func (m *Map) subset(p *Entity, ents []*Entity, r float64) subKeep {
	cands := make([]*Entity, 0, 32)
	for _, o := range ents {
		if o == p || o.Dead {
			continue
		}
		if math.Abs(o.X-p.X) <= r && math.Abs(o.Y-p.Y) <= r {
			cands = append(cands, o)
		}
	}
	lim := m.tierSubCap(p.sink.Tier())
	if len(cands) > lim {
		sort.SliceStable(cands, func(i, j int) bool {
			pi, pj := subPri(p, cands[i]), subPri(p, cands[j])
			if pi != pj {
				return pi < pj
			}
			return dist(p, cands[i]) < dist(p, cands[j])
		})
		cands = cands[:lim]
	}
	keep := subKeep{set: make(map[uint32]bool, len(cands))}
	for _, o := range cands {
		keep.set[o.EID] = true
	}
	keep.order = cands
	return keep
}

// tierSubCap 档位订阅上限（0=High PC、1=Mid、2=Low 掌机）；表未配时兜底设计值。
func (m *Map) tierSubCap(tier uint8) int {
	c := 0
	if m.spec != nil {
		if s := m.spec.Get(); s != nil {
			switch tier {
			case 2:
				c = s.Config.TierMax.Low
			case 1:
				c = s.Config.TierMax.Mid
			default:
				c = s.Config.TierMax.High
			}
		}
	}
	if c <= 0 {
		c = dataspec.DefaultTierCap(tier)
	}
	return c
}

// subPri 订阅优先级（越小越保留）：Boss 0 > 玩家/我的目标 1 > 精英 2 > 普通怪 3 > NPC/传送口 4 > 掉落 5。
func subPri(p, o *Entity) int {
	if o.EID == p.fightTgt || (o.mob != nil && o.mob.target == p.EID) {
		return 1 // 正在打我的 / 我锁定的：不许被裁剪掉
	}
	switch o.Kind {
	case KindMonster:
		if o.mob != nil && o.mob.spec != nil {
			if o.mob.spec.Boss {
				return 0
			}
			if o.mob.spec.Elite {
				return 2
			}
		}
		return 3
	case KindPlayer:
		return 1
	case KindNPC, KindPortal:
		return 4
	case KindDrop:
		return 5
	}
	return 6
}

func (m *Map) forEachVisible(e *Entity, fn func(o *Entity)) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	r := m.aoiRadius()
	for _, id := range m.order {
		o := m.entities[id]
		if o == nil {
			continue
		}
		if math.Abs(o.X-e.X) <= r && math.Abs(o.Y-e.Y) <= r {
			fn(o)
		}
	}
}

func (m *Map) visibleSet(e *Entity) []*Entity {
	var out []*Entity
	m.forEachVisible(e, func(o *Entity) { out = append(out, o) })
	return out
}

func (m *Map) aoiRadius() float64 {
	if r := m.spec.Get().Config.AoiRadiusTile; r > 0 {
		return float64(r)
	}
	return 15
}

func (m *Map) entitiesSnapshot() []*Entity {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.snapshotLocked()
}

func clampTile(v, max float64) float64 {
	if v < 0.5 {
		return 0.5
	}
	if v > max-0.5 {
		return max - 0.5
	}
	return v
}

func dist(a, b *Entity) float64 {
	dx, dy := a.X-b.X, a.Y-b.Y
	return math.Hypot(dx, dy)
}

func (m *Map) entityAddMsg(e *Entity) *gen.EntityAdd {
	a := &gen.EntityAdd{Eid: e.EID, Kind: e.Kind, X: quant(e.X), Y: quant(e.Y),
		Dir: e.Dir, Model: e.Model, Name: e.Name}
	if e.Kind == KindPlayer && e.char != nil {
		a.Equip = equipStr(e.char) // P4 外观快照（旧端忽略此 tag）
		// P6 B6：红名要别人也看得见——名字颜色是"这人杀过人"的公开信号，
		// 只在自己面板显示等于没有（新手看到红名才会避开）。
		a.Pk = u8b(e.char.isRed(m.spec.Get()))
	}
	return a
}

func enc(b interface{ EncodeBody() []byte }) []byte { return b.EncodeBody() }

func u8b(b bool) uint8 {
	if b {
		return 1
	}
	return 0
}

// isSafeTown 本图是否安全区（回城卷轴在城镇内拒用）。
func (m *Map) isSafeTown() bool {
	mp := m.spec.Get().MapByKey(m.Key)
	return mp != nil && mp.Safe
}

// Tick 当前世界 tick。
func (m *Map) Tick() uint32 { return uint32(m.tickNo.Load()) }

// Players 在线玩家索引快照（normCred→EID）：P6 B1 顶号断言、B4 指标行共用。
// 挂起（SUSPENDED）的实体不在 byCred 里，因此这里只反映"真正在线"。
func (m *Map) Players() map[string]uint32 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[string]uint32, len(m.byCred))
	for k, e := range m.byCred {
		out[k] = e.EID
	}
	return out
}

// EidForCred P6 C0-5 注销用：在线与挂起都算（挂起的实体仍在 entities 里，只是摘了在线索引）。
// 只认在线索引的话，"刚掉线 30 秒的人注销不掉"会变成一个能反复撞到的洞。
func (m *Map) EidForCred(cred string) uint32 {
	n := store.NormCred(cred)
	m.mu.RLock()
	defer m.mu.RUnlock()
	if e, ok := m.byCred[n]; ok && e != nil {
		return e.EID
	}
	if e, ok := m.susp[n]; ok && e != nil {
		return e.EID
	}
	return 0
}

// Dims 供 agent 发 map_info。
func (m *Map) Dims() (uint16, uint16, string, bool) {
	mp := m.spec.Get().MapByKey(m.Key)
	if mp == nil {
		return uint16(m.W), uint16(m.H), "grassland", false
	}
	return uint16(mp.W), uint16(mp.H), mp.Biome, mp.Safe
}

// selfUpdate 组装增量包；free=0 表示本次无加点变化也照发（客户端按 0 合并）。
func (e *Entity) selfUpdate(free uint16) *gen.SelfUpdate {
	ch := e.char
	return &gen.SelfUpdate{
		Hp: uint16(e.HP), Mp: uint16(e.MP),
		Exp: uint32(ch.Exp), NextExp: uint32(ch.nextExp),
		Level: uint16(e.Level), Free: free, Gold: uint32(ch.Gold),
		AtkMs: uint16(ch.atkMS),
		Pk:    uint16(ch.Pk),
	}
}
