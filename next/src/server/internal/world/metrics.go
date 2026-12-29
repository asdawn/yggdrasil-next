// metrics.go — P6 B4：5s 指标行（"哪张图在吃帧预算"要一眼看出来）。
//
// 为什么用直方图而不是排序样本：actor 每 tick 只能多花几十纳秒（20Hz 下预算 50ms，
// 但统计本身不能变成新的抖动源）。9 个原子桶给出 P99 的桶级精度（±一倍），
// 定位"哪张图慢、慢到哪个量级"够用；要曲线去抓 pprof。
package world

import (
	"fmt"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// tickBucketNS 桶上界（纳秒）。最后一桶是"超出上界"，按上界×1.5 估算。
var tickBucketNS = [...]int64{500_000, 1_000_000, 2_000_000, 5_000_000, 10_000_000, 20_000_000, 30_000_000, 50_000_000}

// tickBucketOver 溢出桶的代表值（1.5×上界）：只用于估算，不当精确值用。
var tickBucketOver = tickBucketNS[len(tickBucketNS)-1] + tickBucketNS[len(tickBucketNS)-1]/2

// tickHist 无锁直方图（actor 写，任意线程读）。
type tickHist struct {
	n     atomic.Uint64
	sumNS atomic.Uint64
	maxNS atomic.Int64
	slow  atomic.Uint64 // 超过预算 80% 的 tick 数
	b     [len(tickBucketNS) + 1]atomic.Int64
}

func (h *tickHist) add(d time.Duration) {
	ns := int64(d)
	h.n.Add(1)
	h.sumNS.Add(uint64(ns))
	for {
		mx := h.maxNS.Load()
		if ns <= mx || h.maxNS.CompareAndSwap(mx, ns) {
			break
		}
	}
	for i, ub := range tickBucketNS {
		if ns <= ub {
			h.b[i].Add(1)
			return
		}
	}
	h.b[len(tickBucketNS)].Add(1)
}

// p99 桶上界估算（样本不足 8 个时直接给 max，避免早期把噪声当 P99）。
func (h *tickHist) p99() int64 {
	n := h.n.Load()
	if n == 0 {
		return 0
	}
	if n < 8 {
		return h.maxNS.Load()
	}
	want := int64((n*99 + 99) / 100) // 第 99 百分位的序号（1 起）
	var cum int64
	for i := range h.b {
		cum += h.b[i].Load()
		if cum >= want {
			if i == len(tickBucketNS) {
				return tickBucketOver
			}
			return tickBucketNS[i]
		}
	}
	return h.maxNS.Load()
}

func (h *tickHist) avg() int64 {
	if n := h.n.Load(); n > 0 {
		return int64(h.sumNS.Load() / n)
	}
	return 0
}

// MapStats 一张图的运行快照。json 标签是给 /stats?format=json 用的稳定键名
// （导出结构体字段名会变，脚本不会跟着变）。
type MapStats struct {
	Key      string `json:"key"`
	Players  int    `json:"players"`
	Waiting  int    `json:"waiting"` // P6 C4：满员排队人数（0=没人在等）
	Mobs     int    `json:"mobs"`
	NPCs     int    `json:"npcs"`
	Drops    int    `json:"drops"`
	Entities int    `json:"entities"`
	TickNo   uint64 `json:"tick"`

	Queued    int    `json:"queued"`     // actor 命令队列当前深度
	QueueCap  int    `json:"queue_cap"`  // 上限（看水位）
	Dropped   uint64 `json:"drop_cmd"`   // 累计丢弃命令（B2 投递降级）
	SlowTicks uint64 `json:"slow_ticks"` // 超过预算 80% 的 tick 数

	TickBudgetMS float64 `json:"tick_budget_ms"` // 1000/tick_hz
	TickAvgMS    float64 `json:"tick_avg_ms"`
	TickP99MS    float64 `json:"tick_p99_ms"`
	TickMaxMS    float64 `json:"tick_max_ms"`

	SaveN     uint64  `json:"save_n"`
	SaveAvgMS float64 `json:"save_avg_ms"`
	SaveMaxMS float64 `json:"save_max_ms"`
}

// BudgetP99 P99 占一帧预算的比例（%）——指标行与告警都看这个。
func (s MapStats) BudgetP99() float64 {
	if s.TickBudgetMS <= 0 {
		return 0
	}
	return 100 * s.TickP99MS / s.TickBudgetMS
}

// Stats 取本图快照（可与 actor 并发：计数走 m.mu，hist 走原子）。
// waitDesc 指标行的排队段：没人排队就一个字都不加（指标行已经够长了）。
func waitDesc(n int) string {
	if n <= 0 {
		return ""
	}
	return " W" + strconv.Itoa(n)
}

func (m *Map) Stats() MapStats {
	st := MapStats{Key: m.Key, QueueCap: cap(m.cmds), Queued: len(m.cmds), Waiting: m.QueueLen(),
		Dropped: m.dropped.Load(), TickNo: m.tickNo.Load()}
	m.mu.RLock()
	for _, e := range m.entities {
		switch e.Kind {
		case KindPlayer:
			st.Players++
		case KindMonster:
			st.Mobs++
		case KindNPC:
			st.NPCs++
		case KindDrop:
			st.Drops++
		}
	}
	st.Entities = len(m.entities)
	m.mu.RUnlock()

	hz := 20
	if sp := m.spec.Get(); sp != nil && sp.Config.TickHz > 0 {
		hz = sp.Config.TickHz
	}
	st.TickBudgetMS = 1000 / float64(hz)
	st.TickAvgMS = float64(m.h.avg()) / 1e6
	st.TickP99MS = float64(m.h.p99()) / 1e6
	st.TickMaxMS = float64(m.h.maxNS.Load()) / 1e6
	st.SlowTicks = m.h.slow.Load()
	if n := m.saveN.Load(); n > 0 {
		st.SaveN = n
		st.SaveAvgMS = float64(m.saveSumNS.Load()/int64(n)) / 1e6
		st.SaveMaxMS = float64(m.saveMaxNS.Load()) / 1e6
	}
	return st
}

// MetricsHeader 指标行的全局头部（由 main 提供 gate/在线口径）。
type MetricsHeader struct {
	Uptime   time.Duration
	Conns    int
	Online   int
	BuildVer string
}

// Metrics 全部图的快照，按 P99 降序（最吃预算的排最前——运维只看第一行就够）。
func (mg *Manager) Metrics() []MapStats {
	maps := mg.mapsSnapshot() // 有序 + 自带加锁（Manager.mu 是 Mutex，别 RLock）
	out := make([]MapStats, 0, len(maps))
	for _, m := range maps {
		out = append(out, m.Stats())
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].TickP99MS != out[j].TickP99MS {
			return out[i].TickP99MS > out[j].TickP99MS
		}
		return out[i].Key < out[j].Key
	})
	return out
}

// MetricsLine 一行文本指标（日志与 /stats 共用，避免两套口径）。
func (mg *Manager) MetricsLine(h MetricsHeader) string {
	ms := mg.Metrics()
	var sb strings.Builder
	up := h.Uptime.Round(time.Second)
	fmt.Fprintf(&sb, "metrics up=%s conns=%d online=%d gor=%d", up, h.Conns, h.Online, runtime.NumGoroutine())
	if h.BuildVer != "" {
		fmt.Fprintf(&sb, " build=%s", h.BuildVer)
	}
	for _, s := range ms {
		// 两位小数：空图 tick 是几十微秒，一位小数会全显示 0.0，看不出"有没有在跑"
		fmt.Fprintf(&sb, " | %s P%d/%d%s E%d(m%d n%d d%d) q%d/%d drop%d tick %.2f/%.2f/%.2fms 预算%.0f%% slow%d save %d×%.2f/%.2fms",
			s.Key, s.Players, mg.MaxPlayers(), waitDesc(s.Waiting), s.Entities, s.Mobs, s.NPCs, s.Drops,
			s.Queued, s.QueueCap, s.Dropped,
			s.TickAvgMS, s.TickP99MS, s.TickMaxMS, s.BudgetP99(), s.SlowTicks,
			s.SaveN, s.SaveAvgMS, s.SaveMaxMS)
	}
	return sb.String()
}

// HungryMap 返回最吃帧预算的图（预算占比 < floor% 时不算，返回 ok=false）。
func (mg *Manager) HungryMap(floor float64) (MapStats, bool) {
	ms := mg.Metrics()
	if len(ms) == 0 {
		return MapStats{}, false
	}
	if s := ms[0]; s.BudgetP99() >= floor {
		return s, true
	}
	return MapStats{}, false
}

// StartMetrics 起 5s 指标行（interval<=0 关闭）。返回停止函数，关服时必调，
// 否则 goroutine 停在 ticker 上——B2 的泄漏教训不再犯一次。
func (mg *Manager) StartMetrics(interval time.Duration, h func() MetricsHeader, warnFloor float64) (stop func()) {
	if interval <= 0 {
		return func() {}
	}
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				if mg.log != nil {
					mg.log.Printf("%s", mg.MetricsLine(h()))
					if s, ok := mg.HungryMap(warnFloor); ok {
						mg.log.Printf("WARN 帧预算吃紧：%s tick p99=%.1fms（预算 %.0f%%，慢帧 %d，丢命令 %d，队列 %d/%d）——该图在吃满一帧，玩家会感到卡顿",
							s.Key, s.TickP99MS, s.BudgetP99(), s.SlowTicks, s.Dropped, s.Queued, s.QueueCap)
					}
				}
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() { close(done) })
		// Wait for a tick already inside the logging callback.
		<-stopped
	}
}

// noteTick actor 每帧调用一次：进直方图 + 记慢帧（>80% 预算）。
func (m *Map) noteTick(d, interval time.Duration) {
	m.h.add(d)
	if d*5 > interval*4 {
		m.h.slow.Add(1)
	}
}

// noteSave 一次落盘（脏批或即时）耗时；n=0 不记，否则均值被"没活干"稀释。
func (m *Map) noteSave(n int, d time.Duration) {
	if n <= 0 {
		return
	}
	m.saveN.Add(1)
	m.saveSumNS.Add(int64(d))
	for {
		mx := m.saveMaxNS.Load()
		if int64(d) <= mx || m.saveMaxNS.CompareAndSwap(mx, int64(d)) {
			return
		}
	}
}
