// C0-1 内部口径单测：地址→主机名切分与回环判定。
// gate 那条 WARN 和 -require-tls 的启动拦截都建立在这个判断上，
// 判错的后果不是报错，而是"以为只开了本机、其实开到了所有网卡"。
package gate

import "testing"

func TestC0SplitHostAndLoopback(t *testing.T) {
	hosts := map[string]string{
		"127.0.0.1:7789":  "127.0.0.1",
		":7789":           "0.0.0.0", // 空 host = 所有网卡，不是本机
		"[::1]:7789":      "::1",
		"[::]:7789":       "::",
		"game.example.me": "game.example.me",
		"garbage-no-port": "garbage-no-port",
	}
	for addr, want := range hosts {
		if got := splitHost(addr); got != want {
			t.Errorf("splitHost(%q)=%q，应为 %q", addr, got, want)
		}
	}
	loop := map[string]bool{
		"127.0.0.1:7777": true, "localhost:7777": true, "[::1]:1": true,
		":7777": false, "0.0.0.0:7777": false, "[::]:7777": false, "10.0.0.5:7777": false,
		"127.0.0.2:1": true, // 整段 127/8 都是回环，不只是 .1
	}
	for addr, want := range loop {
		if got := IsLoopbackAddr(addr); got != want {
			t.Errorf("IsLoopbackAddr(%q)=%v，应为 %v", addr, got, want)
		}
	}
}
