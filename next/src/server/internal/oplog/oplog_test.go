// oplog_test.go — P6 B4 判据：日志分级、按天轮转、重启不丢、超期清理。
package oplog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeNow 可控时钟（轮转只能靠它复现"跨天"）。
func fakeNow(t *testing.T, s string) func() time.Time {
	t.Helper()
	tv, err := time.ParseInLocation("2006-01-02 15:04:05", s, time.Local)
	if err != nil {
		t.Fatal(err)
	}
	return func() time.Time { return tv }
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return string(b)
}

func TestLevelFilter(t *testing.T) {
	dir := t.TempDir()
	now := fakeNow(t, "2026-12-12 10:00:00")
	lg, s := New(Options{Dir: dir, Level: Warn, Prefix: "reliquia ", Now: now})
	lg.Printf("ready on 127.0.0.1")    // INFO → 挡
	lg.Printf("DEBUG 细节 %d", 1)        // 挡
	lg.Printf("WARN 快照失败")             // 收
	lg.Printf("ERROR 存档不可用")           // 收
	lg.Printf("gate listening warn=0") // 正文里的 warn 不是级别 → INFO → 挡
	n, muted, errs, _ := s.Stats()
	if n != 2 || muted != 3 || errs != 0 {
		t.Fatalf("写出 %d 挡掉 %d 失败 %d，期望 2/3/0", n, muted, errs)
	}
	got := readFile(t, s.Path())
	if !strings.Contains(got, "WARN 快照失败") || !strings.Contains(got, "ERROR 存档不可用") {
		t.Fatalf("该写的没写：%s", got)
	}
	if strings.Contains(got, "ready on") || strings.Contains(got, "warn=0") {
		t.Fatalf("级别误判：%s", got)
	}
	if !strings.HasPrefix(got, "2026/12/12 10:00:00 reliquia WARN") {
		t.Fatalf("行首缺时间戳/前缀：%s", got)
	}
	// 运行期放开级别（GM loglevel debug）
	s.SetLevel(Debug)
	lg.Printf("DEBUG 现在能看见了")
	if !strings.Contains(readFile(t, s.Path()), "DEBUG 现在能看见了") {
		t.Fatal("SetLevel 没生效")
	}
	if p := s.CurLevel(); p != Debug {
		t.Fatalf("CurLevel=%v", p)
	}
	if _, err := ParseLevel("trace"); err == nil {
		t.Fatal("未知级别应报错（拼错 -log-level 不该静默按 info 跑）")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestRotateAppendAndPrune(t *testing.T) {
	dir := t.TempDir()
	d1 := fakeNow(t, "2026-12-11 23:59:00")
	lg, s := New(Options{Dir: dir, Level: Info, Prefix: "reliquia ", Now: d1})
	lg.Printf("第一天")
	p1 := filepath.Join(dir, "reliquia-20261211.log")
	if s.Path() != p1 {
		t.Fatalf("首日文件路径 %q", s.Path())
	}

	// 跨天：换新文件，旧文件保留
	s.o.Now = fakeNow(t, "2026-12-12 00:01:00")
	lg.Printf("第二天")
	p2 := filepath.Join(dir, "reliquia-20261212.log")
	if s.Path() != p2 {
		t.Fatalf("跨天没切文件：%q", s.Path())
	}
	if !strings.Contains(readFile(t, p1), "第一天") || !strings.Contains(readFile(t, p2), "第二天") {
		t.Fatal("跨天内容串了")
	}
	_, _, _, rot := s.Stats()
	if rot != 2 {
		t.Fatalf("轮转次数 %d，期望 2", rot)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("重复 Close：%v", err)
	}

	// 重启（同一天）必须追加，不能把已有日志截掉
	lg2, s2 := New(Options{Dir: dir, Level: Info, Prefix: "reliquia ", Now: fakeNow(t, "2026-12-12 09:00:00")})
	lg2.Printf("重启后")
	if got := readFile(t, p2); !strings.Contains(got, "第二天") || !strings.Contains(got, "重启后") {
		t.Fatalf("重启把当天日志覆盖了：%s", got)
	}
	_ = s2.Close()

	// 超期清理：留 1 份 → 只剩最新
	lg3, s3 := New(Options{Dir: dir, Level: Info, Prefix: "reliquia ", Keep: 1, Now: fakeNow(t, "2026-12-12 10:00:00")})
	lg3.Printf("清理演练")
	if _, err := os.Stat(p1); !os.IsNotExist(err) {
		t.Fatal("Keep=1 时旧文件应被删除")
	}
	if !strings.Contains(readFile(t, p2), "清理演练") {
		t.Fatal("清理时把当前文件也弄坏了")
	}
	_ = s3.Close()

	// dir="" = 不落盘（测试/开发用），但不能报错
	lg4, s4 := New(Options{Level: Error, Mirror: false})
	lg4.Printf("INFO 不该炸")
	if p := s4.Path(); p != "" {
		t.Fatalf("未落盘却返回路径 %q", p)
	}
}
