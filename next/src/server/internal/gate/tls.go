// P6 C0-1 传输安全：gate 的第二监听口（TLS）。
//
// 为什么是"两个口"而不是"把现有口升级成 TLS"：
//   - ESP32 端已定案不走 TLS（开发计划 §6.1：TLS 栈 +250~400KB 会挤穿 1.9MB 分区，
//     改配对码 + 消息级 HMAC）。固件/仿真回放与本机冒烟都还得吃明文口。
//   - 公网部署要的是"PC 端强制加密"，不是"所有人一起加密"。所以 PC 连 -tls-listen，
//     明文口用 -require-tls 收成只允许回环。
//
// 为什么手写握手而不用 tls.NewListener：tls.Listener 在 Accept() 内部握手，
// 于是 (1) 握手没有超时——半开连接卡在 TLS 阶段既不算进 -max-conns 也永远占着 fd，
// (2) 握手失败与"监听器被关闭"混成同一种 error，accept 循环要么误退要么空转。
// 这里改成：先占连接名额 → SetDeadline 握手 → 失败就归还名额并计数，绝不进 session。
package gate

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"reliquia/server/internal/agent"
)

// DefaultHandshakeTimeout TLS 握手上限。本地链 1~2 RTT，公网慢链路 5s 够；
// 超过就当对方不是在握手（扫描器、半开、TLS 探测脚本）。
const DefaultHandshakeTimeout = 5 * time.Second

// AddTLS 在同一 Gate 上再开一个 TLS 监听口（复用连接数上限与全部 agent 逻辑）。
// certFile/keyFile 由 selfcert（本地链）或正式证书提供；hsTO<=0 用默认。
func (g *Gate) AddTLS(addr, certFile, keyFile string, hsTO time.Duration) error {
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return fmt.Errorf("TLS 证书加载失败（%s / %s）：%w", certFile, keyFile, err)
	}
	// 只解析一次用于日志与"过期/域名不覆盖"预警：起服时说清楚，比让玩家连不上再查快。
	warn := certNotes(cert, addr)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("TLS 口绑定 %s 失败：%w", addr, err)
	}
	if hsTO <= 0 {
		hsTO = DefaultHandshakeTimeout
	}
	// TLS1.2 起步：mbedTLS（Godot 4.4 内置）与 Go 都默认支持 1.2/1.3；
	// 不锁 1.3 是为了兼容只带 1.2 的旧导出包，锁下限才是必须项。
	g.mu.Lock()
	g.tlsCfg = &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
	}
	g.tlsLn = ln
	g.hsTO = hsTO
	g.mu.Unlock()
	go g.acceptTLSLoop(ln)
	g.log.Printf("TLS gate listening on %s 握手超时 %v（明文口 %s 仍在，PC 端请连 TLS 口）",
		addr, hsTO, g.Addr())
	for _, w := range warn {
		g.log.Printf("TLS 证书提示：%s", w)
	}
	return nil
}

// TLSEnabled 是否开了 TLS 口（/stats 与测试用）。
func (g *Gate) TLSEnabled() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.tlsLn != nil
}

// TLSAddr 实际 TLS 监听地址（空=未启用）。
func (g *Gate) TLSAddr() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.tlsLn == nil {
		return ""
	}
	return g.tlsLn.Addr().String()
}

// TLSConns 完成过 TLS 握手、当前活着的连接数。
func (g *Gate) TLSConns() int64 { return g.tlsConns.Load() }

// TLSFailures TLS 握手失败次数（含明文探测打 TLS 口、证书不匹配、握手超时）。
func (g *Gate) TLSFailures() int64 { return g.tlsFail.Load() }

func (g *Gate) acceptTLSLoop(ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			// 只有"监听器确实被关了"才退出，否则一次探测就会把 TLS 口永久关掉——
			// 而这正是攻击者想要的效果（明文口还在，服务看起来活着）。
			if errors.Is(err, net.ErrClosed) || g.isClosing() {
				return
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue // 临时性超时（fd 耗尽前的抖动），不致命
			}
			g.log.Printf("WARN TLS accept 失败（继续监听）：%v", err)
			continue
		}
		// 先占名额再握手：否则"只握手不进场"的连接完全绕过 -max-conns。
		if g.conns.Load() >= int64(g.opts.MaxConns) {
			g.refuseTLS(c)
			continue
		}
		g.conns.Add(1)
		tc, err := g.tlsUpgrade(c)
		if err != nil {
			g.conns.Add(-1)
			n := g.tlsFail.Add(1)
			// 节流：扫描器会连着一串过来，第一跳留证据，之后每 16 跳一条。
			if n == 1 || n%16 == 0 {
				g.log.Printf("WARN TLS 握手失败（累计 %d）：%v", n, err)
			}
			continue
		}
		g.tlsConns.Add(1)
		s := agent.New(tc, g.spec, g.mgr, g.opts, g.log, func() {
			g.tlsConns.Add(-1)
			g.conns.Add(-1)
		})
		go s.Serve()
	}
}

// tlsUpgrade 在裸 conn 上原地握手（带超时），成功返回 TLS 连接、失败负责关掉裸连接。
// 握手期用 deadline，之后必须清掉：否则第一条业务帧就会撞上 5s 死线（agent 有自己的心跳判死）。
func (g *Gate) tlsUpgrade(c net.Conn) (net.Conn, error) {
	g.mu.Lock()
	cfg := g.tlsCfg
	hsTO := g.hsTO
	g.mu.Unlock()
	if cfg == nil {
		_ = c.Close()
		return nil, errors.New("TLS 未配置")
	}
	tc := tls.Server(c, cfg)
	if hsTO > 0 {
		_ = tc.SetDeadline(time.Now().Add(hsTO))
	}
	if err := tc.Handshake(); err != nil {
		_ = c.Close()
		return nil, err
	}
	_ = tc.SetDeadline(time.Time{})
	return tc, nil
}

// IsLoopbackAddr 判断监听地址是否是"只有本机能连"。
// 关键区分：空 host 的 `:7777` **不是**回环——net.Listen("tcp", ":7777") 绑的是 0.0.0.0。
// 这个区分是 C0-1 那条 WARN 与 -require-tls 的全部意义：写 `-listen :7777` 的人
// 以为自己在本机跑，实际上同一网段谁都能连，而口令正在那条线上明文走。
func IsLoopbackAddr(addr string) bool {
	return loopbackHost(splitHost(addr))
}

func loopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func splitHost(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	if host == "" {
		return "0.0.0.0" // ":7777" → 所有网卡
	}
	return host
}

// PlainAddrAllowed 检查明文口地址在 -require-tls 下是否合规（只有回环才放行）。
// 返回的 error 直接可用于启动失败信息——宁可不启动，也不要"以为加密了其实没有"。
func PlainAddrAllowed(addr string, requireTLS bool) error {
	if !requireTLS {
		return nil
	}
	if loopbackHost(splitHost(addr)) {
		return nil
	}
	return fmt.Errorf("-require-tls 下明文口只能绑回环（现在=%q，等于开到所有网卡）。"+
		"公网请只开 -tls-listen，或把 -listen 写成 127.0.0.1:%s（本机反代/stunnel 用）",
		addr, splitHost(addr))
}

// PublicAddr P6 C0-2：算出"该告诉玩家连哪里"。
//
// 为什么需要它：部署时 -listen/-tls-listen 写的是 0.0.0.0:7789（绑所有网卡），
// 那是监听地址、不是可连地址——照着 0.0.0.0 去连，Windows 直接报无效地址。
// 所以有一个独立的对外口径，进 /stats、welcome.srv_addr 和启动横幅。
//
// 规则：-public-addr 给了就用（可只写主机名，端口按"有 TLS 用 TLS 口、否则明文口"补全）；
// 没给则退回监听口上那个**具体**主机名（TLS 优先），绑 0.0.0.0/:: 时返回空串=不公告。
// 空串是诚实答案：进程不知道自己在哪个公网 IP 后面，猜一个比不猜更容易误导人。
func PublicAddr(public, listen, tlsListen string) (string, error) {
	port := func(a string) string {
		_, p, err := net.SplitHostPort(a)
		if err != nil {
			return ""
		}
		return p
	}
	fallbackPort := port(tlsListen)
	if fallbackPort == "" {
		fallbackPort = port(listen)
	}
	if s := strings.TrimSpace(public); s != "" {
		host := s
		p := ""
		// 带端口时 SplitHostPort 能拆；拆不动就当纯主机名（IPv6 字面量必须带中括号，
		// 而 [::1]:7789 是拆得动的，所以拆不动的一定不是"缺端口的 IPv6"）。
		if h, pp, err := net.SplitHostPort(s); err == nil {
			host, p = h, pp
		}
		if host == "" || host == "0.0.0.0" || host == "::" {
			return "", fmt.Errorf("-public-addr=%q 是通配监听地址，不是玩家能连的地址（请写域名或公网 IP，如 game.example.com:7789）", public)
		}
		if p == "" {
			if fallbackPort == "" {
				return "", fmt.Errorf("-public-addr=%q 没带端口，而监听地址 %q/%q 也没端口可沿用", public, listen, tlsListen)
			}
			p = fallbackPort
		}
		return net.JoinHostPort(host, p), nil
	}
	for _, a := range []string{tlsListen, listen} {
		if a == "" {
			continue
		}
		h := splitHost(a)
		if h == "0.0.0.0" || h == "::" {
			continue
		}
		if p := port(a); p != "" {
			return net.JoinHostPort(h, p), nil
		}
	}
	return "", nil
}

// certNotes 起服时的两句人话预警：SAN 覆盖不到监听主机名、快过期。
// 不做硬失败——"证书里没有这个 IP"往往是因为玩家从别的地址连，属于部署事实不是代码错误。
func certNotes(cert tls.Certificate, addr string) []string {
	var out []string
	if len(cert.Certificate) == 0 {
		return []string{"证书链为空（异常，客户端一定验不过）"}
	}
	x, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return []string{fmt.Sprintf("叶证书解析失败：%v", err)}
	}
	days := time.Until(x.NotAfter) / 24 / time.Hour
	if days < 0 {
		out = append(out, fmt.Sprintf("证书已过期（%s）——重签：reliquia-admin -mkcert", x.NotAfter.Format("2006-01-02")))
	} else if days < 30 {
		out = append(out, fmt.Sprintf("证书 %d 天后过期（%s）——提前换，别等玩家连不上", int(days), x.NotAfter.Format("2006-01-02")))
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	if host != "" && host != "0.0.0.0" && host != "::" {
		if err := x.VerifyHostname(host); err != nil {
			out = append(out, fmt.Sprintf("监听主机 %q 不在证书 SAN 里（SAN=%v / IP=%v）——客户端按此名连会校验失败",
				host, x.DNSNames, x.IPAddresses))
		}
	}
	return out
}
