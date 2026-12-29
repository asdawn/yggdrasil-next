// audit_test.go — P6 B3 判据③的读侧锚：写进去的事件要能按人按类型查回，
// 且一天的流水不会因为跨天/脏行而对不上账。
package audit

import (
	"os"
	"path/filepath"
	"testing"
)

// TestNilSafe 审计关闭（-audit-dir=off）时全链路必须静默通过，不能 panic。
func TestNilSafe(t *testing.T) {
	l, err := New("")
	if err != nil || l != nil {
		t.Fatalf("New(\"\") 应返回 (nil,nil)，得到 (%v,%v)", l, err)
	}
	l.Ev("gold", "alice", map[string]any{"delta": int64(5)}) // 不该 panic
	if n, e := l.Stats(); n != 0 || e != 0 {
		t.Fatalf("nil Stats：%d/%d", n, e)
	}
	if err := l.Close(); err != nil {
		t.Fatalf("nil Close：%v", err)
	}
	if l.Path() != "" {
		t.Fatal("nil Path 应为空串")
	}
}

// TestWriteLoadSummarize 写→回读→按人汇总，含跨天合并、脏行容错、类型过滤。
func TestWriteLoadSummarize(t *testing.T) {
	dir := t.TempDir()
	l, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	l.Ev("gold", "alice", map[string]any{"delta": int64(1000), "reason": "kill"})
	l.Ev("gold", "alice", map[string]any{"delta": int64(-300), "reason": "enhance_fee"})
	l.Ev("gold", "bob", map[string]any{"delta": int64(7)})
	l.Ev("jump", "alice", map[string]any{"from": "royalia", "to": "elfwood"})
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	n, errs := l.Stats()
	if n != 4 || errs != 0 {
		t.Fatalf("Stats=%d/%d，期望 4/0", n, errs)
	}
	if _, err := os.Stat(l.Path()); err != nil {
		t.Fatalf("流水文件缺失：%v", err)
	}

	// 昨天那份也要被读进来（对账跨天，不能只看今天）；
	// 大小写混写（Alice/alice）必须归到同一个人，否则对账把一人拆成两行。
	old := filepath.Join(dir, "audit-20260101.jsonl")
	if err := os.WriteFile(old, []byte(
		`{"ts":"2026-01-01T00:00:00.000Z","kind":"gold","who":"Alice","delta":-200}`+
			"\n不是 JSON\n"+
			`{"ts":"2026-01-01T00:00:01.000Z","kind":"gold","who":"alice","delta":50}`+"\n"), 0640); err != nil {
		t.Fatal(err)
	}

	es, bad, err := Load(l.Path())
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 4 || bad != 0 {
		t.Fatalf("今日回读 %d 条 bad=%d，期望 4/0", len(es), bad)
	}
	if es[0].Who != "alice" || es[0].Kind != "gold" {
		t.Fatalf("首条不对：%+v", es[0])
	}
	if d, ok := es[0].Gold(); !ok || d != 1000 {
		t.Fatalf("delta 解析：%v %v", d, ok)
	}
	if _, ok := es[3].Gold(); ok {
		t.Fatal("jump 事件不该被当成金币事件")
	}

	fs, err := Files(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(fs) != 2 || filepath.Base(fs[0]) != "audit-20260101.jsonl" {
		t.Fatalf("Files 应按名升序（=按天）：%v", fs)
	}

	net, cnt, err := Summarize(dir, []string{"gold"})
	if err != nil {
		t.Fatal(err)
	}
	if net["alice"] != 550 || cnt["alice"] != 4 {
		t.Fatalf("alice 净 %+d（%d 条），期望 +550（4 条）", net["alice"], cnt["alice"])
	}
	if net["bob"] != 7 {
		t.Fatalf("bob 净 %+d，期望 +7", net["bob"])
	}
	// 类型过滤：jump 不产生金币
	if jn, jc, err := Summarize(dir, []string{"jump"}); err != nil || len(jn) != 0 || len(jc) != 0 {
		t.Fatalf("jump 汇总应为空：%v %v %v", jn, jc, err)
	}
}

// TestUnbufferedWrite 每条立即落盘：Write 后不 Close 也能读到（崩溃前的最后一条也在）。
func TestUnbufferedWrite(t *testing.T) {
	dir := t.TempDir()
	l, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	l.Ev("gm", "admin", map[string]any{"cmd": "gold 1"})
	b, err := os.ReadFile(l.Path())
	if err != nil {
		t.Fatal(err)
	}
	if got := len(b); got == 0 {
		t.Fatal("未 Close 就读到空文件（流水被缓冲了？）")
	}
}
