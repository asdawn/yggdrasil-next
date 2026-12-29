// P6 C0-5 账号自助：改口令必须验旧口令、改完必须让旧凭证失效；注销必须真把记录摘掉。
// 端到端（协议帧 + 断连时序）在 agent/c05_test.go。
package account_test

import (
	"errors"
	"testing"

	"reliquia/server/internal/account"
)

func TestC05ChangePassVerifiesOldAndRotates(t *testing.T) {
	account.SetFastKDF()
	path := t.TempDir() + "/accounts.json"
	s, err := account.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	old, err := s.Create("Tess", "old-pass-1")
	if err != nil {
		t.Fatal(err)
	}

	// 旧口令不对 → ErrBadPass，且什么都不改（token/摘要原样）
	if _, err := s.ChangePass("Tess", "wrong-old", "new-pass-2"); !errors.Is(err, account.ErrBadPass) {
		t.Fatalf("错旧口令应 ErrBadPass，got %v", err)
	}
	if r, _ := s.Get("tess"); r.Token != old.Token || r.TokenVer != old.TokenVer {
		t.Fatal("改密失败却动了 token（失败必须零副作用，否则玩家被莫名踢下线）")
	}
	// 太短 → ErrBadShort
	if _, err := s.ChangePass("Tess", "old-pass-1", "123"); !errors.Is(err, account.ErrBadShort) {
		t.Fatalf("短新口令应 ErrBadShort，got %v", err)
	}
	// 新旧相同 → ErrSamePass：这条不是洁癖，"改过了"的假象在口令已泄漏时最危险
	if _, err := s.ChangePass("Tess", "old-pass-1", "old-pass-1"); !errors.Is(err, account.ErrSamePass) {
		t.Fatalf("新旧相同应 ErrSamePass，got %v", err)
	}
	// 成功：摘要换、token 轮换、版本号 +1
	rec, err := s.ChangePass("  TESS ", "old-pass-1", "new-pass-2")
	if err != nil {
		t.Fatal(err)
	}
	if rec.Token == old.Token || rec.TokenVer != old.TokenVer+1 {
		t.Fatalf("改密后应轮换 token：old=%q… ver=%d new=%q… ver=%d",
			old.Token[:8], old.TokenVer, rec.Token[:8], rec.TokenVer)
	}
	if _, ok := s.CheckToken("tess", old.Token); ok {
		t.Fatal("旧 token 改密后仍可用（其它端不会被踢下来）")
	}
	if _, err := s.CheckPass("tess", "old-pass-1"); !errors.Is(err, account.ErrBadPass) {
		t.Fatalf("旧口令应失效，got %v", err)
	}
	if _, err := s.CheckPass("tess", "new-pass-2"); err != nil {
		t.Fatalf("新口令应可登录：判据本体，got %v", err)
	}

	// 落盘要真的换掉（内存改了、文件没换 = 重启回到旧口令）
	again, err := account.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := again.CheckPass("tess", "new-pass-2"); err != nil {
		t.Fatalf("重开文件后新口令不认：flush 没生效，got %v", err)
	}
}

func TestC05DeleteRemovesRecord(t *testing.T) {
	account.SetFastKDF()
	path := t.TempDir() + "/accounts.json"
	s, err := account.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create("Ghost", "pass-ghost"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create("Alive", "pass-alive"); err != nil {
		t.Fatal(err)
	}
	rec, err := s.Delete("GHOST ")
	if err != nil {
		t.Fatalf("注销应返回被删记录给审计，got %v", err)
	}
	if rec.Name != "ghost" || rec.Display != "Ghost" {
		t.Fatalf("被删记录字段不对：%+v", rec)
	}
	if _, ok := s.Get("ghost"); ok {
		t.Fatal("记录还在表里")
	}
	if s.Count() != 1 {
		t.Fatalf("只该删掉一条，Count=%d", s.Count())
	}
	if _, err := s.Delete("ghost"); !errors.Is(err, account.ErrUnknown) {
		t.Fatalf("重复注销应 ErrUnknown，got %v", err)
	}
	// 免密口也要一起关门：注销后 token 不该还能命中
	if _, err := s.ChangePass("ghost", "x", "pass-xxxxxx"); !errors.Is(err, account.ErrUnknown) {
		t.Fatalf("注销后改密应 ErrUnknown，got %v", err)
	}
	if again, err := account.Open(path); err != nil {
		t.Fatal(err)
	} else if _, ok := again.Get("ghost"); ok {
		t.Fatal("注销没落盘（重启后账号复活）")
	} else if _, err := again.CheckPass("alive", "pass-alive"); err != nil {
		t.Fatalf("别人的账号被牵连了：got %v", err)
	}
}
