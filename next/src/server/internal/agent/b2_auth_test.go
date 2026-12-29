// P6 B2 认证失败封顶：一条连接的口令爆破有预算上限，且不影响别人正常进场。
// 动机是实测事故——客户端 err28 热重发（每 RTT 一条，30s 刷 162 行同文案日志），
// 服务端当时既不封顶也不限流日志。现在两侧都收口：连接封顶断连 + 日志按连接节流。
package agent_test

import (
	"fmt"
	"log"
	"strings"
	"testing"
	"time"

	"reliquia/server/internal/agent"
	"reliquia/server/internal/gen"
)

func TestB2AuthFailBudget(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	lg := &lineSink{}
	addr, _, _, stop := startGateAuthLog(t, s, log.New(lg, "reliquia ", 0), func(o *agent.Options) {
		o.RatePerSec = 400 // 主门放开，让"认证封顶"而不是"限流"先命中
		o.RateBurst = 400
		o.AuthMaxFails = 5
	})
	defer stop()

	// 先把账号建好：否则错口令走的是"账号不存在"(err27) 分支，测不到爆破路径
	r := helloAuth(t, addr, "seed", "Brute")
	register(t, r, "Brute", "right-pass-1")
	r.conn.Close()

	c := dial(t, addr, "brute")
	defer c.conn.Close()
	c.send(gen.MsgHello, &gen.Hello{ProtoVer: uint16(gen.ProtoVer), Cred: "brute"})
	if id, _ := c.recv(3 * time.Second); id != gen.MsgWelcome {
		t.Fatal("没拿到 welcome，无法测认证链")
	}
	for i := 0; i < 4; i++ {
		c.send(gen.MsgLogin, &gen.Login{Name: "Brute", Pass: fmt.Sprintf("wrong-%d", i)})
		er := readErrFrame(c, 2*time.Second)
		if er == nil {
			t.Fatalf("第 %d 次错口令没有回错误帧", i+1)
		}
		if er.Code != gen.ErrBadPassword {
			t.Fatalf("第 %d 次应回 err%d(口令不正确)，实际 err%d：%s", i+1, gen.ErrBadPassword, er.Code, er.Message)
		}
	}
	// 第 5 次触顶：先给 err28（本帧的判定），再给 err32 并断连
	c.send(gen.MsgLogin, &gen.Login{Name: "Brute", Pass: "wrong-5"})
	if !waitErrCode(t, c, 2*time.Second, gen.ErrRateLimited) {
		t.Fatalf("认证失败达到上限后应收到 err32 断连。日志：%s", lg.String())
	}
	if err := waitClosed(c, 2*time.Second); err != nil {
		t.Fatalf("封顶后连接应已关闭：%v", err)
	}
	txt := lg.String()
	if !strings.Contains(txt, "认证失败") || !strings.Contains(txt, "AUTH 断连") {
		t.Fatalf("日志缺认证失败留痕：%s", txt)
	}
	if n := strings.Count(txt, "认证失败 login bad-password"); n != 1 {
		t.Fatalf("bad-password 留痕未按连接节流（出现 %d 次，期望 1）：%s", n, txt)
	}
	t.Logf("封顶生效：5 次失败即断连，日志行只落 1 条留痕")

	// 封顶是"每连接"预算，不该把正常新端一起锁死
	d := helloAuth(t, addr, "post2", "Post2")
	defer d.conn.Close()
	register(t, d, "Post2", "post2-pass")
	if got := enterB1(t, d, "Post2", 1); got.Eid == 0 {
		t.Fatal("爆破断连后，新连接正常进场失败")
	}
}
