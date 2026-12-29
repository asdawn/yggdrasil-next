// Package gate 客户端接入层：TCP 监听 → 每连接一个 agent.Session（服务端详细设计 §2）。
// P2 起持有 world.Manager：session 建连即挂缺省图，跳图/接管由 Manager 路由。
// P6 B2 加连接数闸门：半开连接由 agent 的 hello/idle 判死清理，这里只管"总量上限 + 明确拒绝"。
package gate

import (
	"crypto/tls" // C0-1：Gate 结构体里的 tlsCfg 字段
	"log"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"reliquia/server/internal/agent"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/gen"
	"reliquia/server/internal/tlv"
	"reliquia/server/internal/world"
)

// DefaultMaxConns 同时接受的 TCP 连接上限（-max-conns）。
// 内测 20~30 人 + 掉线重连的瞬时双连，128 有足够余量，又能挡住"脚本开 500 个连接"。
const DefaultMaxConns = 128

// Gate TCP 服务器。
type Gate struct {
	ln   net.Listener
	spec *dataspec.Store
	mgr  *world.Manager
	opts agent.Options
	log  *log.Logger

	conns    atomic.Int64 // 当前活连接（含未 hello 的）
	rejected atomic.Int64 // 因超限被拒的次数（B4 指标行）

	// P6 C0-1 TLS 口（与明文口共用连接数上限与 agent 逻辑）
	mu       sync.Mutex   // 只护 tlsCfg/tlsLn/hsTO 三个字段（AddTLS 写、accept 循环读）
	tlsCfg   *tls.Config  // nil = 未启用
	tlsLn    net.Listener // nil = 未启用
	hsTO     time.Duration
	tlsConns atomic.Int64 // 当前活着且过了 TLS 握手的连接
	tlsFail  atomic.Int64 // 握手失败累计（明文探测/证书不符/超时）
	closing  atomic.Bool  // Close() 已发起（区分"监听器关了"与"探测捣乱"）
}

// Listen 绑定 addr 并开始接受连接（后台 goroutine）。
func Listen(addr string, spec *dataspec.Store, mgr *world.Manager, opts agent.Options, logger *log.Logger) (*Gate, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	g := &Gate{ln: ln, spec: spec, mgr: mgr, opts: opts, log: logger}
	// P6 B1：账号模式下自动建在线表（顶号用），调用方也可自带共享实例。
	if g.opts.Accounts != nil && g.opts.Online == nil {
		g.opts.Online = agent.NewOnlineRegistry()
	}
	// P6 B2：连接数上限由 gate 自己守（0 = 用默认）。
	if g.opts.MaxConns <= 0 {
		g.opts.MaxConns = DefaultMaxConns
	}
	go g.acceptLoop()
	if g.opts.Accounts != nil {
		logger.Printf("gate auth=accounts(%s) top-login=%v idle=%v hello=%v",
			g.opts.Accounts.Path(), g.opts.TopLogin, g.opts.IdleTimeout, g.opts.HelloTimeout)
	} else if opts.StrictAuth {
		logger.Printf("gate strict-auth on (dev 名称绑定, 无账号表) idle=%v hello=%v",
			opts.IdleTimeout, opts.HelloTimeout)
	}
	logger.Printf("gate listening on %s max-conns=%d rate=%v/%v chat=%v move=%v",
		addr, g.opts.MaxConns, opts.RatePerSec, opts.RateBurst, opts.ChatPerSec, opts.MovePerSec)
	return g, nil
}

// Addr 实际监听地址（测试传 :0 时用）。
func (g *Gate) Addr() string { return g.ln.Addr().String() }

// Conns 当前连接数（B4 指标 / TestGateOverflow 断言）。
func (g *Gate) Conns() int64 { return g.conns.Load() }

// Rejected 因连接数超限被拒的次数。
func (g *Gate) Rejected() int64 { return g.rejected.Load() }

// Online 已进场玩家数（区别于 Conns：后者含未认证/半开连接，B4 指标行两个都要看——
// "在线 3 连接 40" = 有人卡在握手，"在线 40 连接 40" = 正常）。
func (g *Gate) Online() int {
	if g.opts.Online == nil {
		return 0
	}
	return g.opts.Online.Count()
}

// MaxConns 配置的连接上限（/stats 显示水位）。
func (g *Gate) MaxConns() int { return g.opts.MaxConns }

// Close 停止监听（两个口都关）。先立 closing 再关：accept 循环要靠它区分
// "我们自己在停服"与"有人拿明文探测 TLS 口"，后者绝不能让监听器退出。
func (g *Gate) Close() error {
	g.closing.Store(true)
	g.mu.Lock()
	tlsLn := g.tlsLn
	g.mu.Unlock()
	var first error
	if err := g.ln.Close(); err != nil {
		first = err
	}
	if tlsLn != nil {
		if err := tlsLn.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// isClosing 停服标志（acceptTLSLoop 用）。
func (g *Gate) isClosing() bool { return g.closing.Load() }

// refuseTLS 超限拒绝：TLS 口上**不能**像明文口那样直接写一帧 err31——
// 对方此刻还在等握手，明文帧只会被当成握手损坏。所以只计数、关闭，
// 让客户端在握手/连接阶段就看到断连（客户端 C0-1 的文案覆盖这种情况）。
func (g *Gate) refuseTLS(c net.Conn) {
	g.rejected.Add(1)
	_ = c.Close()
	if g.log != nil && (g.rejected.Load() == 1 || g.rejected.Load()%32 == 0) {
		g.log.Printf("WARN TLS 口拒连（当前 %d ≥ 上限 %d，累计拒 %d 次）",
			g.conns.Load(), g.opts.MaxConns, g.rejected.Load())
	}
}

func (g *Gate) acceptLoop() {
	for {
		c, err := g.ln.Accept()
		if err != nil {
			return // listener 已关
		}
		if g.conns.Load() >= int64(g.opts.MaxConns) {
			g.refuse(c)
			continue
		}
		g.conns.Add(1)
		s := agent.New(c, g.spec, g.mgr, g.opts, g.log, func() { g.conns.Add(-1) })
		go s.Serve()
	}
}

// refuse 超限拒绝：先给一条能看懂的 err31（客户端有文案），再关连接。
// 不排队、不静默丢弃——脚本客户端拿不到原因只会疯狂重试，白烧 CPU。
func (g *Gate) refuse(c net.Conn) {
	g.rejected.Add(1)
	frame, err := tlv.AppendFrame(nil, gen.MsgError, 0, 0,
		(&gen.Error{Code: gen.ErrBusy, Message: "服务器连接数已满（上限 " + strconv.Itoa(g.opts.MaxConns) + "），请稍后再连"}).EncodeBody())
	if err == nil {
		_ = c.SetWriteDeadline(time.Now().Add(200 * time.Millisecond))
		_, _ = c.Write(frame)
	}
	_ = c.Close()
	if g.log != nil && (g.rejected.Load() == 1 || g.rejected.Load()%32 == 0) {
		g.log.Printf("WARN gate 拒连（当前 %d ≥ 上限 %d，累计拒 %d 次）",
			g.conns.Load(), g.opts.MaxConns, g.rejected.Load())
	}
}
