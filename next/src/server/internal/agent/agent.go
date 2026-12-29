// Package agent 每连接一个 session：TLV 帧循环 + 状态机 + world 命令转发
// （服务端详细设计 §6 握手/会话）。M1 范围：hello/ping/char_enter/move_intent/action/stat_alloc/gm_cmd。
package agent

import (
	"bufio"
	"errors"
	"fmt"
	"log"
	"math"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"reliquia/server/internal/account"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/gen"
	"reliquia/server/internal/tlv"
	"reliquia/server/internal/world"
)

type state int

const (
	stConnected state = iota // 已连，等 hello
	stHello                  // P6 B1：协议协商 OK，账号模式下等 register/login
	stAuth                   // 凭证 OK（或开发放行），可 char_enter
	stInWorld                // 已入图，处理移动/动作
)

var sessSeq atomic.Uint32

// Options P6 连接治理与身份校验开关（内测上线计划 §7 切口 3/4 + §3 B1）。
// 零值 = 开发期行为：无账号表、不判死，老/smoke 链路不受影响。
type Options struct {
	AllowGM bool
	// GMAccounts 非空 = GM 白名单（昵称规范化后比对）；空 = AllowGM 打开即全员可用（开发期）。
	GMAccounts []string
	// Accounts 账号表（-accounts 指向 JSON 文件）。nil = 开发放行：hello 后直接 char_enter。
	Accounts *account.Store
	// InviteCodes P6 C4：内测邀请码白名单。非空 = register 必须带其中一个码（err43 拒）；
	// 空 = 不启用（开发期/自测链路行为不变）。只挡注册，已建账号登录不受影响。
	InviteCodes []string
	// Online 同账号在线表（顶号用）。nil = 不做顶号（单测里逐个用例显式开启）。
	Online *OnlineRegistry
	// TopLogin true = 同账号二次进场踢旧端（B1 判据）。需要 Accounts+Online 同时在场。
	TopLogin     bool
	StrictAuth   bool          // Accounts==nil 时仍生效：cred 为空 / 角色名≠cred → err8 断连
	IdleTimeout  time.Duration // 进场/认证态无帧上限，超时判死释放半开连接（0=不判）
	HelloTimeout time.Duration // 连上后未发 hello 的上限（0=用 IdleTimeout）
	BuildVer     string        // P6 B0：-ldflags 注入的构建号，welcome 下发给客户端显示

	// ---- P6 B5 版本闸门（零值 = 不校验，开发期与既有单测行为不变）----
	// RequireDigest true = hello.spec_digest 非空且与本进程 dataspec 摘要不符 → redirect_update + 断连。
	// 空摘要的老包（robot/冒烟/掌机固件）不受影响，避免自测链路被自己锁死。
	RequireDigest bool
	// RequireAsset true = hello.asset_ver 非空且 != AssetVer → 同上。
	RequireAsset bool
	// AssetVer 服务端当前资源包版本（-asset-ver），welcome 回显 + 闸门比对基准。
	AssetVer string
	// UpdateURL 更新指引地址（-update-url），随 redirect_update 下发；空=只给文案。
	UpdateURL string
	// PublicAddr P6 C0-2：公告给玩家的地址（-public-addr），随 welcome.srv_addr 下发。
	// 客户端只把它显示在 F6 上用于报障，绝不拿它改连接目标——内网部署时它可能是公网域名，
	// 机器狗/局域网客户端解析不了，"服务器说连这个"≠"我能连这个"。
	PublicAddr string

	// ---- P6 B2 连接治理（零值 = 不限流，保持开发期与既有单测行为）----
	// MaxConns 连接数上限（gate 侧使用；<=0 = gate.DefaultMaxConns）。
	MaxConns int
	// RatePerSec/RateBurst 每连接入站总量令牌桶（默认建议 40/80）。RatePerSec<=0 = 关闭限流。
	RatePerSec float64
	RateBurst  int
	// ChatPerSec / MovePerSec 小门：聊天与移动各有独立桶，防止"刷屏挤掉战斗指令"。
	ChatPerSec float64
	MovePerSec float64
	// RatePunish 同一 RatePunishWindow 内被丢帧达到该次数 → 断连（先丢后断）。0 = 只丢不断。
	RatePunish       int
	RatePunishWindow time.Duration // 0 = 60s
	// MaxUnknown 单连接未知/伪装 msgID 达到该次数即断连（0 = 32）。
	MaxUnknown int
	// SlowDropLimit C3 慢客户端判死：下行出站队列满、Send 累计丢弃达到该帧数 → 主动断连。
	// 判据换算：20Hz × 2~3 帧/拍 ≈ 40~60 帧/秒，8192 ≈ 两分钟全丢——正常抖动（GC/切图）
	// 远够不着，真·卡死不读的端则必须被摘，否则它占着一个坑还让 actor 白编码。0 = 默认 8192。
	SlowDropLimit int
	// AuthMaxFails 单连接认证失败（口令错/账号不存在）达到该次数即断连（0 = 12）。
	// 客户端首连"login→err27→register"会占 1 次，正常端远碰不到上限。
	AuthMaxFails int

	gmSet map[string]bool // GMAccounts 规范化缓存（New 里建）
}

// OnlineRegistry P6 B1 顶号：同账号（规范化 cred）只允许一个在线 Session。
// 键用账号名而非连接：跳图/重连都会换 Session 对象，注册表才是唯一真相。
type OnlineRegistry struct {
	mu sync.Mutex
	m  map[string]*Session
}

func NewOnlineRegistry() *OnlineRegistry { return &OnlineRegistry{m: map[string]*Session{}} }

// take 登记并返回该账号的旧 Session（无则 nil；自己重复进场返回 nil）。
func (r *OnlineRegistry) take(cred string, s *Session) *Session {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	prev := r.m[cred]
	if prev == s {
		return nil
	}
	r.m[cred] = s
	return prev
}

func (r *OnlineRegistry) drop(cred string, s *Session) {
	if r == nil || cred == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.m[cred] == s {
		delete(r.m, cred)
	}
}

// Count 当前在线账号数（B4 指标行用）。
func (r *OnlineRegistry) Count() int {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.m)
}

// Kick P6 C4 封禁：把在线的指定账号按 reason 踢下线（GM ban 的钩子从 main 调进来）。
// 复用顶号的 kick 路径：挂起实体（进度落盘）→ 摘在线表 → 发 kick 帧 → gracefulFIN，
// 审计自动落一条 kind=kick reason=3。返回是否真的踢到了人（不在线=false，不算错）。
func (r *OnlineRegistry) Kick(cred string, reason uint8, text string) bool {
	if r == nil {
		return false
	}
	n := account.NormName(cred)
	if n == "" {
		return false
	}
	r.mu.Lock()
	s := r.m[n]
	r.mu.Unlock()
	if s == nil {
		return false
	}
	s.kick(reason, text, 0)
	return true
}

// Session 一条客户端连接。
type Session struct {
	ID           uint32
	conn         net.Conn
	bw           *bufio.Writer
	mu           sync.Mutex // 保护写（world tick goroutine 与读循环都会发帧）
	st           state
	spec         *dataspec.Store
	mgr          *world.Manager // P2 多图路由
	mapMu        sync.RWMutex   // P2：跳图（SetMap）与读循环并发
	map_         *world.Map
	cred         string        // P2：进场角色名（SUSPENDED 接管键）
	helloCred    string        // P6：hello 时的登录凭证（开发模式的名称绑定）
	authName     string        // P6 B1：register/login 通过的账号名（规范化）
	clientVer    string        // P6 B0：hello.ver（旧包排查用，日志留痕）
	clientAsset  string        // P6 B5：hello.asset_ver（包内资源版本；空=老包/开发包）
	clientDigest string        // P6 B5：hello.spec_digest（客户端烘焙的数值表摘要；空=同上）
	eid          atomic.Uint32 // P2：跳图后由 world 侧 SetEID 更新（读循环并发）
	inWorld      atomic.Bool   // P6 B1：跨 goroutine 可见的"在场"位（顶号用；st 仅本端读循环读写）
	suspended    atomic.Bool   // P6 B1：顶号已同步挂起 → 自己的 Close 不再重复 Suspend
	finDone      atomic.Bool   // P6 C0-5：gracefulFIN 只做一次（farewell 与 Serve 收尾可能同一条连接都走到）
	serveDone    chan struct{} // P6 C4：Serve 退出即关（满员排队时 world 靠它即时退队，不留幽灵）
	// C3 出站队列：actor 的 Send **永不碰 TCP**（200 人压测血案：慢客户端把 broadcastSync
	// 卡成整图冻结，royalia 实测单拍 7.4s）。Send 非阻塞入队；writerLoop 专管写与写死判定。
	outCh     chan []byte   // 已组帧字节（cap 512）
	outQuit   chan struct{} // Serve 退出关闭，唤醒 writerLoop
	outDrops  atomic.Uint64 // 队列满被丢帧计数（/stats 与判死用）
	slowFired atomic.Bool   // 慢客户端判死只发一次
	tier      uint8
	platform  uint8
	opts      Options
	log       *log.Logger
	lastSeen  atomic.Int64 // unix ms，心跳判死用
	onDone    func()       // P6 B2：连接结束回调（gate 用它维护连接数）
	rbf       [gateN]bucket
	dw        [gateN]dropWatch
	cnt       connStats        // P6 B2：限流/畸形帧计数（读循环单线程访问，无需原子）
	noise     map[string]int64 // P6 B2：本连接的告警节流表（同上，只读循环碰）
}

// New 包装连接并启动读循环；断线自动挂起（SUSPENDED），close 不再直接离场。
// onDone 可为 nil；非 nil 时在 Serve 退出时调用一次（连接数归还）。
func New(c net.Conn, spec *dataspec.Store, mgr *world.Manager, opts Options, logger *log.Logger, onDone func()) *Session {
	s := &Session{
		ID: sessSeq.Add(1), conn: c, bw: bufio.NewWriter(c),
		spec: spec, mgr: mgr, map_: mgr.Default(), opts: opts, log: logger, onDone: onDone, serveDone: make(chan struct{}),
		outCh: make(chan []byte, 512), outQuit: make(chan struct{}),
	}
	if s.opts.SlowDropLimit <= 0 {
		s.opts.SlowDropLimit = 8192 // ≈2 分钟全丢（40~60 帧/s），GC/切图级抖动够不着
	}
	go s.writerLoop() // C3：actor 永不碰 TCP，写全在这条协程
	if len(opts.GMAccounts) > 0 {
		s.opts.gmSet = make(map[string]bool, len(opts.GMAccounts))
		for _, n := range opts.GMAccounts {
			if k := account.NormName(n); k != "" {
				s.opts.gmSet[k] = true
			}
		}
	}
	// P6 B2 限流桶：主门按配置，小门缺省给"主门的 1/3 / 1/2"，burst 至少够两次点击。
	s.rbf[gateMain] = newBucket(opts.RatePerSec, opts.RateBurst)
	chat := opts.ChatPerSec
	if chat <= 0 {
		chat = 0 // 未配置 = 不设小门（由主门兜）
	}
	s.rbf[gateChat] = newBucket(chat, int(math.Max(4, chat*2)))
	mv := opts.MovePerSec
	s.rbf[gateMove] = newBucket(mv, int(math.Max(16, mv*2)))
	win := opts.RatePunishWindow
	if win <= 0 {
		win = time.Minute
	}
	for i := range s.dw {
		s.dw[i] = dropWatch{window: win, limit: opts.RatePunish}
	}
	if s.opts.MaxUnknown <= 0 {
		s.opts.MaxUnknown = 32
	}
	if s.opts.AuthMaxFails <= 0 {
		s.opts.AuthMaxFails = 12
	}
	s.lastSeen.Store(time.Now().UnixMilli())
	return s
}

// cur 取当前所在图（跳图后随实体迁移）。
func (s *Session) cur() *world.Map {
	s.mapMu.RLock()
	defer s.mapMu.RUnlock()
	return s.map_
}

// SetMap 实现 world.Sink：跳图迁移后更新路由指针。
func (s *Session) SetMap(m *world.Map) {
	if m == nil {
		return
	}
	s.mapMu.Lock()
	s.map_ = m
	s.mapMu.Unlock()
}

// SetEID 实现 world.Sink：跳图后实体在新图命名空间重分配 EID。
func (s *Session) SetEID(eid uint32) { s.eid.Store(eid) }

// Serve 阻塞运行帧循环，返回即连接结束。
// P6 心跳判死：每帧前按当前状态设读超时（未 hello 用 HelloTimeout，否则 IdleTimeout），
// 超时即退出 → Close() 走 SUSPENDED 托管，半开连接不再长期占坑。
// P6 B2：入站先过令牌桶（主门 + chat/move 小门），超限先丢后断；未知 msgID / 畸形 TLV 计数；
// dispatch 套 recover，坏帧引发的 panic 只杀这一条连接，不拖进程。
func (s *Session) Serve() {
	defer func() {
		close(s.serveDone) // P6 C4：先退队再归还连接数（排队中的 EnterPlayer 立刻收到取消）
		if d := s.outDrops.Load(); d > 0 {
			s.log.Printf("sess#%d 收尾：出站丢帧=%d（慢客户端判死=%v）", s.ID, d, s.slowFired.Load())
		}
		if s.onDone != nil {
			s.onDone()
		}
	}()
	// P6 C4 Go/No-Go：会话起止累计计数（/stats 断连率分子分母；顶号/Idle/正常断都算"结束"）。
	if s.mgr != nil {
		s.mgr.NoteSession(true)
		defer s.mgr.NoteSession(false)
	}
	// P6 B1：本端退出即摘在线表（顶号路径已提前摘，幂等）。
	// **必须包一层闭包**：`defer r.drop(s.onlineKey(), s)` 的实参在 defer 语句执行时就算好了，
	// 那一刻 authName/helloCred 都还是空串 → drop("") 直接 early-return，在线表只增不减。
	// B6 取证实测：/stats 显示 online=10 而 conns=1（10 个早断的 robot 账号全留在表里），
	// 指标虚高还会让顶号去 kick 一条早已销毁的旧 Session。
	defer func() { s.opts.Online.drop(s.onlineKey(), s) }()
	defer s.Close()
	defer close(s.outQuit) // C3（LIFO：先于 s.Close 执行）：停出站写手，再关连接，防写手往半关口上空转
	for {
		if d := s.idleWindow(); d > 0 {
			s.conn.SetReadDeadline(time.Now().Add(d))
		}
		msgID, _, seq, body, err := tlv.ReadFrame(s.conn)
		if err != nil {
			if isTimeout(err) {
				s.log.Printf("sess#%d idle timeout（静默 %v，state=%d）→ 判死",
					s.ID, time.Since(time.UnixMilli(s.lastSeen.Load())), s.st)
			}
			return
		}
		now := time.Now()
		s.lastSeen.Store(now.UnixMilli())
		s.cnt.recv++
		if !gen.IsC2S(msgID) {
			s.cnt.unknown++
			if s.noteBad(fmt.Sprintf("未知/下行 msgID 0x%04x", msgID)) {
				return
			}
			continue
		}
		if len(body) > 0 && tlv.Check(body) != nil {
			s.cnt.bad++
			if s.noteBad(fmt.Sprintf("TLV 体畸形 id=0x%04x len=%d", msgID, len(body))) {
				return
			}
			continue
		}
		if g := frameGate(msgID); !s.admit(g, now) {
			s.cnt.dropped[g]++
			total := s.cnt.dropped[gateMain] + s.cnt.dropped[gateChat] + s.cnt.dropped[gateMove]
			s.logThrottled("drop",
				"sess#%d 限流丢帧 gate=%s id=%s 累计丢=%d %s", s.ID, gateName[g], gen.Name(msgID), total, s.cnt)
			if s.overPunish(g, msgID, now) {
				return // 已在 overPunish 里发过 err32
			}
			continue
		}
		if err := s.safeDispatch(msgID, seq, body); err != nil {
			if _, fatal := err.(errReject); fatal {
				// P6 C0-5：所有"拒绝即断连"的出口都在这一处收尾（reject / auth budget /
				// rejectUpdate / panic 隔离都返回 errReject），散在各Handler 里修一定漏。
				// 不做这件事的后果是实测过的：注销那句 err8 与 FIN 贴着发出去，
				// 客户端在同一次 poll() 里同时看到"数据 + 末尾"，那帧就永久读不回来了。
				s.gracefulFIN()
				return // 认证拒绝/panic 隔离：断连，不进托管
			}
			s.sendErr(gen.ErrProto, err.Error()) // 协议层通用错误码 2
		}
	}
}

// frameGate 帧走哪道门：移动/聊天各管自己，其余算总量门。
func frameGate(msgID uint16) int {
	switch msgID {
	case gen.MsgChat:
		return gateChat
	case gen.MsgMoveIntent:
		return gateMove
	default:
		return gateMain
	}
}

// admit 过桶（主门永远参与：小门只挡自己那一类，挡不住换着类型刷）。
func (s *Session) admit(g int, now time.Time) bool {
	if g != gateMain && !s.rbf[gateMain].allow(now) {
		return false
	}
	return s.rbf[g].allow(now)
}

// overPunish 先丢后断：窗口内第 N 次丢弃 → 发 err32 并断连（返回 true 让 Serve 退出）。
func (s *Session) overPunish(g int, msgID uint16, now time.Time) bool {
	if !s.dw[g].hit(now) {
		return false
	}
	s.log.Printf("sess#%d RATE 断连 gate=%s 窗口 %v 内丢 %d 次 %s",
		s.ID, gateName[g], s.dw[g].window, s.dw[g].n, s.cnt)
	s.farewell(gen.ErrRateLimited, "指令过于频繁（疑似脚本），本端已断开 60 秒后可重连")
	return true
}

// noteBad 畸形/未知帧：同样先计数后断（阈值 MaxUnknown，缺省 32）。返回 true = 该退。
func (s *Session) noteBad(why string) bool {
	n := s.cnt.unknown + s.cnt.bad
	s.logThrottled("bad",
		"sess#%d 畸形帧 %s 累计 unknown=%d bad=%d", s.ID, why, s.cnt.unknown, s.cnt.bad)
	if int(n) < s.opts.MaxUnknown {
		return false
	}
	s.log.Printf("sess#%d PROTO 断连 %s（累计 unknown=%d bad=%d）", s.ID, why, s.cnt.unknown, s.cnt.bad)
	s.farewell(gen.ErrProto, "协议数据异常（未知消息或帧过长），本端已断开")
	return true
}

// noteAuthFail P6 B2：认证失败（口令错 / 账号不存在）的统一出口。
// 两件事：① 日志按连接限流——真实事故是客户端 err28 热重发，30s 刷了 162 行同文案；
// ② 连续失败封顶（AuthMaxFails，缺省 12）后断连，堵住"一条连接无限试口令"的爆破面。
// 两类失败合并计数：换着昵称枚举也共享这条预算。返回 true = 该退（调用方 return）。
func (s *Session) noteAuthFail(why string) bool {
	s.cnt.authFail++
	n := s.cnt.authFail
	s.logThrottled("auth", "sess#%d 认证失败 %s 累计=%d 上限=%d", s.ID, why, n, s.opts.AuthMaxFails)
	if int(n) < s.opts.AuthMaxFails {
		return false
	}
	s.log.Printf("sess#%d AUTH 断连 认证失败 %d 次 %s %s", s.ID, n, why, s.cnt)
	s.farewell(gen.ErrRateLimited, "认证失败过多，本端已断开（请核对昵称与口令）")
	return true
}

// safeDispatch 每连接 panic 隔离：坏帧炸出来的 panic 只断这一条连接，进程继续服务别人。
func (s *Session) safeDispatch(msgID uint16, seq uint16, body []byte) (err error) {
	defer func() {
		if r := recover(); r != nil {
			s.cnt.panics++
			s.log.Printf("sess#%d PANIC recovered id=0x%04x name=%s（第 %d 次）: %v",
				s.ID, msgID, gen.Name(msgID), s.cnt.panics, r)
			s.sendErr(gen.ErrProto, "服务端处理该消息时异常，本端已断开（请把现象 /report 给我们）")
			err = errReject(fmt.Sprintf("recovered panic: %v", r))
		}
	}()
	// panicHookForTest 仅同包用例注入，用来证明 recover 真的兜住了（生产恒 nil）。
	if panicHookForTest != nil && panicHookForTest(msgID) {
		panic("test hook: forced dispatch panic")
	}
	return s.dispatch(msgID, seq, body)
}

// panicHookForTest 仅供同包单测验证"每连接 panic 不外溢到进程"（见 b2_panic_test.go）。
var panicHookForTest func(msgID uint16) bool

// Platform 只读访问器（B4 指标行按端分类统计在线）。
func (s *Session) Platform() uint8 { return s.platform }

// idleWindow 当前状态允许的静默上限（0=不判死）。
func (s *Session) idleWindow() time.Duration {
	if s.st == stConnected {
		if s.opts.HelloTimeout > 0 {
			return s.opts.HelloTimeout
		}
	}
	return s.opts.IdleTimeout
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// Close 幂等清理：进场态转入 SUSPENDED 托管（60s 可接管），否则关连接。
// P6 B1：顶号路径已由 kick() 同步挂起并落盘，这里不重复 Suspend（否则新端接管的是空位）。
func (s *Session) Close() {
	if s.st == stInWorld && s.eid.Load() != 0 && !s.suspended.Swap(false) {
		s.cur().Suspend(s.eid.Load())
	}
	s.st = stConnected
	s.inWorld.Store(false)
	s.conn.Close()
}

// kick P6 B1 顶号：给旧端发 0x8003 并同步挂起其实体（落盘 + 保留 EID），再断连。
// 只读旧端的原子字段（inWorld/eid/map_），不碰它的状态机变量——状态迁移仍由它自己的读循环完成。
func (s *Session) kick(reason uint8, text string, bySess uint32) {
	if s.inWorld.Load() && s.eid.Load() != 0 {
		if m := s.cur(); m != nil {
			m.SuspendSync(s.eid.Load()) // 等 actor 真挂起，新端 Enter 才命中接管位
			s.suspended.Store(true)
		}
	}
	s.opts.Online.drop(s.onlineKey(), s)
	s.writeFrame(gen.MsgKick, 0, 0, mustEncode(&gen.Kick{Reason: reason, Text: text}))
	s.log.Printf("sess#%d KICK reason=%d name=%q by=sess#%d", s.ID, reason, s.onlineKey(), bySess)
	s.mgr.Audit().Ev("kick", s.onlineKey(), map[string]any{
		"reason": reason, "self": s.ID, "by": bySess, "ver": s.clientVer,
	})
	// P6 C0-5：这里以前是"写完 kick 帧直接 Close"——那句顶号原因十有八九到不了旧端
	// （未确认数据 + closesocket = RST 连带丢帧），玩家只看见"莫名掉线"。
	// 代价是新端登录多等 80ms：换机顶号本来就是低频动作，宁可慢这一下也别让人瞎猜。
	s.gracefulFIN()
	s.conn.Close() // 旧端读循环随即退出 → Close 走"已挂起"分支
}

// Send 实现 world.Sink：编码组帧后**非阻塞入队**，由 writerLoop 专写。
// 为什么必须异步（C3·200 人压测血案）：broadcastSync 在 map actor 里逐个 observer 调 Send，
// 旧实现同步写 TCP——一条窗口打满的慢连接能把 actor 卡到 2s/帧，实测整图单拍冻结 7.4s，
// 全图玩家一起卡顿。actor 从此永不碰 TCP：队列满就丢帧（entity_sync 是覆盖式状态，
// 丢旧帧无损终局），丢满 SlowDropLimit 判死这条连接。
func (s *Session) Send(msgID uint16, body []byte) {
	frame, err := tlv.AppendFrame(nil, msgID, 0, 0, body)
	if err != nil {
		return
	}
	select {
	case s.outCh <- frame:
	default:
		n := s.outDrops.Add(1)
		if n >= uint64(s.opts.SlowDropLimit) && s.slowFired.CompareAndSwap(false, true) {
			s.log.Printf("sess#%d 慢客户端判死：出站队列持续打满，累计丢帧=%d → 主动断连（保护 map actor）", s.ID, n)
			_ = s.conn.Close() // 读循环随之退出 → 走正常 Close 收尾（挂起/落盘都在）
		}
	}
}

// writerLoop 下行写专职协程（New 里随连接启动，Serve 退出时随 outQuit 收工）。
// 写失败=对端已死或慢到写不进：停写退场，让"队列打满→丢帧→判死"接管善后，
// 不在这里重试也不在这里关连接（关连接统一由 Serve/Close 路径做，防双收尾）。
func (s *Session) writerLoop() {
	for {
		select {
		case f := <-s.outCh:
			s.mu.Lock()
			_ = s.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			_, err := s.conn.Write(f)
			s.mu.Unlock()
			if err != nil {
				return
			}
		case <-s.outQuit:
			return
		}
	}
}

// Tier / Platform 实现 world.Sink。
func (s *Session) Tier() uint8 { return s.tier }

// ---------- 分发 ----------

func (s *Session) dispatch(msgID uint16, seq uint16, body []byte) error {
	switch msgID {
	case gen.MsgHello:
		return s.onHello(body)
	case gen.MsgPing:
		var p gen.Ping
		p.DecodeBody(body)
		s.writeFrame(gen.MsgPong, 0, seq, mustEncode(&gen.Pong{T: p.T, SrvTick: s.cur().Tick()}))
		return nil
	case gen.MsgCharEnter:
		if s.st != stAuth {
			if s.st == stHello {
				s.sendErr(gen.ErrAuthNeeded, "请先登录（register/login）再进入游戏")
				return nil
			}
			return errState("char_enter before hello")
		}
		return s.onCharEnter(body)
	case gen.MsgRegister: // P6 B1
		return s.onRegister(body)
	case gen.MsgLogin: // P6 B1
		return s.onLogin(body)
	case gen.MsgPasswd: // P6 C0-5：改口令（要旧口令，任何已认证态都可发起）
		return s.onPasswd(body)
	case gen.MsgCloseAccount: // P6 C0-5：注销（口令 + 打字确认串）
		return s.onCloseAccount(body)
	case gen.MsgMoveIntent:
		if s.st != stInWorld {
			return errState("move_intent before enter")
		}
		var mv gen.MoveIntent
		mv.DecodeBody(body)
		s.cur().Move(s.eid.Load(), mv.Dir)
		return nil
	case gen.MsgAction:
		if s.st != stInWorld {
			return errState("action before enter")
		}
		var a gen.Action
		a.DecodeBody(body)
		s.cur().Action(s.eid.Load(), a.Act, a.Target, a.Skill)
		return nil
	case gen.MsgStatAlloc:
		if s.st != stInWorld {
			return errState("stat_alloc before enter")
		}
		var sa gen.StatAlloc
		sa.DecodeBody(body)
		s.cur().Alloc(s.eid.Load(), sa.Axis, sa.Points)
		return nil
	case gen.MsgBagOp:
		if s.st != stInWorld {
			return errState("bag_op before enter")
		}
		var bo gen.BagOp
		bo.DecodeBody(body)
		s.cur().BagOp(s.eid.Load(), bo.Op, bo.BagSlot, bo.EquipSlot)
		return nil
	case gen.MsgNpcTalk:
		if s.st != stInWorld {
			return errState("npc_talk before enter")
		}
		var nt gen.NpcTalk
		nt.DecodeBody(body)
		s.cur().NpcTalk(s.eid.Load(), nt.Eid)
		return nil
	case gen.MsgShopBuy:
		if s.st != stInWorld {
			return errState("shop_buy before enter")
		}
		var sb gen.ShopBuy
		sb.DecodeBody(body)
		s.cur().ShopBuy(s.eid.Load(), sb.ItemId, sb.Qty)
		return nil
	case gen.MsgShopSell:
		if s.st != stInWorld {
			return errState("shop_sell before enter")
		}
		var ss gen.ShopSell
		ss.DecodeBody(body)
		s.cur().ShopSell(s.eid.Load(), ss.BagSlot)
		return nil
	case gen.MsgEnhanceOp:
		if s.st != stInWorld {
			return errState("enhance_op before enter")
		}
		var en gen.EnhanceOp
		en.DecodeBody(body)
		s.cur().EnhanceOp(s.eid.Load(), en.NpcEid, en.BagSlot)
		return nil
	case gen.MsgRepairOp: // P6 B6-3：铁匠修理（NPC/距离/计价都在 world actor 内复核）
		if s.st != stInWorld {
			return errState("repair_op before enter")
		}
		var rp gen.RepairOp
		rp.DecodeBody(body)
		s.cur().RepairOp(s.eid.Load(), rp.NpcEid, rp.Scope, rp.Zone, rp.Slot)
		return nil
	case gen.MsgMixOp: // P6 B6-5：翅膀合成（配方/材料/概率都在 world actor 内裁决，客户端只点名代数与关键件格）
		if s.st != stInWorld {
			return errState("mix_op before enter")
		}
		var mx gen.MixOp
		mx.DecodeBody(body)
		s.cur().MixOp(s.eid.Load(), mx.NpcEid, mx.Gen, mx.KeySlot)
		return nil
	case gen.MsgMapJump: // P2：走传送口（校验/迁移在旧图 actor 内完成）
		if s.st != stInWorld {
			return errState("map_jump before enter")
		}
		var mj gen.MapJump
		mj.DecodeBody(body)
		s.cur().JumpReq(s.eid.Load(), mj.PortalEid)
		return nil
	case gen.MsgJobOp: // P2：转职三表（1=接受 2=交付 3=查询）
		if s.st != stInWorld {
			return errState("job_op before enter")
		}
		var jo gen.JobOp
		jo.DecodeBody(body)
		s.cur().JobOp(s.eid.Load(), jo.Op, jo.Stage)
		return nil
	case gen.MsgChat: // P3：聊天（1=附近 2=世界）
		if s.st != stInWorld {
			return errState("chat before enter")
		}
		var ct gen.Chat
		ct.DecodeBody(body)
		s.cur().Chat(s.eid.Load(), ct.Channel, ct.Text)
		return nil
	case gen.MsgPartyOp: // P3：组队（1创建 2邀请 3接受 4拒绝 5离开 6查询）
		if s.st != stInWorld {
			return errState("party_op before enter")
		}
		var po gen.PartyOp
		po.DecodeBody(body)
		s.cur().PartyOp(s.eid.Load(), po.Op, po.Target)
		return nil
	case gen.MsgGmCmd:
		var g gen.GmCmd
		g.DecodeBody(body)
		if !s.opts.AllowGM {
			s.sendErr(gen.ErrGMDisabled, "gm disabled")
			return nil
		}
		// P6 B1：-gm-accounts 白名单（空=全员，开发期行为）。非白名单也留审计行，便于追"谁在试"。
		if len(s.opts.gmSet) > 0 && !s.opts.gmSet[account.NormName(s.gmKey())] {
			s.log.Printf("AUDIT sess#%d gm-denied who=%q cmd=%q", s.ID, s.gmKey(), g.Cmd)
			s.mgr.Audit().Ev("gm_denied", s.gmKey(), map[string]any{"cmd": g.Cmd, "sess": s.ID})
			s.sendErr(gen.ErrGMDisabled, "该账号不在 GM 白名单（-gm-accounts）")
			return nil
		}
		if s.st != stInWorld {
			return errState("gm before enter")
		}
		s.log.Printf("AUDIT sess#%d gm who=%q cmd=%q", s.ID, s.gmKey(), g.Cmd)
		s.mgr.Audit().Ev("gm", s.gmKey(), map[string]any{"cmd": g.Cmd, "sess": s.ID, "eid": s.eid.Load()})
		s.cur().GM(s.eid.Load(), g.Cmd)
		return nil
	default:
		return errState("unknown msg")
	}
}

func (s *Session) onHello(body []byte) error {
	if s.st != stConnected {
		return errState("duplicate hello")
	}
	var h gen.Hello
	h.DecodeBody(body)
	if h.ProtoVer != uint16(gen.ProtoVer) {
		// err1 保留（老客户端只认这一条），另发 0x8005 给认得的端更新地址。
		return s.rejectUpdate(1, gen.ErrProtoVer,
			fmt.Sprintf("协议版本不符（客户端 %d / 服务端 %d），请更新客户端", h.ProtoVer, gen.ProtoVer))
	}
	s.platform, s.tier = h.Platform, h.Tier
	s.clientVer = strings.TrimSpace(h.Ver)
	s.clientAsset = strings.TrimSpace(h.AssetVer)
	s.clientDigest = strings.ToLower(strings.TrimSpace(h.SpecDigest))
	s.helloCred = strings.ToLower(strings.TrimSpace(h.Cred))
	if err := s.versionGate(); err != nil {
		return err
	}
	if s.opts.Accounts != nil {
		// P6 B1 账号模式：hello 只做协议协商，凭证一律走 register/login。
		// 旧客户端（无 register/login）会在 char_enter 收到 err9，而不是被静默放行。
		if h.Token != "" {
			s.log.Printf("sess#%d hello 带了旧版自报 token（账号模式下忽略）cred=%q", s.ID, h.Cred)
		}
		s.st = stHello
		s.writeFrame(gen.MsgWelcome, 0, 0, mustEncode(s.welcome(1)))
		s.log.Printf("sess#%d hello platform=%d tier=%d cred=%q mode=accounts client_ver=%q asset=%q digest=%q",
			s.ID, h.Platform, h.Tier, h.Cred, s.clientVer, s.clientAsset, s.clientDigest)
		return nil
	}
	// 开发模式（无账号表）：保留 P6 切口 3 的名称绑定，防"随手连就写别人档"。
	if s.opts.StrictAuth && s.helloCred == "" {
		return s.reject(gen.ErrAuthFailed, "缺少登录凭证（hello.cred 为空），已拒绝")
	}
	s.st = stAuth
	s.writeFrame(gen.MsgWelcome, 0, 0, mustEncode(s.welcome(0)))
	s.log.Printf("sess#%d hello platform=%d tier=%d cred=%q strict=%v client_ver=%q asset=%q digest=%q",
		s.ID, h.Platform, h.Tier, h.Cred, s.opts.StrictAuth, s.clientVer, s.clientAsset, s.clientDigest)
	return nil
}

// versionGate P6 B5 数值表/资源闸门。为什么值得在 hello 就断：这两样不符时客户端算出的伤害、
// 掉落、贴图都跟服务端不一致，放它进世界只会产出"看着能玩其实全错"的存档（B3 审计还查不出原因）。
// 空值一律放行：开发包（build_info 未烘焙）、robot、冒烟、掌机固件都不带这两个字段，
// 关死会把自测链路一起锁死——所以闸门默认关，内测服用 -strict-digest/-strict-asset 打开。
func (s *Session) versionGate() error {
	wantDigest := strings.ToLower(strings.TrimSpace(s.spec.Get().Digest))
	if s.opts.RequireDigest && s.clientDigest != "" && s.clientDigest != wantDigest {
		return s.rejectUpdate(2, gen.ErrUpdateNeeded,
			fmt.Sprintf("数值表版本不符（服务器 %s / 客户端 %s），请更新客户端", wantDigest, s.clientDigest))
	}
	if s.opts.RequireAsset && s.clientAsset != "" && s.opts.AssetVer != "" && s.clientAsset != s.opts.AssetVer {
		return s.rejectUpdate(3, gen.ErrUpdateNeeded,
			fmt.Sprintf("资源包版本不符（服务器 %s / 客户端 %s），请更新客户端", s.opts.AssetVer, s.clientAsset))
	}
	return nil
}

// rejectUpdate 明确拒绝旧包：先发 redirect_update（去哪更新），再走 farewell。
// 为什么不用 reject：reject 只发 error 帧，而 Windows 上"本地还有未读数据就 Close"会发 RST，
// 刚写的帧一起被丢（B2 教训）——这里连发两帧，少一帧玩家就只看到"莫名掉线"。
func (s *Session) rejectUpdate(reason uint8, code uint16, detail string) error {
	s.writeFrame(gen.MsgRedirectUpdate, 0, 0, mustEncode(&gen.RedirectUpdate{
		Reason: reason, ManifestUrl: s.opts.UpdateURL, Detail: detail}))
	s.log.Printf("sess#%d REJECT 版本闸门 reason=%d %s client_ver=%q asset=%q digest=%q",
		s.ID, reason, detail, s.clientVer, s.clientAsset, s.clientDigest)
	if s.mgr != nil {
		s.mgr.Audit().Ev("update", s.helloCred, map[string]any{
			"sess": s.ID, "reason": reason, "client_ver": s.clientVer,
			"asset_ver": s.clientAsset, "spec_digest": s.clientDigest,
		})
	}
	s.farewell(code, detail)
	return errReject(detail)
}

// welcome 组装 S2C welcome。token 字段自 B1 起恒空（凭证改由 auth_ok 下发）。
// asset_ver 自 B5 起取 -asset-ver（导出脚本算的资源指纹），不再硬编码 "m0"。
func (s *Session) welcome(authMode uint8) *gen.Welcome {
	return &gen.Welcome{
		Session:    s.ID,
		SrvTick:    s.cur().Tick(),
		SpecDigest: s.spec.Get().Digest,
		AssetVer:   s.opts.AssetVer,
		UpdateUrl:  s.opts.UpdateURL,
		BuildVer:   s.opts.BuildVer,
		AuthMode:   authMode,
		SrvAddr:    s.opts.PublicAddr,
	}
}

// onlineKey 在线表/顶号键：账号名优先，退回 hello.cred（开发模式无账号表时）。
func (s *Session) onlineKey() string {
	if s.authName != "" {
		return s.authName
	}
	return s.helloCred
}

// gmKey GM 审计/白名单身份：已登录账号名，否则 hello.cred。
func (s *Session) gmKey() string { return s.onlineKey() }

// ---------- P6 B1 注册 / 登录 ----------

func (s *Session) onRegister(body []byte) error {
	if s.opts.Accounts == nil {
		s.sendErr(gen.ErrAuthNeeded, "服务端未启用账号表（开发模式直接 char_enter）")
		return nil
	}
	if s.st != stHello {
		return errState("register after auth")
	}
	var rg gen.Register
	rg.DecodeBody(body)
	name := account.NormName(rg.Name)
	if name == "" {
		s.sendErr(gen.ErrBadName, "昵称不合法：2~16 个字母/数字/下划线（不含符号）")
		return nil
	}
	// P6 C4 白名单闸门：先验码再建号——顺序反了会把没码的人也写进账号表（枚举+占坑）。
	if len(s.opts.InviteCodes) > 0 {
		ok := false
		for _, c := range s.opts.InviteCodes {
			if c != "" && c == rg.Invite {
				ok = true
				break
			}
		}
		if !ok {
			s.sendErr(gen.ErrInviteBad, "内测白名单：邀请码缺失或不对（向邀请你的人要一个）")
			return nil
		}
	}
	rec, err := s.opts.Accounts.Create(rg.Name, rg.Pass) // 原样昵称入库，Display 保留玩家大小写
	switch {
	case errors.Is(err, account.ErrExists):
		// 不区分"注册重名"与"已存在"，避免把库变成账号枚举接口
		s.sendErr(gen.ErrNameTaken, fmt.Sprintf("昵称 %q 已被占用，请直接登录", rg.Name))
		return nil
	case errors.Is(err, account.ErrBadShort):
		s.sendErr(gen.ErrBadPassword, fmt.Sprintf("口令太短（至少 %d 位）", 6))
		return nil
	case errors.Is(err, account.ErrBadName):
		s.sendErr(gen.ErrBadName, "昵称不合法：2~16 个字母/数字/下划线（不含符号）")
		return nil
	case err != nil:
		s.log.Printf("sess#%d register %q failed: %v", s.ID, rg.Name, err)
		s.sendErr(gen.ErrEnterDenied, "注册失败："+err.Error())
		return nil
	}
	s.authName = rec.Name
	s.st = stAuth
	s.writeFrame(gen.MsgAuthOk, 0, 0, mustEncode(&gen.AuthOk{
		Name: rec.Display, Token: rec.Token, TokenVer: rec.TokenVer, IsNew: 1}))
	s.log.Printf("sess#%d register ok name=%q token_ver=%d", s.ID, rec.Name, rec.TokenVer)
	return nil
}

func (s *Session) onLogin(body []byte) error {
	if s.opts.Accounts == nil {
		s.sendErr(gen.ErrAuthNeeded, "服务端未启用账号表（开发模式直接 char_enter）")
		return nil
	}
	if s.st != stHello {
		return errState("login after auth")
	}
	var lg gen.Login
	lg.DecodeBody(body)
	name := account.NormName(lg.Name)
	if name == "" {
		s.sendErr(gen.ErrBadName, "昵称不合法：2~16 个字母/数字/下划线（不含符号）")
		return nil
	}
	// 免密优先：token 命中即放行（不轮换，避免多端互踢）；否则走口令 + 轮换。
	if rec, ok := s.opts.Accounts.CheckToken(name, lg.Token); ok {
		s.finishLogin(rec, false)
		return nil
	}
	rec, err := s.opts.Accounts.CheckPass(name, lg.Pass)
	if errors.Is(err, account.ErrUnknown) {
		s.sendErr(gen.ErrAccountUnknown, fmt.Sprintf("没有账号 %q（可注册）", lg.Name))
		if s.noteAuthFail(fmt.Sprintf("login unknown-account name=%q", lg.Name)) {
			return errReject("auth budget")
		}
		return nil
	}
	if errors.Is(err, account.ErrBadPass) {
		// 与"不存在"给不同文案是有意取舍：内测客户端要靠它决定"该注册还是该重试"。
		// 枚举/爆破面由 B2 的每连接限流 + 认证失败封顶（AuthMaxFails）收口。
		// 日志由 noteAuthFail 统一按连接限流（老版本的每失败一行被客户端热重发刷过 162 行）。
		s.sendErr(gen.ErrBadPassword, "口令不正确")
		if s.noteAuthFail(fmt.Sprintf("login bad-password name=%q client_ver=%q", name, s.clientVer)) {
			return errReject("auth budget")
		}
		return nil
	}
	if err != nil {
		s.sendErr(gen.ErrEnterDenied, "登录失败："+err.Error())
		return nil
	}
	// P6 C4：封禁在轮换 token 之前拦——被 ban 挡下的登录不该动凭证。
	// 轮换会让客户端存着的旧 token 失效，解封后玩家还得多走一次口令认证；封禁只拦进门，不销毁凭证。
	if rec.Banned {
		s.finishLogin(rec, false) // 汇到 finishLogin 的 ban 分支统一发 err44
		return nil
	}
	rot, err := s.opts.Accounts.Rotate(name)
	if err != nil {
		s.sendErr(gen.ErrEnterDenied, "登录失败："+err.Error())
		return nil
	}
	s.finishLogin(rot, true)
	return nil
}

// finishLogin 认证成功：置状态 + 下发新 token（rotated=true 表示口令登录已轮换）。
func (s *Session) finishLogin(rec *account.Record, rotated bool) {
	// P6 C4 封禁：token 与口令两条路都汇到这一个点，在这查一次就够。
	// 不下发 auth_ok、不断连——err44 带人话回客户端（客户端会回首屏并停自动重连，
	// 重试自愈不了的事就别让它空转）。不轮换 token：封禁只拦进门，不销毁凭证，解封即恢复。
	if rec.Banned {
		s.sendErr(gen.ErrBanned, fmt.Sprintf("账号 %q 已被封禁（有误请用 /report 或社群联系管理员）", rec.Display))
		s.log.Printf("sess#%d login rejected: account %q banned", s.ID, rec.Name)
		return
	}
	s.authName = rec.Name
	s.st = stAuth
	s.writeFrame(gen.MsgAuthOk, 0, 0, mustEncode(&gen.AuthOk{
		Name: rec.Display, Token: rec.Token, TokenVer: rec.TokenVer, IsNew: 0}))
	s.log.Printf("sess#%d login ok name=%q rotated=%v token_ver=%d", s.ID, rec.Name, rotated, rec.TokenVer)
}

// ---------- P6 C0-5 账号自助：改口令 / 注销 ----------

// accountState 自助结果帧（不复用 auth_ok：那条在会话层等于"可以进场了"，
// 改密成功若走它，客户端会再发一次 char_enter，在世界的玩家被踢回出生点）。
func (s *Session) accountState(kind uint8, token string, ver uint32, text string) {
	s.writeFrame(gen.MsgAccountState, 0, 0, mustEncode(&gen.AccountState{
		Kind: kind, Token: token, TokenVer: ver, Text: text}))
}

// onPasswd 改口令：必须已认证，且**必须带旧口令**。免密（token）进来的会话同样要旧口令——
// 否则捡到一台没锁屏的机器就等于捡到账号，"自助改密"反而成了自助提权。
// 改完服务端强制轮换 token（ChangePass 里做）：其它端下次免密失败，只能拿新口令重登。
func (s *Session) onPasswd(body []byte) error {
	if s.opts.Accounts == nil {
		s.sendErr(gen.ErrAuthNeeded, "服务端未启用账号表（开发模式没有口令可改）")
		return nil
	}
	if s.st != stAuth && s.st != stInWorld {
		// 与 char_enter 同口径：未登录是"可纠正"的（发个能读的错），不该直接打断线；
		// 登录后再乱序才是状态机问题，留给 errState 断连。
		if s.st == stHello {
			s.sendErr(gen.ErrAuthNeeded, "请先登录（login）再改口令")
			return nil
		}
		return errState("passwd before login")
	}
	if s.authName == "" {
		return errState("passwd without auth")
	}
	var pw gen.Passwd
	pw.DecodeBody(body)
	rec, err := s.opts.Accounts.ChangePass(s.authName, pw.Old, pw.New)
	switch {
	case errors.Is(err, account.ErrBadPass):
		s.sendErr(gen.ErrBadPassword, "旧口令不正确，没有做任何修改")
		// 走认证失败预算：改密口 = 口令校验口，不计数就绕过了 B2 的爆破封顶
		if s.noteAuthFail(fmt.Sprintf("passwd wrong-old name=%q", s.authName)) {
			return errReject("auth budget")
		}
		return nil
	case errors.Is(err, account.ErrBadShort):
		s.sendErr(gen.ErrBadPassword, fmt.Sprintf("新口令太短（至少 %d 位）", 6))
		return nil
	case errors.Is(err, account.ErrSamePass):
		s.sendErr(gen.ErrBadPassword, "新口令与旧口令相同，这次什么都没改")
		return nil
	case errors.Is(err, account.ErrUnknown):
		s.sendErr(gen.ErrAccountUnknown, "账号不存在（可能已被注销）")
		return nil
	case err != nil:
		s.log.Printf("sess#%d passwd %q failed: %v", s.ID, s.authName, err)
		s.sendErr(gen.ErrEnterDenied, "改密失败："+err.Error())
		return nil
	}
	s.accountState(1, rec.Token, rec.TokenVer,
		fmt.Sprintf("口令已更新（第 %d 次轮换）。其它设备要重新用新口令登录。", rec.TokenVer))
	s.log.Printf("sess#%d PASSWD changed name=%q token_ver=%d", s.ID, rec.Name, rec.TokenVer)
	s.mgr.Audit().Ev("passwd", rec.Name, map[string]any{"token_ver": rec.TokenVer})
	return nil
}

// onCloseAccount 注销：口令 + 打字确认串（规范化后必须等于本账号名）。
// 两道确认不是仪式感：这是个删数据的按钮，误触的代价比"改不到密码"高得多。
// 顺序固定为「摘实体（含一次落盘）→ 删角色档 → 删账号记录 → 发帧 → 断连」：
// 先删档会被 actor 的收尾写回，表现成"注销成功但下次还能登进来"。
func (s *Session) onCloseAccount(body []byte) error {
	if s.opts.Accounts == nil {
		s.sendErr(gen.ErrAuthNeeded, "服务端未启用账号表（开发模式没有可注销的账号）")
		return nil
	}
	if s.st != stAuth && s.st != stInWorld {
		if s.st == stHello {
			s.sendErr(gen.ErrAuthNeeded, "请先登录（login）再注销账号")
			return nil
		}
		return errState("close_account before login")
	}
	if s.authName == "" {
		return errState("close_account without auth")
	}
	var ca gen.CloseAccount
	ca.DecodeBody(body)
	if account.NormName(ca.Word) != s.authName {
		// 不给"应该打什么"之外的信息：确认串本身就是防误触的那道闸
		s.sendErr(gen.ErrCloseConfirm, "确认串不对：请把要注销的账号名原样打一遍（这是删数据的操作）")
		return nil
	}
	if _, err := s.opts.Accounts.CheckPass(s.authName, ca.Pass); err != nil {
		if errors.Is(err, account.ErrBadPass) {
			s.sendErr(gen.ErrBadPassword, "口令不正确，账号没有注销")
			if s.noteAuthFail(fmt.Sprintf("close wrong-pass name=%q", s.authName)) {
				return errReject("auth budget")
			}
			return nil
		}
		s.sendErr(gen.ErrAccountUnknown, "账号不存在（可能已注销）")
		return nil
	}
	dropped, perr := s.mgr.PurgeChar(s.authName)
	if perr != nil {
		s.log.Printf("sess#%d close %q purge char failed: %v", s.ID, s.authName, perr)
		s.sendErr(gen.ErrEnterDenied, "注销失败：存档没能删除（"+perr.Error()+"），已保留账号")
		return nil
	}
	rec, err := s.opts.Accounts.Delete(s.authName)
	if err != nil {
		s.log.Printf("sess#%d close %q delete account failed: %v", s.ID, s.authName, err)
		s.sendErr(gen.ErrEnterDenied, "注销失败：账号记录没能删除（"+err.Error()+"）")
		return nil
	}
	// 状态先行：否则 Close() 会把一个已经没有存档的实体转入 SUSPENDED，白挂 60s
	s.st = stConnected
	s.inWorld.Store(false)
	s.suspended.Store(true)
	if s.opts.Online != nil {
		s.opts.Online.drop(s.onlineKey(), s)
	}
	s.accountState(2, "", 0, fmt.Sprintf("账号 %q 已注销（角色存档已删除，离场实体 %d 个）。", rec.Display, dropped))
	s.log.Printf("sess#%d CLOSE account name=%q chars_purged=1 dropped=%d", s.ID, rec.Name, dropped)
	s.mgr.Audit().Ev("close_account", rec.Name, map[string]any{"dropped": dropped, "token_ver": rec.TokenVer})
	return s.reject(gen.ErrAuthFailed, "账号已注销，本端不再自动重连")
}

// QueueWait P6 C4 满员排队保活：world.EnterPlayer 阻塞等待期间读循环不跑，
// 这里替它续 lastSeen——排队的人不是死人，不该被 IdleTimeout 误杀。
func (s *Session) QueueWait(pos int) {
	s.lastSeen.Store(time.Now().UnixMilli())
	if pos > 0 {
		s.logThrottled("queue-pos", "sess#%d 排队中：第 %d 位", s.ID, pos)
	}
}

// queueCancelled 实现 world 侧的退队握手：本端读循环一退出（断线/被踢/关服）立刻通知，
// EnterPlayer 返回 ErrQueueGone，图里的排队条目随泵摘除。
func (s *Session) queueCancelled() <-chan struct{} { return s.serveDone }

// Finished 实现 world.LivenessProbe（C3 混沌批）：doEnter 落地时查一次，
// 封死"跳图 handoff 窗口断线 → 目标图收幽灵"的洞。与 queueCancelled 同一通道，
// 语义不同：那边是"排队作废"，这边是"连接已终"。
func (s *Session) Finished() <-chan struct{} { return s.serveDone }

// kickTopLogin 0x8003.reason：同账号二次进场（客户端收到即停自动重连，避免互踢死循环）。
const kickTopLogin uint8 = 1

func (s *Session) onCharEnter(body []byte) error {
	var ce gen.CharEnter
	ce.DecodeBody(body)
	// P6 B1：账号模式下角色名必须等于已登录账号（1:1），否则等于任何人可冒充他人存档。
	if s.opts.Accounts != nil {
		if account.NormName(ce.Name) != s.authName {
			return s.reject(gen.ErrAuthFailed, fmt.Sprintf("角色名 %q 与已登录账号 %q 不符，已拒绝", ce.Name, s.authName))
		}
	} else if s.opts.StrictAuth && !strings.EqualFold(strings.TrimSpace(ce.Name), s.helloCred) {
		// P6 切口 3（开发模式）：进场角色名必须与 hello.cred 同源。
		return s.reject(gen.ErrAuthFailed, fmt.Sprintf("角色名 %q 与登录凭证 %q 不符，已拒绝", ce.Name, s.helloCred))
	}
	classID := int(ce.Class)
	if s.spec.Get().ClassByID(classID) == nil {
		s.sendErr(gen.ErrBadClass, "bad class id")
		return nil
	}
	// P6 B1 顶号：先占在线表并同步挂起旧端（旧实体落盘 + 保留 EID），
	// 这样下面的 Enter 命中接管位，绝不会出现"同账号两个实体双写存档"。
	if s.opts.TopLogin && s.opts.Online != nil {
		if prev := s.opts.Online.take(s.authName, s); prev != nil {
			prev.kick(kickTopLogin, "你的账号在别处登录，本端已下线", s.ID)
		}
	}
	// P2：Manager 路由（存档图优先）+ SUSPENDED 接管；Enter 内已 SetMap 更新指针。
	// 进场序列（enter_scene/map_info/char_info/entity_self/self_update/bag 全量）
	// 统一由 world actor 下发（cmdEnter/cmdResume 同序），agent 不再补帧。
	_, _, err := s.mgr.Enter(s, ce.Name, classID)
	if err != nil {
		s.opts.Online.drop(s.onlineKey(), s)
		// P6 B2：容量类拒绝要能看懂（留在 stAuth，玩家可重试或等位子，不会被踢下线）
		if errors.Is(err, world.ErrQueueGone) {
			return nil // 排队期间本端断线/被踢：静默收尾，别再往死连接发帧
		}
		if errors.Is(err, world.ErrMapFull) {
			s.sendErr(gen.ErrBusy, "该地图人数已满（排队等到超时也没等到空位），请稍后重试（F6 可手动重连）")
			return nil
		}
		s.sendErr(gen.ErrEnterDenied, err.Error())
		return nil
	}
	s.cred = ce.Name
	s.st = stInWorld
	s.inWorld.Store(true)
	// P6 C4 Go/No-Go：进场成功落一条 login 事件（kind=login，带角色名与时间）——
	// 次日回访/新号队列/活跃全从它算；免密与口令模式都走这一个进场成功点。
	if s.mgr != nil {
		s.mgr.Audit().Ev("login", ce.Name, map[string]any{"sess": s.ID})
	}
	s.log.Printf("sess#%d enter name=%q class=%d eid=%08x online=%d", s.ID, ce.Name, classID, s.eid.Load(), s.opts.Online.Count())
	// P6 B4：登录公告（-motd）+ 进行中的维护倒计时补一条（晚进的人也该知道要停机）。
	if motd := s.mgr.Motd(); motd != "" {
		world.NoticeSink(s, motd, world.NoticeBanner, 0)
	}
	if left := s.mgr.MaintRemaining(); left > 0 {
		world.NoticeSink(s, "服务器维护倒计时进行中：剩余 "+strconv.Itoa(left)+" 秒", world.NoticeMaintain, left)
	}
	return nil
}

func boolU8(b bool) uint8 {
	if b {
		return 1
	}
	return 0
}

// ---------- 写出 ----------

func (s *Session) writeFrame(msgID uint16, flags byte, seq uint16, body []byte) {
	frame, err := tlv.AppendFrame(nil, msgID, flags, seq, body)
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	if _, err := s.conn.Write(frame); err != nil {
		return // 写失败由读循环退出统一清理
	}
}

func (s *Session) sendErr(code uint16, msg string) {
	s.writeFrame(gen.MsgError, 0, 0, mustEncode(&gen.Error{Code: code, Message: msg}))
}

// farewell 在读循环退出前写最后一帧，半关写端后短暂排空入站缓冲。
// 为什么要排空：Windows 上若本地接收缓冲还有未读数据，Close 会发 RST，
// 刚写进缓冲的错误帧一起被丢，玩家只看到"莫名掉线"而不是"你说得太快/数据异常"。
// 半关后只丢弃迟到的在途数据，不再解帧或派发，按时间和字节数双重限额。
// P6 C0-5：写完遗言后的"半关 + 间隔"统一到 gracefulFIN，别再在别处手搓一份收尾时序。
func (s *Session) farewell(code uint16, msg string) {
	s.sendErr(code, msg)
	s.gracefulFIN()
	// FIN 只关闭写端。Windows 下在 FIN 前排空仍会漏掉随后到达的包。
	var buf [8192]byte
	until := time.Now().Add(time.Second)
	for left := 512 << 10; left > 0; {
		deadline := time.Now().Add(60 * time.Millisecond)
		if deadline.After(until) {
			deadline = until
		}
		if err := s.conn.SetReadDeadline(deadline); err != nil {
			break
		}
		n, err := s.conn.Read(buf[:min(left, len(buf))])
		if err != nil || n == 0 || time.Now().After(until) {
			break
		}
		left -= n
	}
}

// finGrace 收尾帧与 FIN 之间的间隔。取值依据：本机回环上 60ms 足够一个段发出去并被对端
// 的帧循环（PC 16ms/帧、固件 50ms）读走；再长只是拖慢断线回收，且这里每条连接只走一次。
const finGrace = 60 * time.Millisecond

// gracefulFIN P6 C0-5：把"最后一帧 + 断连"错开成两个时刻——先让那句原因自己飞出去，
// 再 FIN，最后留一小会儿免得紧随的 Close 把它抢成 RST。
// 为什么顺序是"睡 → FIN"而不是"FIN → 睡"：数据与 FIN 贴着发出去，对端极可能在**同一次**
// poll() 里同时看见"有数据"和"到末尾"，而 Godot 4.4.1 一旦把 peer 判死就再也捞不出内部缓冲
// （实测 get_available_bytes / get_partial_data 对已关口的 StreamPeerTCP 一律
// "!is_open()" / FAILED）——那帧收尾话就永久丢了（注销的 err8、顶号原因都是它）。
// 中间这一觉不是礼貌，是让"为什么被踢"能不能出现在玩家屏幕上。
func (s *Session) gracefulFIN() {
	if s.finDone.Swap(true) {
		return // farewell 已经收尾过，别在同一条连接上睡两次
	}
	time.Sleep(finGrace) // 先让最后一帧离开发送缓冲（未确认数据 + Close = RST 丢帧）
	if cw, ok := s.conn.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite() // FIN 排在数据之后：对端能读完再看到 EOF
	}
	time.Sleep(20 * time.Millisecond)
}

// reject 致命拒绝：先把可读原因发给客户端，再让读循环断连。
// 错误码 8 = 认证失败（P6 新增，客户端清本机 token 并 toast 提示）。
func (s *Session) reject(code uint16, msg string) error {
	s.sendErr(code, msg)
	s.log.Printf("sess#%d REJECT %d: %s", s.ID, code, msg)
	return errReject(msg)
}

func mustEncode(b interface{ EncodeBody() []byte }) []byte { return b.EncodeBody() }

type errState string

func (e errState) Error() string { return string(e) }

// errReject 认证/协议级致命拒绝：Serve 收到即断连（不走 SUSPENDED 托管）。
type errReject string

func (e errReject) Error() string { return string(e) }
