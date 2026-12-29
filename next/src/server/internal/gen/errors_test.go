// P6 §7 切口 1 的对账锚：客户端文案表必须与服务端错误码目录一一对应。
// 背景：err21~26 此前在客户端完全静默（server_error 信号有发无接），
// 光有 toast 也白搭——文案表少一行，玩家就看到"错误码 24：（空）"。
package gen

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"

	"reliquia/server/internal/testrepo"
)

func TestErrorCatalogSane(t *testing.T) {
	seen := map[uint16]bool{}
	for code := range ErrorCatalog {
		if seen[code] {
			t.Fatalf("duplicate code %d", code)
		}
		seen[code] = true
		if code == 0 || code > 255 {
			t.Fatalf("code %d out of u8-ish range", code)
		}
	}
	if ErrAuthFailed != 8 {
		t.Fatalf("ErrAuthFailed=%d（客户端清 token 的分支按 8 写死）", ErrAuthFailed)
	}
}

func TestClientErrorTableMatchesCatalog(t *testing.T) {
	p := filepath.Join(testrepo.Client(t), "src", "godot", "ui_data.gd")
	src, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("读客户端文案表失败（ui_data.gd 未生成？）: %v", err)
	}
	block := regexp.MustCompile(`(?s)const ERRORS := \{(.*?)\n\}`).FindStringSubmatch(string(src))
	if block == nil {
		t.Fatal("ui_data.gd 里没有 const ERRORS 表：跑 node tools/godot/uidata2gd.mjs")
	}
	rows := regexp.MustCompile(`(?m)^\s*(\d+):\s*"([^"]+)"`).FindAllStringSubmatch(block[1], -1)
	client := map[uint16]string{}
	for _, r := range rows {
		n, _ := strconv.Atoi(r[1])
		if r[2] == "" {
			t.Fatalf("错误码 %d 文案为空", n)
		}
		client[uint16(n)] = r[2]
	}
	if len(client) != len(rows) {
		t.Fatal("客户端文案表有重复码")
	}
	for code := range ErrorCatalog {
		if _, ok := client[code]; !ok {
			t.Fatalf("服务端有 code %d（%s），客户端无文案", code, ErrorCatalog[code])
		}
	}
	for code := range client {
		if _, ok := ErrorCatalog[code]; !ok {
			t.Fatalf("客户端文案表多出未知码 %d（服务端从未发过）", code)
		}
	}
}
