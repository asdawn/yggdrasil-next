// snapshot_test.go — P6 B3 判据②的自动化部分：快照/保留/回滚三条路径。
// 真·演练（杀进程→回滚→重进）在 TODO 的 B3 记录里以实测命令留证，这里锁语义。
package store

import (
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return ""
	}
	return string(b)
}

func TestSnapshotRestorePrune(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "char_a.json", `{"name":"A","level":10}`)
	write(t, dir, "accounts.json", `{"a":1}`)
	write(t, dir, "char_a.json.tmp", `半截文件`)           // 不该进快照
	write(t, dir, "notes.txt", `无关文件`)                 // 不该进快照
	os.MkdirAll(filepath.Join(dir, "snap", "旧"), 0755) // 已存在的快照目录，不该被自我包含进新快照

	n1, err := Snapshot(dir, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if n1 != "s1" {
		t.Fatalf("标签没被采用：%q", n1)
	}
	if got := read(t, dir, filepath.Join("snap", "s1", "char_a.json.tmp")); got != "" {
		t.Fatal("临时文件进了快照（回滚会把半截档塞回去）")
	}
	if got := read(t, dir, filepath.Join("snap", "s1", "notes.txt")); got != "" {
		t.Fatal("无关文件进了快照")
	}
	if _, err := os.Stat(filepath.Join(dir, "snap", "s1", "snap")); err == nil {
		t.Fatal("快照把 snap 自身也复制了（会无限自我包含）")
	}
	os.RemoveAll(filepath.Join(dir, "snap", "旧")) // 探针用完，后面的列表/保留断言按 s1、s2 算

	// 存档被改坏 → 回滚应回到 s1 的内容
	write(t, dir, "char_a.json", `{"name":"A","level":1}`)
	if _, err := Snapshot(dir, "s2"); err != nil {
		t.Fatal(err)
	}
	n, err := Restore(dir, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("回滚覆盖 %d 个文件，期望 2（角色档 + 账号表）", n)
	}
	if got := read(t, dir, "char_a.json"); got != `{"name":"A","level":10}` {
		t.Fatalf("回滚后内容不对：%s", got)
	}

	ms, err := ListSnaps(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 2 || ms[0].Name != "s1" || ms[1].Name != "s2" {
		t.Fatalf("快照列表不对：%+v", ms)
	}
	if ms[0].Chars != 1 {
		t.Fatalf("快照角色数统计不对：%+v", ms[0])
	}

	gone, err := PruneSnaps(dir, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(gone) != 1 || gone[0] != "s1" {
		t.Fatalf("保留 1 份时应删最旧：删了 %v", gone)
	}
	if _, err := os.Stat(filepath.Join(SnapDir(dir), "s2")); err != nil {
		t.Fatalf("新快照被误删：%v", err)
	}
	// 回滚不存在的快照必须硬报错（静默成功=演练时以为回滚了）
	if _, err := Restore(dir, "nope"); err == nil {
		t.Fatal("Restore 不存在的快照竟然没报错")
	}
}
