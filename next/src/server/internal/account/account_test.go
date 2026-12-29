// P6 B1：口令摘要与 token 轮换的单元口径（agent 侧端到端在 b1_test.go）。
package account_test

import (
	"strings"
	"testing"

	"reliquia/server/internal/account"
)

func TestHashVerify(t *testing.T) {
	account.SetFastKDF()
	enc, err := account.Hash("hunter22")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(enc, "hunter22") {
		t.Fatal("摘要里出现明文")
	}
	if !strings.HasPrefix(enc, "argon2id$") {
		t.Fatalf("摘要格式应为 argon2id$v=19$m=,t=,p=$salt$hash，got %q", enc)
	}
	if !account.Verify("hunter22", enc) {
		t.Fatal("同口令校验失败")
	}
	if account.Verify("hunter23", enc) {
		t.Fatal("错口令竟然通过")
	}
	// 篡改参数/摘要任一字段都必须拒（否则等于把 KDF 成本交给客户端）
	parts := strings.Split(enc, "$")
	if len(parts) != 5 {
		t.Fatalf("摘要段数异常：%v", parts)
	}
	parts[2] = "m=1,t=1,p=1" // 把成本压到最低再校验
	if account.Verify("hunter22", strings.Join(parts, "$")) {
		t.Fatal("篡改 KDF 参数后仍校验通过")
	}
	enc2, _ := account.Hash("hunter22")
	if enc2 == enc {
		t.Fatal("同口令两次摘要相同（未加盐）")
	}
	if !account.Verify("hunter22", enc2) {
		t.Fatal("第二次摘要校验失败")
	}
	// 空/畸形摘要不能 panic
	for _, bad := range []string{"", "argon2id$", "x$y$z$a$b$c", "argon2id$v=19$m=abc$dd$ee"} {
		if account.Verify("hunter22", bad) {
			t.Fatalf("畸形摘要 %q 竟然通过", bad)
		}
	}
}

func TestStoreTokenLifecycle(t *testing.T) {
	account.SetFastKDF()
	s, err := account.Open("") // "" = 内存表
	if err != nil {
		t.Fatal(err)
	}
	rec, err := s.Create("Tess", "pass-tess")
	if err != nil {
		t.Fatal(err)
	}
	if len(rec.Token) != 64 || rec.TokenVer != 1 {
		t.Fatalf("新建账号应发 32B 随机 token：len=%d ver=%d", len(rec.Token), rec.TokenVer)
	}
	if _, ok := s.CheckToken("  TESS ", rec.Token); !ok {
		t.Fatal("token 校验应按规范化昵称命中")
	}
	if _, ok := s.CheckToken("tess", rec.Token[:60]+"dead"); ok {
		t.Fatal("错 token 竟然通过")
	}
	if _, ok := s.CheckToken("tess", ""); ok {
		t.Fatal("空 token 竟然通过")
	}
	r2, err := s.Rotate("tess")
	if err != nil {
		t.Fatal(err)
	}
	if r2.Token == rec.Token || r2.TokenVer != 2 {
		t.Fatalf("轮换应换值并 +1：%q/%d", r2.Token, r2.TokenVer)
	}
	if _, ok := s.CheckToken("tess", rec.Token); ok {
		t.Fatal("旧 token 轮换后仍可用")
	}
	// 改口令后旧摘要作废，并强制轮换 token（其它端免密随即失效，见 SetPass 注释）
	tok := r2.Token
	if err := s.SetPass("tess", "new-pass-2"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CheckPass("tess", "pass-tess"); err == nil {
		t.Fatal("旧口令仍可用")
	}
	if r3, err := s.CheckPass("tess", "new-pass-2"); err != nil || r3.Token == tok || r3.TokenVer != 3 {
		t.Fatalf("改口令应轮换 token：%+v %v", r3, err)
	}
	if _, ok := s.CheckToken("tess", tok); ok {
		t.Fatal("改口令后的旧 token 仍可用")
	}
	// 不存在的账号 / 非法参数
	if _, err := s.Create("t", "pass-tess"); err != account.ErrBadName {
		t.Fatalf("1 字符昵称应 ErrBadName，got %v", err)
	}
	if _, err := s.Create("other", "123"); err != account.ErrBadShort {
		t.Fatalf("短口令应 ErrBadShort，got %v", err)
	}
	if _, err := s.CheckPass("ghost", "whatever1"); err != account.ErrUnknown {
		t.Fatalf("未知账号应 ErrUnknown，got %v", err)
	}
	if _, err := s.CheckPass("tess", "nope-nope"); err != account.ErrBadPass {
		t.Fatalf("错口令应 ErrBadPass，got %v", err)
	}
}
