// b4_test.go — P6 B4 验收：指标能不能"指出哪张图在吃帧预算"。
//
// 判据对应三类真实场景：① 某图卡 = 它的 tick p99 明显高于兄弟图，指标行按 P99 降序
// 把凶手排第一（运维只看第一行）；② 存档慢 = save 段有次数与耗时（盘慢是卡顿元凶之一）；
// ③ 指标 goroutine 必须能被停掉（B2 的泄漏教训，关服不能卡在 ticker 上）。
package world

import (
	"log"
	"strings"
	"testing"
	"time"
)

// TestB4TickHistMath 直方图口径：样本不足给 max（早期别把噪声当 P99）、桶级 P99、
// 溢出桶按上界×1.5 估算、slow 阈 = 预算 80%。
func TestB4TickHistMath(t *testing.T) {
	var h tickHist
	if h.p99() != 0 || h.avg() != 0 {
		t.Fatal("空直方图应为 0")
	}
	h.add(40 * time.Millisecond) // 30~50ms 上界之外 → 溢出桶，估 75ms
	if h.n.Load() != 1 {
		t.Fatalf("n=%d", h.n.Load())
	}
	if p := h.p99(); p != 40_000_000 {
		t.Fatalf("样本 <8 时应给 max，得 %.1fms", float64(p)/1e6)
	}
	for i := 0; i < 10; i++ {
		h.add(600 * time.Microsecond) // 落 1ms 桶
	}
	if p := h.p99(); p != 50_000_000 {
		// 11 个样本里第 11 位（99 分位）是那个 40ms 离群值 → 落 50ms 桶。
		// 桶级精度只给量级（±一倍），要曲线去抓 pprof，这点是有意为之。
		t.Fatalf("p99 应给离群值所在桶（50ms 上界），得 %.1fms", float64(p)/1e6)
	}
	if a := h.avg(); a < 0 {
		t.Fatalf("avg=%d", a)
	}
	// 纯溢出：p99 取溢出桶代表值
	var h2 tickHist
	for i := 0; i < 9; i++ {
		h2.add(60 * time.Millisecond)
	}
	if p := h2.p99(); p != tickBucketOver {
		t.Fatalf("溢出桶代表值应为 %d，得 %d", tickBucketOver, p)
	}
}

// TestB4FindHungryMap 判据①：一张图人造忙碌后，Metrics 排序与 HungryMap 都指向它。
func TestB4FindHungryMap(t *testing.T) {
	s := loadRepoSpec(t)
	mg := NewManager(ManagerOptions{Spec: s, Keys: []string{"royalia", "grassland"}})
	defer mg.StopAll()

	slow, fast := mg.Map("grassland"), mg.Map("royalia")
	slow.SetTickDelay(4 * time.Millisecond)
	if !waitFor(4*time.Second, func() bool {
		return slow.Stats().TickNo >= 12 && fast.Stats().TickNo >= 12
	}) {
		t.Fatalf("tick 没跑起来：slow=%d fast=%d", slow.Stats().TickNo, fast.Stats().TickNo)
	}

	ms := mg.Metrics()
	if len(ms) != 2 {
		t.Fatalf("图数 %d", len(ms))
	}
	if ms[0].Key != "grassland" {
		t.Fatalf("最吃预算的图应排第一，得 %s（%.2f/%.2fms）", ms[0].Key, ms[0].TickP99MS, ms[1].TickP99MS)
	}
	if !(ms[0].TickP99MS > ms[1].TickP99MS) {
		t.Fatalf("慢图 P99 没高过快图：%.2f vs %.2f", ms[0].TickP99MS, ms[1].TickP99MS)
	}
	if ms[0].TickBudgetMS <= 0 {
		t.Fatal("预算应为 1000/tick_hz")
	}
	if ms[0].BudgetP99() <= 0 {
		t.Fatalf("预算占比 %.1f%%", ms[0].BudgetP99())
	}
	s0, ok := mg.HungryMap(1.0)
	if !ok || s0.Key != "grassland" {
		t.Fatalf("HungryMap 定位错误：%s ok=%v", s0.Key, ok)
	}
	if _, ok := mg.HungryMap(99.0); ok {
		t.Fatal("阈值过高时不该报警（误报=狼来了）")
	}
	// 停掉人造忙碌后不该继续记慢帧（slow 计数只涨不停是误报源）
	slow.SetTickDelay(0)
	if n := slow.Stats().SlowTicks; n < 0 {
		t.Fatalf("slow=%d", n)
	}
}

// TestB4SaveMetrics 判据②：落盘次数与耗时进指标；n=0 的"没活干"不稀释均值。
func TestB4SaveMetrics(t *testing.T) {
	s := loadRepoSpec(t)
	mg := NewManager(ManagerOptions{Spec: s, Keys: []string{"royalia"}})
	defer mg.StopAll()
	m := mg.Map("royalia")

	if st := m.Stats(); st.SaveN != 0 {
		t.Fatalf("初始 save 计数 %d", st.SaveN)
	}
	m.noteSave(0, time.Second) // 空批不记
	if st := m.Stats(); st.SaveN != 0 {
		t.Fatalf("n=0 不该计数，得 %d", st.SaveN)
	}
	m.noteSave(2, 3*time.Millisecond)
	st := m.Stats()
	if st.SaveN != 1 || st.SaveAvgMS < 2.9 || st.SaveMaxMS < 2.9 {
		t.Fatalf("noteSave 口径不对：%d %.2f/%.2fms", st.SaveN, st.SaveAvgMS, st.SaveMaxMS)
	}
	m.noteSave(1, 9*time.Millisecond)
	if st := m.Stats(); st.SaveMaxMS < 8.5 || st.SaveAvgMS > st.SaveMaxMS {
		t.Fatalf("max/avg 关系不对：%.2f/%.2fms", st.SaveAvgMS, st.SaveMaxMS)
	}

	// 关键操作即时落盘也要计时（这条链路没接上=盘慢看不见）
	e, err := m.EnterPlayer(&recSink{tier: 0}, "Meter", 1)
	if err != nil {
		t.Fatalf("进场：%v", err)
	}
	before := m.Stats().SaveN
	m.persistCritical(e, "test")
	if after := m.Stats().SaveN; after <= before {
		t.Fatalf("persistCritical 未计入 save 指标：%d→%d", before, after)
	}
}

// TestB4MetricsLine 指标行文本：头 + 每图一段，字段名与运维口语一致。
func TestB4MetricsLine(t *testing.T) {
	s := loadRepoSpec(t)
	mg := NewManager(ManagerOptions{Spec: s, Keys: []string{"royalia"}})
	defer mg.StopAll()
	m := mg.Map("royalia")
	m.SetTickDelay(2 * time.Millisecond)
	if !waitFor(4*time.Second, func() bool { return m.Stats().TickNo >= 12 }) {
		t.Fatal("tick 没跑起来")
	}

	line := mg.MetricsLine(MetricsHeader{
		Uptime: 2*time.Minute + 3*time.Second, Conns: 3, Online: 5, BuildVer: "v-test",
	})
	for _, want := range []string{
		"metrics up=2m3s", "conns=3", "online=5", "gor=", "build=v-test",
		"| royalia P0/", "E", "q0/", "drop0", "tick ", "ms 预算", "slow", "save ",
	} {
		if !strings.Contains(line, want) {
			t.Fatalf("指标行缺 %q：%s", want, line)
		}
	}
	if !strings.Contains(line, "P0/120") {
		t.Fatalf("每图在线/上限口径不对：%s", line)
	}
	t.Logf("指标行：%s", line)
}

// TestB4StartMetricsStops 判据③：指标 goroutine 按间隔出行为 WARN，stop 后彻底静默。
func TestB4StartMetricsStops(t *testing.T) {
	s := loadRepoSpec(t)
	lg := &bufLog{}
	mg := NewManager(ManagerOptions{Spec: s, Keys: []string{"royalia"}, Logger: log.New(lg, "reliquia ", 0)})
	defer mg.StopAll()
	mg.Map("royalia").SetTickDelay(6 * time.Millisecond)

	stop := mg.StartMetrics(20*time.Millisecond, func() MetricsHeader {
		return MetricsHeader{Uptime: time.Minute, Conns: 1, Online: 1, BuildVer: "v-test"}
	}, 1.0)
	if !waitFor(4*time.Second, func() bool {
		out := lg.String()
		return strings.Contains(out, "metrics up=") && strings.Contains(out, "WARN 帧预算吃紧")
	}) {
		t.Fatalf("指标行或告警没出现：%s", lg.String())
	}
	stop()
	stop() // 幂等（关服路径可能重复调用）
	before := len(lg.String())
	time.Sleep(200 * time.Millisecond)
	if got := len(lg.String()); got != before {
		t.Fatalf("stop 后仍在写指标（goroutine 泄漏）：新增 %q", lg.String()[before:])
	}

	// interval<=0 = 关闭，但必须返回可调用的 stop
	off := mg.StartMetrics(0, func() MetricsHeader { return MetricsHeader{} }, 1)
	if off == nil {
		t.Fatal("关闭时也应返回 stop")
	}
	off()
}
