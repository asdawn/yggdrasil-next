// Package audit P6 B3：关键经济/权限操作的流水（JSONL，按天分文件）。
//
// 为什么不是日志：日志给人读、会被节流与轮转删掉；流水是给"金币对不上账"时按人按时间
// 反查用的，必须结构化、可 grep/jq、且与 stdout 日志分级解耦。
// 口径：一行一事件（JSON），时间戳 UTC 毫秒；写失败静默降级（审计不能把游戏写崩），
// 但会累计 err 计数并在 Close 时报告——运维看 gate 指标行即可发现盘满/权限问题。
package audit

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Log 按天轮转的 JSONL 追加器（跨图共享，故加锁；量级=每操作一行，不构成瓶颈）。
type Log struct {
	dir  string
	mu   sync.Mutex
	f    *os.File
	day  string
	n    int64
	errs int64
}

// New 打开（或创建）流水目录；dir="" 返回 nil（调用方全程 nil 安全）。
func New(dir string) (*Log, error) {
	if dir == "" {
		return nil, nil
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, fmt.Errorf("audit dir: %w", err)
	}
	return &Log{dir: dir}, nil
}

// Path 当前流水文件（测试与运维定位用；未写过时按今天日期推算）。
func (l *Log) Path() string {
	if l == nil {
		return ""
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return filepath.Join(l.dir, name(time.Now()))
}

func name(t time.Time) string { return fmt.Sprintf("audit-%s.jsonl", t.UTC().Format("20060102")) }

// Ev 追加一条事件。kind=gold/enhance/jump/job/gm/toplogin…；who=规范化昵称；
// extra 允许任意可 JSON 化的字段（金额、前后值、地图、cmd…）。
// 跨天时自动切文件；每条立即 Sync 前的 flush 由 Write 完成（os.File 无缓冲，写即落）。
func (l *Log) Ev(kind, who string, extra map[string]any) {
	if l == nil {
		return
	}
	rec := make(map[string]any, len(extra)+3)
	for k, v := range extra {
		rec[k] = v
	}
	now := time.Now()
	rec["ts"] = now.UTC().Format("2006-01-02T15:04:05.000Z")
	rec["kind"] = kind
	rec["who"] = who
	b, err := json.Marshal(rec)
	if err != nil {
		l.mu.Lock()
		l.errs++
		l.mu.Unlock()
		return
	}
	b = append(b, '\n')

	l.mu.Lock()
	defer l.mu.Unlock()
	d := name(now)
	if l.day != d || l.f == nil {
		if l.f != nil {
			_ = l.f.Close()
		}
		f, err := os.OpenFile(filepath.Join(l.dir, d), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0640)
		if err != nil {
			l.errs++
			l.f, l.day = nil, ""
			return
		}
		l.f, l.day = f, d
	}
	if _, err := l.f.Write(b); err != nil {
		l.errs++
		return
	}
	l.n++
}

// Stats 已写条数与失败次数（B4 指标行 / Close 报告）。
func (l *Log) Stats() (n, errs int64) {
	if l == nil {
		return 0, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.n, l.errs
}

// Close 收尾（关服时调用；重复调用安全）。
func (l *Log) Close() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return nil
	}
	err := l.f.Close()
	l.f, l.day = nil, ""
	return err
}
