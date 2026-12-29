// Package opsapi P6 B4：只读运维口（HTTP）。
//
// 为什么要有它：指标行写在日志里，"现在卡不卡"要人去翻；内测期玩家报障是"刚才突然一顿"，
// 我需要在 3 秒内看到那一张图的 P99 和队列水位。所以：
//
//	GET /healthz          只回答"进程活着吗"（外部监控/脚本探活）；回环口免鉴权，非回环口要口令
//	GET /stats            鉴权，纯文本（人看）/ ?format=json（脚本看）——与 5s 指标行同一口径
//	GET /debug/pprof/…    鉴权 + 显式开启（-pprof）才挂，默认 404
//
// 纪律：这里只读，任何"改状态"的动作走 GM 指令——HTTP 口一旦被扫到，
// 能改世界状态的接口就是事故源（详见开发计划 §7.5 决策 D11）。
package opsapi

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/pprof"
	"strings"
	"time"

	"reliquia/server/internal/world"
)

// Snapshot 一次请求的运维快照（由 main 提供闭包，opsapi 不认识 gate/agent）。
type Snapshot struct {
	Uptime     time.Duration    `json:"uptime_ns"` // time.Duration 原生就是 ns，别标成秒骗脚本
	BuildVer   string           `json:"build"`
	ProtoVer   uint16           `json:"proto"`
	Digest     string           `json:"dataspec"`
	Conns      int64            `json:"conns"`
	ConnsTotal int64            `json:"conns_total"`       // P6 C4 Go/No-Go：累计会话数（断连率分母）
	DiscTotal  int64            `json:"disconnects_total"` // P6 C4 Go/No-Go：累计会话结束数（断连率分子）
	MaxConns   int              `json:"max_conns"`
	Rejected   int64            `json:"gate_rejected"`
	Online     int              `json:"online"`
	MaintLeft  int              `json:"maint_seconds_left"` // P6 B4：维护倒计时剩余（0=无）
	Maps       []world.MapStats `json:"maps"`
	Line       string           `json:"line"`
	LogPath    string           `json:"log_path,omitempty"`
	LogErrors  int64            `json:"log_write_errs"`
	AuditPath  string           `json:"audit_path,omitempty"`
	AuditErrs  int64            `json:"audit_write_errs"`
	Alert      string           `json:"alert,omitempty"` // 当前最吃预算的图（空=正常）
	Ready      bool             `json:"ready"`
	// P6 C0-2 部署面：运维从公网看这一屏，得知道"玩家该连哪个地址、这条口开没开"。
	// TLSFailures 是"玩家连不上"的第一现场：涨得很快=证书/SAN 不对或对端在拿明文打 TLS 口。
	PublicAddr  string `json:"public_addr,omitempty"`
	TLSEnabled  bool   `json:"tls_enabled"`
	TLSConns    int64  `json:"tls_conns"`
	TLSFailures int64  `json:"tls_failures"`
}

// Options 建服务参数。
type Options struct {
	Addr string // 监听地址；":0" 由系统分配（测试）
	User string // 空 = /stats 免鉴权（只允许回环监听时这样用，见 checkAuth）
	Pass string
	// RequireAuth P6 C0-2：监听地址不在回环上时必须带口令。由 main 用 gate.IsLoopbackAddr
	// 算好传进来（opsapi 是叶子包，不认识 gate），这里只执行两件事：
	// 没口令就拒绝启动，以及 /healthz 也要鉴权——公网探活口等于给陌生人报"在线人数 + 构建号"，
	// 顺带还是个免费的反射放大器。回环口保持免鉴权，本机脚本和监控代理照常工作。
	RequireAuth bool
	PPROF       bool        // 挂 /debug/pprof
	Logger      *log.Logger // 拒绝/错误的留痕（nil 安全）
	Snapshot    func() Snapshot
}

// Server 已启动的运维口。
type Server struct {
	o   Options
	srv *http.Server
	ln  net.Listener
}

// Listen 绑定并起服务（Addr="" 时返回 (nil, nil)：部署方没开运维口不是错误）。
func Listen(o Options) (*Server, error) {
	if o.Addr == "" {
		return nil, nil
	}
	if o.Snapshot == nil {
		return nil, fmt.Errorf("opsapi: Snapshot 提供者缺失")
	}
	if o.RequireAuth && (o.User == "" || o.Pass == "") {
		return nil, fmt.Errorf("运维口 %s 绑在非回环地址上：必须配 -http-user/-http-pass 这组口令（缺一律拒绝启动，别让端口扫描者替你决定口径）", o.Addr)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", o.handleHealthz)
	mux.HandleFunc("/stats", o.handleStats)
	if o.PPROF { // 默认不挂：404 比 403 好——没开就是没有，扫端口的人拿不到"这里有能力"的信号
		mux.Handle("/debug/pprof/", o.authOnly(pprofMux()))
	}
	ln, err := net.Listen("tcp", o.Addr)
	if err != nil {
		return nil, err
	}
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	s := &Server{o: o, srv: srv, ln: ln}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			if o.Logger != nil {
				o.Logger.Printf("WARN 运维口退出：%v", err)
			}
		}
	}()
	if o.Logger != nil {
		o.Logger.Printf("运维口 http://%s/stats（鉴权 %v，/healthz 鉴权 %v，pprof %v）——只读，改状态走 GM 指令",
			s.Addr(), o.User != "", o.RequireAuth, o.PPROF)
	}
	return s, nil
}

// Addr 实际监听地址。
func (s *Server) Addr() string { return s.ln.Addr().String() }

// Close 停服（重复调用安全）。
func (s *Server) Close() error {
	if s == nil {
		return nil
	}
	return s.srv.Close()
}

// checkAuth Basic Auth + 回环兜底。
// 没配口令时只放行回环地址：本机调试不用记密码，但一旦被端口扫描摸到公网口就是裸奔。
func (o *Options) checkAuth(r *http.Request) bool {
	if o.User == "" && o.Pass == "" {
		return isLoopback(r.RemoteAddr)
	}
	u, p, ok := r.BasicAuth()
	if !ok {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(u), []byte(o.User)) == 1 &&
		subtle.ConstantTimeCompare([]byte(p), []byte(o.Pass)) == 1
}

// isLoopback 判定对端是否本机（含 IPv6 ::1 与 127.0.0.0/8；带端口的 splitHostPort 处理）。
func isLoopback(remote string) bool {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = strings.TrimSuffix(strings.TrimPrefix(remote, "["), "]")
	}
	if host == "::1" || host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (o *Options) deny(w http.ResponseWriter, r *http.Request) {
	if o.Logger != nil {
		o.Logger.Printf("WARN 运维口拒绝访问 %s from %s", r.URL.Path, r.RemoteAddr)
	}
	w.Header().Set("WWW-Authenticate", `Basic realm="reliquia"`)
	http.Error(w, "需要鉴权", http.StatusUnauthorized)
}

// handleHealthz 只回答"进程还在不在"，不暴露数值表内容。
// 回环口免鉴权（本机脚本随手 curl）；非回环口必须带口令——见 Options.RequireAuth。
func (o *Options) handleHealthz(w http.ResponseWriter, r *http.Request) {
	if o.RequireAuth && !o.checkAuth(r) {
		o.deny(w, r)
		return
	}
	s := o.Snapshot()
	want := r.URL.Query().Get("format") == "json" || strings.Contains(r.Header.Get("Accept"), "json")
	if !want {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if s.Ready {
			fmt.Fprintf(w, "ok build=%s online=%d uptime=%s\n", s.BuildVer, s.Online, s.Uptime.Round(time.Second))
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprintf(w, "shutting down build=%s\n", s.BuildVer)
		return
	}
	// JSON 分支与文本分支同一状态码口径：C0-3 的探活按状态码判活，
	// 如果 503 只在 text/plain 那条路上出现，监控就会在"正在停服"时误报健康。
	code := http.StatusOK
	if !s.Ready {
		code = http.StatusServiceUnavailable
	}
	writeJSON(w, code, map[string]any{"ready": s.Ready, "build": s.BuildVer, "online": s.Online})
}

// handleStats 文本（人看）/JSON（脚本看）。
func (o *Options) handleStats(w http.ResponseWriter, r *http.Request) {
	if !o.checkAuth(r) {
		o.deny(w, r)
		return
	}
	s := o.Snapshot()
	if r.URL.Query().Get("format") == "json" || strings.Contains(r.Header.Get("Accept"), "application/json") {
		writeJSON(w, http.StatusOK, s)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	b := StatsText(s)
	_, _ = w.Write([]byte(b))
}

// StatsText 文本报表（与 5s 指标行同源字段，多解释性表头，方便截图发群里）。
func StatsText(s Snapshot) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "reliquia build=%s proto=%d dataspec=%s\n", s.BuildVer, s.ProtoVer, s.Digest)
	fmt.Fprintf(&sb, "uptime=%s conns=%d/%d online=%d gate-rejected=%d\n",
		s.Uptime.Round(time.Second), s.Conns, s.MaxConns, s.Online, s.Rejected)
	// P6 C4 Go/No-Go：断连率一行看完（会话累计/已结束；进程重启计数归零，看趋势别跨重启比绝对值）。
	if s.ConnsTotal > 0 {
		fmt.Fprintf(&sb, "sessions total=%d done=%d disconnect-rate=%.1f%%\n",
			s.ConnsTotal, s.DiscTotal, float64(s.DiscTotal)*100/float64(s.ConnsTotal))
	}
	if s.MaintLeft > 0 {
		fmt.Fprintf(&sb, "MAINT 维护倒计时剩余 %d 秒（到点全服下线并停机）\n", s.MaintLeft)
	}
	// P6 C0-2：换机部署最常问的两句——"玩家连哪个地址"和"TLS 口有没有人在握手失败"。
	if s.PublicAddr != "" {
		fmt.Fprintf(&sb, "玩家连接地址 %s", s.PublicAddr)
		if s.TLSEnabled {
			fmt.Fprintf(&sb, "（TLS）")
		}
		fmt.Fprintf(&sb, "\n")
	}
	if s.TLSEnabled {
		fmt.Fprintf(&sb, "TLS：在线 %d，握手失败累计 %d（持续涨=证书 SAN 不覆盖玩家连的名字，或有人拿明文打这个口）\n",
			s.TLSConns, s.TLSFailures)
	} else {
		fmt.Fprintf(&sb, "TLS：未启用（口令与 token 在网络层是明文，公网必须 -tls-listen）\n")
	}
	if s.Line != "" {
		fmt.Fprintf(&sb, "%s\n", s.Line)
	}
	if s.Alert != "" {
		fmt.Fprintf(&sb, "ALERT %s\n", s.Alert)
	}
	fmt.Fprintf(&sb, "\n%-12s %5s %5s %5s %5s %8s %8s %8s %6s %6s %8s %10s\n",
		"map", "play", "mob", "npc", "drop", "q", "tick_avg", "tick_p99", "p99/bud", "slow", "drop_cmd", "save n×avg")
	for _, m := range s.Maps {
		fmt.Fprintf(&sb, "%-12s %5d %5d %5d %5d %8d %7.2fms %7.2fms %5.0f%% %6d %8d %4d×%.1fms\n",
			m.Key, m.Players, m.Mobs, m.NPCs, m.Drops, m.Queued,
			m.TickAvgMS, m.TickP99MS, m.BudgetP99(), m.SlowTicks, m.Dropped, m.SaveN, m.SaveAvgMS)
	}
	if s.LogPath != "" {
		fmt.Fprintf(&sb, "\n日志 %s（落盘失败 %d 行）\n", s.LogPath, s.LogErrors)
	}
	if s.AuditPath != "" {
		fmt.Fprintf(&sb, "流水 %s（写入失败 %d 条）\n", s.AuditPath, s.AuditErrs)
	}
	return sb.String()
}

// pprofMux 官方 net/http/pprof 的标准挂载集（DefaultServeMux 我们碰不到，自己拼一个）。
func pprofMux() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("/", pprof.Index)
	m.HandleFunc("/cmdline", pprof.Cmdline)
	m.HandleFunc("/profile", pprof.Profile)
	m.HandleFunc("/symbol", pprof.Symbol)
	m.HandleFunc("/trace", pprof.Trace)
	return m
}

// authOnly 中间件：pprof 能读进程内存与 goroutine 栈，比 /stats 敏感一档，必须鉴权。
func (o *Options) authOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !o.checkAuth(r) {
			o.deny(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil { // 先编再写：header 已发就退不回来了
		http.Error(w, "json 编码失败: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_, _ = w.Write(append(b, '\n'))
}
