// c3_slowconn_test.go — C3 补测：慢客户端**不得冻结 map actor**。
//
// 症状复盘（7796 压测服实测）：旧 Send 同步写 TCP，broadcastSync 里一条窗口打满的
// 连接把 actor 卡到 2s/帧，royalia 出现单拍 7.4s 冻结，全图玩家一起顿。修复后
// Send 只入队；对端读不动 = writerLoop 阻塞在写，队列满则丢帧、丢满 SlowDropLimit
// 判死断连。本测试用 net.Pipe（同步无缓冲，没人读就写不进）钉住三件事：
// ① Send 恒快（actor 侧零阻塞，2000 帧 < 200ms）；
// ② 判死后连接真被服务端关掉（对端读到 ErrClosedPipe）；
// ③ 判死日志留痕（运维能看到是谁在吃名额）。
// 另加一条正向：正常排帧时 Send 的帧能完整到达（别把主路修断）。
package agent_test

import (
	"io"
	"log"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"reliquia/server/internal/agent"
	"reliquia/server/internal/gen"
	"reliquia/server/internal/tlv"
	"reliquia/server/internal/world"
)

func TestC3SendStallsNeverBlockActor(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	lg := log.New(&lineSink{}, "reliquia ", 0)
	mgr := world.NewManager(world.ManagerOptions{
		Spec: s, Keys: []string{"royalia"}, SaveDir: t.TempDir(), Logger: lg,
	})
	defer mgr.StopAll()

	srv, cli := net.Pipe() // 同步管道：不读就写不进——最刻薄的"慢客户端"
	var logs lineSink
	sess := agent.New(srv, s, mgr, agent.Options{
		SlowDropLimit: 64,
	}, log.New(&logs, "", 0), nil)
	_ = sess // Serve 不跑：Send/writerLoop 独立于读循环，正是 actor 的调用形态

	body := (&gen.EntitySync{Eid: 0x10000001, X: 4, Y: 5}).EncodeBody()
	t0 := time.Now()
	for i := 0; i < 2000; i++ {
		sess.Send(gen.MsgEntitySync, body)
	}
	elapsed := time.Since(t0)
	if elapsed > 200*time.Millisecond {
		t.Fatalf("Send 2000 帧用了 %v——actor 又在等 TCP 了", elapsed)
	}

	// 判死应已关服务端侧管道：对端读到错误
	deadline := time.Now().Add(3 * time.Second)
	closed := false
	for time.Now().Before(deadline) && !closed {
		_ = cli.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		if _, err := cli.Read(make([]byte, 1)); err != nil {
			closed = true
		}
	}
	if !closed {
		t.Fatal("慢客户端未被判死关连（SlowDropLimit 形同虚设=名额被僵尸占着）")
	}
	if !strings.Contains(logs.String(), "慢客户端判死") {
		t.Errorf("判死未留日志：%s", logs.String())
	}
}

func TestC3SendDeliversWhenPeerReads(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	mgr := world.NewManager(world.ManagerOptions{
		Spec: s, Keys: []string{"royalia"}, SaveDir: t.TempDir(), Logger: log.New(io.Discard, "", 0),
	})
	defer mgr.StopAll()

	srv, cli := net.Pipe()
	var wg sync.WaitGroup
	wg.Add(1)
	got := make(chan uint16, 8)
	go func() { // 正常端：逐帧读出 msgID
		defer wg.Done()
		for i := 0; i < 4; i++ {
			cli.SetReadDeadline(time.Now().Add(3 * time.Second))
			id, _, _, _, err := tlv.ReadFrame(cli)
			if err != nil {
				return
			}
			got <- id
		}
	}()
	sess := agent.New(srv, s, mgr, agent.Options{}, nil, nil)
	for i := 0; i < 4; i++ {
		sess.Send(gen.MsgPong, (&gen.Pong{T: uint32(i)}).EncodeBody())
	}
	wg.Wait() // got 不 close，只能数容量：range 它会死等
	if len(got) != 4 {
		t.Fatalf("送达 %d/4 帧（出站队列丢帧了？正常连接不该走到丢）", len(got))
	}
	_ = cli.Close()
	_ = srv.Close()
}
