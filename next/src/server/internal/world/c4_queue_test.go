package world

// c4_queue_test.go — P6 C4 满员排队闸门（TODO 判据：`-map-cap 1` 下第二个号看到的是"排队中"而不是"错误 31"）。
// 口径钉死四条：
//   ① 满员时后进者不被硬拒，先收 notice（含"排队中：第 1 位"），QueueLen 记 1；
//   ② 前排离场腾位后，排队者被泵在 1~2 个 tick 内自动放行（EnterPlayer 返回实体、进 byCred）；
//   ③ 等满 QueueWait 仍无空位 → 回落 ErrMapFull（agent 侧照旧 err31，文案说明排队超时）；
//   ④ QueueWait<0 = 关排队，保留 B2 老口径：满员立刻 ErrMapFull；
//   ⑤ 排队者断线（queueCancelled）→ ErrQueueGone 且泵把条目摘干净（不留幽灵）。

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"reliquia/server/internal/gen"
	"reliquia/server/internal/store"
)

// noticeSink 记录收到的全部帧（排队位次走 notice，进场走 entity_self，都要能查到）。
type noticeSink struct {
	tier uint8
	mu   sync.Mutex
	got  [][2]any // {msgID, body}
}

func (s *noticeSink) Send(msgID uint16, body []byte) {
	s.mu.Lock()
	s.got = append(s.got, [2]any{msgID, append([]byte(nil), body...)})
	s.mu.Unlock()
}
func (s *noticeSink) Tier() uint8   { return s.tier }
func (s *noticeSink) SetMap(*Map)   {}
func (s *noticeSink) SetEID(uint32) {}

func (s *noticeSink) has(id uint16, sub string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range s.got {
		if f[0].(uint16) == id && (sub == "" || strings.Contains(string(f[1].([]byte)), sub)) {
			return true
		}
	}
	return false
}

// waitHas 轮询等到某帧出现（泵是 tick 驱动的，别一次性断言）。
func waitHas(t *testing.T, s *noticeSink, id uint16, sub string, d time.Duration) bool {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if s.has(id, sub) {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return s.has(id, sub)
}

func TestQueueAdmitsWhenSlotFrees(t *testing.T) {
	s := loadRepoSpec(t)
	mg := NewManager(ManagerOptions{
		Spec: s, Keys: []string{"royalia"}, SaveDir: t.TempDir(),
		MaxPlayers: 1, QueueWait: 30 * time.Second,
	})
	defer mg.StopAll()
	m := mg.Map("royalia")

	a := &noticeSink{}
	ea, err := m.EnterPlayer(a, "Alpha", 1)
	if err != nil {
		t.Fatalf("首人进场：%v", err)
	}

	b := &noticeSink{}
	type res struct {
		e   *Entity
		err error
	}
	done := make(chan res, 1)
	go func() {
		e, err := m.EnterPlayer(b, "Beta", 1)
		done <- res{e, err}
	}()

	// ① 排队位次 notice（不是 err31）
	if !waitHas(t, b, gen.MsgNotice, "排队中", 3*time.Second) {
		t.Fatal("满员后进者应先收到「排队中」notice，而不是被硬拒")
	}
	if n := m.QueueLen(); n != 1 {
		t.Fatalf("QueueLen 应为 1，got %d", n)
	}

	// ② 腾位 → 自动放行
	if !m.LeaveSync(ea.EID) {
		t.Fatal("首人离场失败")
	}
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatalf("排队者应自动进场，got err=%v", r.err)
		}
		if r.e == nil {
			t.Fatal("排队者进场实体为 nil")
		}
	case <-time.After(4 * time.Second):
		t.Fatal("腾位后 4s 内排队者未被放行")
	}
	if _, ok := m.Players()[store.NormCred("Beta")]; !ok {
		t.Fatal("放行后 byCred 里应有 Beta")
	}
	if !waitHas(t, b, gen.MsgEntitySelf, "", 2*time.Second) {
		t.Fatal("放行后应收到 entity_self（统一进场序列）")
	}
	if n := m.QueueLen(); n != 0 {
		t.Fatalf("放行后 QueueLen 应归 0，got %d", n)
	}
}

func TestQueueTimeoutFallsBackToErrMapFull(t *testing.T) {
	s := loadRepoSpec(t)
	mg := NewManager(ManagerOptions{
		Spec: s, Keys: []string{"royalia"}, SaveDir: t.TempDir(),
		MaxPlayers: 1, QueueWait: time.Second, // 短等待：1s 后回落
	})
	defer mg.StopAll()
	m := mg.Map("royalia")

	a := &noticeSink{}
	if _, err := m.EnterPlayer(a, "Alpha", 1); err != nil {
		t.Fatal(err)
	}
	b := &noticeSink{}
	t0 := time.Now()
	_, err := m.EnterPlayer(b, "Beta", 1)
	if !errors.Is(err, ErrMapFull) {
		t.Fatalf("等满 QueueWait 应回落 ErrMapFull，got %v", err)
	}
	if d := time.Since(t0); d < 900*time.Millisecond {
		t.Fatalf("回落太快（%v）：没真排队，成了硬拒", d)
	}
	if !waitHas(t, b, gen.MsgNotice, "排队中", time.Second) {
		t.Fatal("超时前应先给过「排队中」notice（判据：看到的是排队而不是错误 31）")
	}
	if _, ok := m.Players()[store.NormCred("Beta")]; ok {
		t.Fatal("超时回落的人不该还在图里")
	}
}

// cancelSink 实现 world 侧的退队握手（agent.Session 同形状）。
type cancelSink struct {
	noticeSink
	ch chan struct{}
}

func (c *cancelSink) queueCancelled() <-chan struct{} { return c.ch }

func TestQueueWaiterDisconnectIsPruned(t *testing.T) {
	s := loadRepoSpec(t)
	mg := NewManager(ManagerOptions{
		Spec: s, Keys: []string{"royalia"}, SaveDir: t.TempDir(),
		MaxPlayers: 1, QueueWait: 30 * time.Second,
	})
	defer mg.StopAll()
	m := mg.Map("royalia")

	a := &noticeSink{}
	if _, err := m.EnterPlayer(a, "Alpha", 1); err != nil {
		t.Fatal(err)
	}
	b := &cancelSink{ch: make(chan struct{})}
	done := make(chan error, 1)
	go func() {
		_, err := m.EnterPlayer(b, "Beta", 1)
		done <- err
	}()
	if !waitHas(t, &b.noticeSink, gen.MsgNotice, "排队中", 3*time.Second) {
		t.Fatal("应先进入排队")
	}
	close(b.ch) // 断线
	select {
	case err := <-done:
		if !errors.Is(err, ErrQueueGone) {
			t.Fatalf("断线的排队者应得 ErrQueueGone，got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("断线后 3s 内没退队")
	}
	// 泵把死条目摘掉：QueueLen 归 0，且腾位后不会有幽灵进场
	deadline := time.Now().Add(3 * time.Second)
	for m.QueueLen() != 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if n := m.QueueLen(); n != 0 {
		t.Fatalf("断线条目应被泵摘除，QueueLen=%d", n)
	}
}

func TestQueueDisabledKeepsOldReject(t *testing.T) {
	s := loadRepoSpec(t)
	mg := NewManager(ManagerOptions{
		Spec: s, Keys: []string{"royalia"}, SaveDir: t.TempDir(),
		MaxPlayers: 1, QueueWait: -time.Second, // 关排队：B2 老口径
	})
	defer mg.StopAll()
	m := mg.Map("royalia")

	a := &noticeSink{}
	if _, err := m.EnterPlayer(a, "Alpha", 1); err != nil {
		t.Fatal(err)
	}
	b := &noticeSink{}
	t0 := time.Now()
	if _, err := m.EnterPlayer(b, "Beta", 1); !errors.Is(err, ErrMapFull) {
		t.Fatalf("关排队时满员应立刻 ErrMapFull，got %v", err)
	}
	if d := time.Since(t0); d > 500*time.Millisecond {
		t.Fatalf("关排队时不该等待，耗时 %v", d)
	}
}
