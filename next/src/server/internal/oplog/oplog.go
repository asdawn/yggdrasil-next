// Package oplog P6 B4：分级 + 落盘 + 按天轮转的运行日志。
//
// 为什么不换掉 stdlib 的 *log.Logger：全仓库 56 处调用都是 logger.Printf，
// 换接口要为"能看日志"这件事把 world/agent/gate 和十几个测试一起改动。
// 这里只把 Logger 的 Writer 换掉——上层拿到的还是 *log.Logger，
// 但每一行都带上时间戳、按级别过滤、写进 logs/reliquia-<日期>.log，跨天自动切文件。
//
// 级别口径沿用仓库既有写法（也是唯一不改调用点就能分级的方式）：
// 消息去掉前缀后的**第一个单词**是 DEBUG/INFO/WARN/ERROR 即为该级，否则算 INFO。
// 所以 "WARN 快照失败" 会被 -log-level=warn 收进告警视图，
// 而正文里偶然出现的 warn 字样（在第 2 个单词之后）不会被误判。
package oplog

import (
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Level 日志级别（数值越大越严重）。
type Level int

const (
	Debug Level = iota
	Info
	Warn
	Error
)

// ParseLevel 解析 -log-level 取值（空=Info）。
func ParseLevel(s string) (Level, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "info":
		return Info, nil
	case "debug":
		return Debug, nil
	case "warn", "warning":
		return Warn, nil
	case "error":
		return Error, nil
	}
	return Info, fmt.Errorf("oplog: 未知级别 %q（可用 debug/info/warn/error）", s)
}

func (l Level) String() string {
	switch l {
	case Debug:
		return "DEBUG"
	case Warn:
		return "WARN"
	case Error:
		return "ERROR"
	default:
		return "INFO"
	}
}

// Options 建日志参数。
type Options struct {
	Dir    string           // 空 = 不落盘（只镜像 stderr），等价开发模式
	Level  Level            // 低于该级别的行不写（文件与 stderr 同规则，控制台才不会被淹）
	Mirror bool             // 同时写 stderr（默认 true：Windows 后台起服还得靠重定向看）
	Prefix string           // *log.Logger 的前缀（用于定位级别单词的起点）
	Keep   int              // 保留最近 N 个日志文件（0=不清理）
	Now    func() time.Time // 测试注入
}

// Sink 是 *log.Logger 的下游 Writer：补时间戳、按级别过滤、按天切文件。
type Sink struct {
	mu   sync.Mutex
	o    Options
	cur  *os.File
	day  string
	path string

	n       int64 // 实际写出的行数
	muted   int64 // 被级别挡掉的行数
	errs    int64 // 落盘失败次数
	rotates int64
}

// New 返回 (给上层用的 *log.Logger, Sink)。dir 建不出来时返回 err，
// 由调用方决定降级（服务端宁可没日志文件也别开不了服，main 里打 WARN）。
func New(o Options) (*log.Logger, *Sink) {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Prefix == "" {
		o.Prefix = "reliquia "
	}
	s := &Sink{o: o}
	// 时间戳与级别都由 Sink 负责，所以 Logger 自身不带 flag（flags=0）。
	return log.New(s, o.Prefix, 0), s
}

// classify 取出级别（去前缀后首词）。
func classify(prefix, line string) (Level, string) {
	body := strings.TrimPrefix(line, prefix)
	f := strings.SplitN(strings.TrimLeft(body, " "), " ", 2)
	if len(f) > 0 {
		switch strings.ToUpper(f[0]) {
		case "DEBUG":
			return Debug, body
		case "INFO":
			return Info, body
		case "WARN", "WARNING":
			return Warn, body
		case "ERROR":
			return Error, body
		}
	}
	return Info, body
}

// Write io.Writer 实现：log.Logger 每条调用一次（带结尾换行）。
func (s *Sink) Write(p []byte) (int, error) {
	line := strings.TrimRight(string(p), "\r\n")
	if line == "" {
		return len(p), nil
	}
	lv, _ := classify(s.o.Prefix, line)

	s.mu.Lock()
	defer s.mu.Unlock()
	if lv < s.o.Level {
		s.muted++
		return len(p), nil // 挡掉但不是错误：返回原长度，log 包不报错
	}
	out := s.o.Now().Local().Format("2006/01/02 15:04:05 ") + line + "\n"
	s.n++
	var ferr error
	if s.o.Dir != "" {
		if ferr = s.emit(out); ferr != nil {
			s.errs++
		}
	}
	if s.o.Mirror {
		if _, err := io.WriteString(os.Stderr, out); err != nil {
			s.errs++
		}
	}
	return len(p), ferr
}

// emit 写一行到当日文件（跨天先切）。
func (s *Sink) emit(out string) error {
	d := s.o.Now().Local().Format("20060102")
	if s.cur == nil || s.day != d {
		if err := s.rotate(d); err != nil {
			return err
		}
	}
	if _, err := s.cur.WriteString(out); err != nil {
		return err
	}
	return s.cur.Sync() // 崩之前那几行也要在（量级：每操作一行，不是每帧一行）
}

// rotate 打开当日文件（追加=重启不丢）并清理超期文件。
// 日期用本地时区，与行首时间戳一致——否则 UTC+8 的玩家在早高峰看到的文件名"少了 8 小时"。
func (s *Sink) rotate(d string) error {
	if s.cur != nil {
		_ = s.cur.Close()
		s.cur = nil
	}
	if err := os.MkdirAll(s.o.Dir, 0755); err != nil {
		return err
	}
	p := filepath.Join(s.o.Dir, fmt.Sprintf("reliquia-%s.log", d))
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0640)
	if err != nil {
		s.path = p
		return err
	}
	s.cur, s.day, s.path = f, d, p
	s.rotates++
	s.prune()
	return nil
}

// prune 只保留最近 Keep 个文件（按文件名=按日期）。
func (s *Sink) prune() {
	if s.o.Keep <= 0 {
		return
	}
	fs, err := filepath.Glob(filepath.Join(s.o.Dir, "reliquia-*.log"))
	if err != nil || len(fs) <= s.o.Keep {
		return
	}
	sort.Strings(fs)
	for _, old := range fs[:len(fs)-s.o.Keep] {
		_ = os.Remove(old)
	}
}

// Path 当前日志文件（空=未落盘）。
func (s *Sink) Path() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.path
}

// Stats 写出/挡掉/落盘失败/轮转次数（/stats 与停服报告）。
func (s *Sink) Stats() (n, muted, errs, rotates int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.n, s.muted, s.errs, s.rotates
}

// SetLevel 运行期改级别（GM loglevel 指令；重启不保留，避免"忘记改回来"）。
func (s *Sink) SetLevel(l Level) {
	s.mu.Lock()
	s.o.Level = l
	s.mu.Unlock()
}

// CurLevel 当前级别。
func (s *Sink) CurLevel() Level {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.o.Level
}

// Close 收尾（关服时调用；重复调用安全）。
func (s *Sink) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cur == nil {
		return nil
	}
	err := s.cur.Close()
	s.cur, s.day = nil, ""
	return err
}
