// P6 B2 验收：每连接令牌桶（先丢后断）、chat/move 小门、连接数上限、
// 每图在线上限、畸形/未知帧计数与断连。
// 限流参数全部显式注入（Options 零值 = 不限流，既有单测行为不变）。
package agent_test

import (
	"fmt"
	"log"
	"net"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"reliquia/server/internal/agent"
	"reliquia/server/internal/gate"
	"reliquia/server/internal/gen"
	"reliquia/server/internal/tlv"
	"reliquia/server/internal/world"
)

// floodMove 以最大速率灌 n 帧 move（不等回包）。返回已发帧数与首个写错误。
func floodMove(conn net.Conn, n int) (sent int, werr error) {
	for i := 0; i < n; i++ {
		f, err := tlv.AppendFrame(nil, gen.MsgMoveIntent, 0, 1, (&gen.MoveIntent{Dir: uint8(i % 9)}).EncodeBody())
		if err != nil {
			return i, err
		}
		conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
		if _, err := conn.Write(f); err != nil {
			return i, err
		}
		sent = i + 1
	}
	return sent, nil
}

// tryChat 直写一条聊天（不走 c.send：被服务端断开时写会失败，那是观察点不是测试缺陷）。
func tryChat(c *client, txt string) error {
	f, err := tlv.AppendFrame(nil, gen.MsgChat, 0, 1, (&gen.Chat{Channel: 1, Text: txt}).EncodeBody())
	if err != nil {
		return err
	}
	c.conn.SetWriteDeadline(time.Now().Add(time.Second))
	_, err = c.conn.Write(f)
	return err
}

// waitErrCode 在超时内找指定错误码的 error 帧（其它帧/其它错误码跳过）。
func waitErrCode(t *testing.T, c *client, d time.Duration, want uint16) bool {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		c.conn.SetReadDeadline(deadline)
		id, _, _, body, err := tlv.ReadFrame(c.conn)
		if err != nil {
			return false
		}
		if id == gen.MsgError {
			var e gen.Error
			e.DecodeBody(body)
			if e.Code == want {
				return true
			}
		}
	}
	return false
}

func TestB2RateLimitDropsThenDisconnects(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	lg := &lineSink{}
	addr, mgr, _, stop := startGateAuthLog(t, s, log.New(lg, "reliquia ", 0), func(o *agent.Options) {
		o.RatePerSec = 40
		o.RateBurst = 80
		o.MovePerSec = 12
		o.RatePunish = 5
		o.RatePunishWindow = time.Minute
	})
	defer stop()

	c := helloAuth(t, addr, "flood", "Flood")
	defer c.conn.Close() // 纪律：客户端变量若之后不再使用，必须 defer Close 钉住
	register(t, c, "Flood", "flood-pass-1")
	enterB1(t, c, "Flood", 1)

	t0 := time.Now()
	sent, werr := floodMove(c.conn, 3000)
	el := time.Since(t0)
	// 写成功不等于限流没生效：断连走 farewell 的 FIN（不发 RST），客户端内核发送缓冲里
	// 的 3000 帧早就写完了。真正的证据是"客户端读到 err32 → 随后 EOF → 日志留痕 →
	// 服务端只读了很少帧就砍线"。
	t.Logf("灌帧：发出 %d/3000，用时 %v（%.0f msg/s），写错误=%v",
		sent, el.Round(time.Millisecond), float64(sent)/el.Seconds(), werr)
	if !waitErrCode(t, c, 3*time.Second, gen.ErrRateLimited) {
		t.Fatalf("客户端没读到 err32（断连要能看懂原因）。日志：%s", lg.String())
	}
	if err := waitClosed(c, 2*time.Second); err != nil {
		t.Fatalf("err32 之后连接应已关闭：%v", err)
	}
	txt := lg.String()
	if !strings.Contains(txt, "限流丢帧") || !strings.Contains(txt, "RATE 断连") {
		t.Fatalf("日志缺限流留痕：%s", txt)
	}
	recv, drop := floodStats(t, txt)
	if recv == 0 || recv > 900 {
		t.Fatalf("服务端读了 %d 帧才断连（应在数百帧内砍线）", recv)
	}
	if drop < 6 {
		t.Fatalf("先丢后断未成立：punish=5 时至少丢 6 帧才断，实际 drop=%d", drop)
	}
	t.Logf("限流：服务端只读 %d 帧、丢 %d 帧即断连（洪泛 3000 帧未进世界）", recv, drop)
	// 服务端必须还活着：tick 继续前进 + 新连接能完整进场
	base := mgr.Default().Tick()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && mgr.Default().Tick() <= base+2 {
		time.Sleep(20 * time.Millisecond)
	}
	if mgr.Default().Tick() <= base+2 {
		t.Fatalf("压测后 tick 未前进（actor 被灌死）：base=%d now=%d", base, mgr.Default().Tick())
	}
	d := helloAuth(t, addr, "after", "After")
	defer d.conn.Close()
	register(t, d, "After", "after-pass-1")
	if got := enterB1(t, d, "After", 1); got.Eid == 0 {
		t.Fatal("压测后新连接进场失败")
	}
}

// floodStats 从"RATE 断连"日志行的 connStats 串里取 recv 与累计丢帧数（三条小门相加）。
func floodStats(t *testing.T, txt string) (recv, drop int) {
	t.Helper()
	m := reRate.FindStringSubmatch(txt)
	if m == nil {
		t.Fatalf("日志里没有 RATE 断连行")
	}
	recv, _ = strconv.Atoi(m[1])
	for _, n := range []string{m[2], m[3], m[4]} {
		v, _ := strconv.Atoi(n)
		drop += v
	}
	return recv, drop
}

var reRate = regexp.MustCompile(`RATE 断连.*recv=(\d+) drop=(\d+)/(\d+)/(\d+)`)

// sawErr 在超时内持续读帧（进场序列还有 map_struct/map_cells 等积压帧，只读一帧会误判），
// 命中指定错误码即返回 true。
func sawErr(c *client, d time.Duration, want uint16) bool {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		c.conn.SetReadDeadline(deadline)
		id, _, _, body, err := tlv.ReadFrame(c.conn)
		if err != nil {
			return false
		}
		if id == gen.MsgError {
			var e gen.Error
			e.DecodeBody(body)
			if e.Code == want {
				return true
			}
		}
	}
	return false
}

func TestB2ChatGateIsSeparate(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	lg := &lineSink{}
	addr, _, _, stop := startGateAuthLog(t, s, log.New(lg, "reliquia ", 0), func(o *agent.Options) {
		o.RatePerSec = 400 // 主门很宽，让 chat 小门自己暴露
		o.RateBurst = 400
		o.ChatPerSec = 1 // 桶容量 4，之后 1 条/秒
		o.RatePunish = 2 // 第 3 次丢弃即断
		o.RatePunishWindow = time.Minute
	})
	defer stop()
	c := helloAuth(t, addr, "chatter", "Chatter")
	defer c.conn.Close()
	register(t, c, "Chatter", "chatter-pass")
	enterB1(t, c, "Chatter", 1)

	// 逐条发、每条后把积压帧读干净再判断：
	// 服务端接收队列不积压，farewell 的"遗言帧"才到得了客户端（见 agent.farewell 注释）。
	saw, werr := false, error(nil)
	for i := 0; i < 14 && !saw; i++ {
		if werr = tryChat(c, fmt.Sprintf("spam %d", i)); werr != nil {
			break // 已被服务端断开：err32 是否读到看下一句
		}
		saw = sawErr(c, 250*time.Millisecond, gen.ErrRateLimited)
	}
	if !saw {
		t.Fatalf("chat 小门未给出 err32（写错误=%v）。日志：%s", werr, lg.String())
	}
	txt := lg.String()
	if !strings.Contains(txt, "gate=chat") || !strings.Contains(txt, "RATE 断连") {
		t.Fatalf("限流日志应标注 chat 门并留断连痕：%s", txt)
	}
}

func TestB2MalformedAndUnknownFrames(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	lg := &lineSink{}
	addr, _, _, stop := startGateAuthLog(t, s, log.New(lg, "reliquia ", 0), func(o *agent.Options) {
		o.RatePerSec = 400
		o.RateBurst = 400
		o.MaxUnknown = 6
	})
	defer stop()
	c := helloAuth(t, addr, "junk", "Junk")
	defer c.conn.Close()
	register(t, c, "Junk", "junk-pass-1")
	enterB1(t, c, "Junk", 1)

	// 下行 ID 伪装上行 ×4 + TLV 字段长度越界 ×4 → 累计到阈值后 err2 断连。
	// 注意：命中的那一帧只算一次（循环里读到就不再进末尾断言，否则自己把它吃掉）。
	hit := false
	for i := 0; i < 4 && !hit; i++ {
		f, _ := tlv.AppendFrame(nil, gen.MsgEntityAdd, 0, 1, nil)
		c.conn.SetWriteDeadline(time.Now().Add(time.Second))
		if _, err := c.conn.Write(f); err != nil {
			break // 已断连
		}
		hit = sawErr(c, 200*time.Millisecond, gen.ErrProto)
	}
	for i := 0; i < 4 && !hit; i++ {
		f, _ := tlv.AppendFrame(nil, gen.MsgChat, 0, 1, []byte{1, 200, 9, 9}) // tag1 声称 200 字节
		if _, err := c.conn.Write(f); err != nil {
			break
		}
		hit = sawErr(c, 200*time.Millisecond, gen.ErrProto)
	}
	if !hit {
		hit = sawErr(c, 2*time.Second, gen.ErrProto)
	}
	if !hit {
		t.Fatalf("期望畸形帧累计后 err2 断连。日志：%s", lg.String())
	}
	txt := lg.String()
	if !strings.Contains(txt, "畸形帧") || !strings.Contains(txt, "PROTO 断连") {
		t.Fatalf("日志缺畸形帧留痕：%s", txt)
	}
}

func TestB2GateConnCap(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	lg := log.New(&lineSink{}, "reliquia ", 0)
	mgr := world.NewManager(world.ManagerOptions{
		Spec: s, Keys: []string{"royalia", "elfwood"}, AllowGM: true, SaveDir: t.TempDir(), Logger: lg,
	})
	g, err := gate.Listen("127.0.0.1:0", s, mgr, agent.Options{
		AllowGM: true, MaxConns: 8, HelloTimeout: 30 * time.Second, IdleTimeout: 30 * time.Second,
	}, lg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { g.Close(); mgr.StopAll() }()

	var keep []net.Conn
	var mu sync.Mutex
	var refused, dialed int
	var wg sync.WaitGroup
	const want = 500
	for i := 0; i < want; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cn, err := net.Dial("tcp", g.Addr())
			if err != nil {
				return
			}
			mu.Lock()
			dialed++
			mu.Unlock()
			// 不发 hello：超限的立刻拿到 err31 并被关；正常的安静等着（读 400ms 超时）
			cn.SetReadDeadline(time.Now().Add(400 * time.Millisecond))
			id, _, _, body, err := tlv.ReadFrame(cn)
			mu.Lock()
			if err != nil {
				keep = append(keep, cn)
			} else if id == gen.MsgError {
				var e gen.Error
				e.DecodeBody(body)
				if e.Code == gen.ErrBusy {
					refused++
				}
				cn.Close()
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	if refused == 0 {
		t.Fatalf("%d 连接未见任何 err31 拒绝（refused=%d dialed=%d conns=%d）", want, refused, dialed, g.Conns())
	}
	if got := g.Conns(); got > 12 {
		t.Fatalf("活连接应≈上限 8，实际 %d", got)
	}
	t.Logf("连接闸门：拨号 %d，拒 %d，gate 计数 %d", dialed, refused, g.Conns())
	for _, cn := range keep {
		cn.Close()
	}
	// 释放后必须恢复正常（只拒新，不会把自己锁死）
	wait := time.Now().Add(3 * time.Second)
	for time.Now().Before(wait) && g.Conns() > 0 {
		time.Sleep(20 * time.Millisecond)
	}
	cl := dial(t, g.Addr(), "post")
	defer cl.conn.Close()
	cl.send(gen.MsgHello, &gen.Hello{ProtoVer: uint16(gen.ProtoVer), Cred: "post"})
	if id, _ := cl.recv(3 * time.Second); id != gen.MsgWelcome {
		t.Fatalf("释放后 hello 未得到 welcome，got 0x%04x", id)
	}
}

func TestB2MapPlayerCap(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	lg := &lineSink{}
	addr, mgr, _, stop := startGateAuthLog(t, s, log.New(lg, "reliquia ", 0), func(o *agent.Options) {
		o.RatePerSec = 0 // 只验容量，不掺限流
	})
	defer stop()
	mgr.SetMaxPlayers(1)
	if got := mgr.Default().PlayerCap(); got != 1 {
		t.Fatalf("SetMaxPlayers 未生效：%d", got)
	}
	// P6 C4：满员的默认口径改成了排队（判据挪到 c4_queue_gate_test.go）。
	// 本用例钉的是 B2 老契约"硬拒不踢线、放开上限重投能进"，先关排队保持原语义。
	mgr.SetQueueWait(-time.Second)

	a := helloAuth(t, addr, "cap1", "Cap1")
	defer a.conn.Close()
	register(t, a, "Cap1", "cap-pass-1")
	enterB1(t, a, "Cap1", 1)

	b := helloAuth(t, addr, "cap2", "Cap2")
	defer b.conn.Close()
	register(t, b, "Cap2", "cap-pass-2")
	b.send(gen.MsgCharEnter, &gen.CharEnter{Name: "Cap2", Class: 1})
	if !waitErrCode(t, b, 2*time.Second, gen.ErrBusy) {
		t.Fatalf("第二人进场应得 err31。日志：%s", lg.String())
	}
	// 容量拒绝不该踢线：把上限放开，同一条连接重投就能进
	mgr.SetMaxPlayers(10)
	b.send(gen.MsgCharEnter, &gen.CharEnter{Name: "Cap2", Class: 1})
	deadline := time.Now().Add(3 * time.Second)
	got := false
	for time.Now().Before(deadline) {
		b.conn.SetReadDeadline(deadline)
		id, _, _, body, err := tlv.ReadFrame(b.conn)
		if err != nil {
			t.Fatalf("被容量拒绝后连接应存活，读到错误：%v", err)
		}
		if id == gen.MsgEnterScene {
			var es gen.EnterScene
			es.DecodeBody(body)
			got = es.MapId != 0
			break
		}
	}
	if !got {
		t.Fatal("放开上限后重投 char_enter 未进场")
	}
}

// pump 在窗口内把下行帧读干净（避免"socket 缓冲里没读完的帧"被误当成泄漏），
// 返回读到的 enter_scene 次数（=真正完成的跳图数）。
func pump(c *client, d time.Duration) int {
	jumps := 0
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		c.conn.SetReadDeadline(deadline)
		id, _, _, _, err := tlv.ReadFrame(c.conn)
		if err != nil {
			return jumps
		}
		if id == gen.MsgEnterScene {
			jumps++
		}
	}
	return jumps
}

// TestB2JumpNoGoroutineLeak B2 条目 5 判据：连续 200 次跳图后 goroutine 数不涨。
// 过图是"旧图 detach → 新图 enter"的异步交接（performJump/handoffJump），
// 任何一处忘了消费 reply 或忘了等 actor，都会在这里表现为 goroutine 单调增长。
func TestB2JumpNoGoroutineLeak(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	lg := &lineSink{}
	addr, mgr, _, stop := startGateAuthLog(t, s, log.New(lg, "reliquia ", 0), func(o *agent.Options) {
		o.RatePerSec = 0 // 限流会吞掉 goto，这里只看过图交接
	})
	defer stop()
	c := helloAuth(t, addr, "jumper", "Jumper")
	defer c.conn.Close()
	register(t, c, "Jumper", "jump-pass")
	enterB1(t, c, "Jumper", 1)

	keys := []string{"royalia", "elfwood"}
	jump := func(i int) {
		c.conn.SetWriteDeadline(time.Now().Add(time.Second))
		f, _ := tlv.AppendFrame(nil, gen.MsgGmCmd, 0, 1, (&gen.GmCmd{Cmd: "goto " + keys[i%2]}).EncodeBody())
		_, _ = c.conn.Write(f)
	}
	// 预热 20 跳（actor/registry 的常驻 goroutine 先建好），再取基线
	done := 0
	for i := 0; i < 20; i++ {
		jump(i)
		time.Sleep(6 * time.Millisecond)
		done += pump(c, 30*time.Millisecond)
	}
	time.Sleep(300 * time.Millisecond)
	base := runtime.NumGoroutine()

	for i := 0; i < 200; i++ {
		jump(i + 20)
		time.Sleep(6 * time.Millisecond)
		done += pump(c, 30*time.Millisecond)
	}
	// 最后一棒的交接要跑完：给 3s 观察 goroutine 是否回落
	deadline := time.Now().Add(3 * time.Second)
	peak := runtime.NumGoroutine()
	for time.Now().Before(deadline) {
		pump(c, 50*time.Millisecond)
		if n := runtime.NumGoroutine(); n > peak {
			peak = n
		}
		if peak <= base+8 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	after := runtime.NumGoroutine()
	t.Logf("跳图 %d 次完成，goroutine 基线 %d → 峰值 %d → 收尾 %d", done, base, peak, after)
	if done < 150 {
		t.Fatalf("200 次 goto 只完成 %d 跳（过图大量被吞？），测试未覆盖到目标路径。日志：%s", done, lg.String())
	}
	if after > base+8 {
		t.Fatalf("跳图后 goroutine 上涨：%d → %d（峰值 %d）", base, after, peak)
	}
	if n := mgr.Map("royalia").PlayerCount() + mgr.Map("elfwood").PlayerCount(); n != 1 {
		t.Fatalf("200 跳后在线实体应恰为 1，实际 %d", n)
	}
}
