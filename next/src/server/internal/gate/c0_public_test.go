package gate

import (
	"strings"
	"testing"
)

// P6 C0-2：换机能跑的第一步是"别人知道连哪儿"。这组用例盯的是最容易骗人的一类配置错误：
// 把监听地址（0.0.0.0:7789）当对外地址抄进公告，玩家照抄就必然连不上。
func TestC0PublicAddrDerivation(t *testing.T) {
	cases := []struct {
		name      string
		public    string
		listen    string
		tlsListen string
		want      string
		wantErr   bool
		errHasStr string
	}{
		{"全空（单测/内存模式）", "", "", "", "", false, ""},
		{"绑通配且不配 → 不公告，绝不猜", "", "0.0.0.0:7777", "0.0.0.0:7789", "", false, ""},
		{"TLS 口写了具体网卡 → 优先公告 TLS 口", "", "127.0.0.1:7777", "192.168.1.20:7789", "192.168.1.20:7789", false, ""},
		{"只有明文口绑了网卡 → 退回明文口（仍会另发 WARN）", "", "10.0.0.9:7777", "", "10.0.0.9:7777", false, ""},
		{"显式带端口，原样用", "game.example.com:27789", "0.0.0.0:7777", "0.0.0.0:7789", "game.example.com:27789", false, ""},
		{"显式只给域名 → 沿用 TLS 口端口", "game.example.com", "0.0.0.0:7777", "0.0.0.0:7789", "game.example.com:7789", false, ""},
		{"没开 TLS 时沿用明文口端口", "game.example.com", "0.0.0.0:7777", "", "game.example.com:7777", false, ""},
		{"两侧空白要清掉", "  game.example.com:7789  ", "", "", "game.example.com:7789", false, ""},
		{"IPv6 带中括号：原样保留", "[2001:db8::1]:7789", "", "", "[2001:db8::1]:7789", false, ""},
		{"公告地址就是通配 → 报错（照抄它连一定失败）", "0.0.0.0:7789", "", "", "", true, "通配"},
		{":7789 这种缺主机的也算通配", ":7789", "", "", "", true, "通配"},
		{"只写 :: 同样拒", "::", "", "0.0.0.0:7789", "", true, "通配"},
		{"没端口又没有任何端口可沿用 → 说清缺什么", "game.example.com", "", "", "", true, "没端口"},
		// 本机自测时 -public-addr=127.0.0.1:7789 是合法的（回环也是"一个能连的地址"），
		// 不能一刀切禁掉回环，否则 C0-1 那套本机 TLS 冒烟就没法照着部署口径跑。
		{"回环作为对外地址放行（本机跑通部署口径）", "127.0.0.1:7789", "127.0.0.1:7777", "127.0.0.1:7789", "127.0.0.1:7789", false, ""},
	}
	for _, tc := range cases {
		got, err := PublicAddr(tc.public, tc.listen, tc.tlsListen)
		if tc.wantErr {
			if err == nil {
				t.Errorf("%s: 期望报错，得 %q", tc.name, got)
				continue
			}
			if tc.errHasStr != "" && !strings.Contains(err.Error(), tc.errHasStr) {
				t.Errorf("%s: 报错没提 %q：%v", tc.name, tc.errHasStr, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: 意外报错 %v", tc.name, err)
			continue
		}
		if got != tc.want {
			t.Errorf("%s: 得 %q 期望 %q", tc.name, got, tc.want)
		}
	}
}
