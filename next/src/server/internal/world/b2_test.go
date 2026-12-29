// b2_test.go — P6 B2 条目 3 验收：actor 饱和/卡住时，投递层的三条契约成立：
// ① 非关键命令（move/chat…）满则丢，调用方绝不排队；② 关键命令（enter/leave/suspend）最多等 200ms；
// ③ actor 醒过来后恢复正常。动机：agent 读循环与跨图 Dispatch 都跑在同一条投递链上，
// 一次 `m.cmds <- c` 的无限阻塞 = 整条 gate 的连接集体冻结。
package world

import (
	"log"
	"strings"
	"sync"
	"testing"
	"time"

	"reliquia/server/internal/store"
)

// bufLog 并发安全的日志缓冲（world 侧告警可能来自 actor 与测试两条 goroutine）。
type bufLog struct {
	mu sync.Mutex
	sb strings.Builder
}

func (b *bufLog) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.sb.Write(p)
}

func (b *bufLog) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.sb.String()
}

func TestMapSaturationNeverBlocksCaller(t *testing.T) {
	s := loadRepoSpec(t)
	lg := &bufLog{}
	mg := NewManager(ManagerOptions{
		Spec: s, Keys: []string{"royalia"}, SaveDir: t.TempDir(),
		Logger: log.New(lg, "reliquia ", 0), CmdQueue: 4, // 小队列：几条命令就饱和
	})
	defer mg.StopAll()
	m := mg.Map("royalia")

	sink := &recSink{tier: 0}
	e, err := m.EnterPlayer(sink, "Sat", 1)
	if err != nil {
		t.Fatalf("进场：%v（日志：%s）", err, lg.String())
	}
	// 冻住 actor：cmdDispatch 的闭包在 actor 线程里睡 1.2s（等价于"这张图被拖慢/卡死"）
	m.post(cmd{kind: cmdDispatch, gm: store.NormCred(e.Name), fn: func(*Map, *Entity) {
		time.Sleep(1200 * time.Millisecond)
	}})
	time.Sleep(80 * time.Millisecond) // 确保闭包已占到 actor

	t0 := time.Now()
	for i := 0; i < 2000; i++ {
		m.Move(e.EID, uint8(i%9))
	}
	quick := time.Since(t0)
	if quick > 300*time.Millisecond {
		t.Fatalf("actor 饱和时 2000 次 Move 耗时 %v（说明在排队而不是丢弃）", quick)
	}
	if m.Dropped() == 0 {
		t.Fatalf("满队列未计丢弃数（post 静默吞命令 = 以后没法排查）")
	}
	if !strings.Contains(lg.String(), "丢命令") {
		t.Fatalf("日志缺丢命令告警：%s", lg.String())
	}
	t.Logf("饱和期：2000 帧 Move 用时 %v，累计丢 %d，告警已落", quick.Round(time.Microsecond), m.Dropped())

	// 关键命令：actor 睡着 → 有界等待后报错，不能无限挂
	t1 := time.Now()
	cerr := m.postCritical(cmd{kind: cmdLeave, eid: e.EID})
	crit := time.Since(t1)
	if cerr == nil {
		t.Fatal("actor 睡着时 postCritical 不该投递成功")
	}
	if crit > 500*time.Millisecond {
		t.Fatalf("postCritical 超出 200ms 契约：%v（%v）", crit, cerr)
	}
	t.Logf("关键命令：等待 %v 后返回 %v（读循环最多被拖这么久）", crit.Round(time.Millisecond), cerr)

	// 醒来后必须恢复：tick 前进 + Move 重新被吃进队列
	base := m.Tick()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && m.Tick() <= base+1 {
		m.Move(e.EID, 2)
		time.Sleep(20 * time.Millisecond)
	}
	if m.Tick() <= base+1 {
		t.Fatalf("actor 醒后 tick 未前进：base=%d now=%d", base, m.Tick())
	}
	if got := m.PlayerCount(); got != 1 {
		t.Fatalf("饱和期后在线实体应仍为 1，实际 %d", got)
	}
}
