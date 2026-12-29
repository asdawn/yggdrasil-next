// P6 C0-2 换机能跑（agent 侧）：welcome 要带上"玩家该连哪儿"的公告地址，
// 并且没配对外地址时不能凭空发明一个。
//
// 为什么值得单测：这个字段唯一的用处是报障——玩家截图 F6，运维看一眼就知道
// 他连的是不是公告那台。少了它，"你们服务器连不上"这类报障只能靠问。
package agent_test

import (
	"testing"
	"time"

	"reliquia/server/internal/agent"
	"reliquia/server/internal/gen"
)

func TestC0WelcomeAdvertisesPublicAddr(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)

	cases := []struct {
		name string
		set  string
		want string
	}{
		{"配置了就原样下发", "game.example.com:7789", "game.example.com:7789"},
		{"没配置就留空（客户端显示「未公告」，不是显示 0.0.0.0）", "", ""},
	}
	for _, tc := range cases {
		addr, stop := startGateB5(t, s, func(o *agent.Options) { o.PublicAddr = tc.set })
		c := helloVer(t, addr, "c0addr", "", "")
		_, m := c.waitFor(2*time.Second, func(id uint16, _ any) bool { return id == gen.MsgWelcome })
		w, ok := m.(*gen.Welcome)
		if !ok || w == nil {
			t.Fatalf("%s：没拿到 welcome", tc.name)
		}
		if w.SrvAddr != tc.want {
			t.Errorf("%s：srv_addr=%q，期望 %q", tc.name, w.SrvAddr, tc.want)
		}
		// 公告地址不能把既有字段挤掉（同一帧里 build/auth_mode 是客户端流程的依赖）
		if w.BuildVer != "test" || w.AuthMode != 0 {
			t.Errorf("%s：welcome 其它字段变了 build=%q auth_mode=%d", tc.name, w.BuildVer, w.AuthMode)
		}
		stop()
	}
}
