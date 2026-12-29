// c0_backup_test.go — P6 C0-3 判据的自动化部分：盖章、出盘、按天数保留、从异地回滚到空目录。
// 真·删库演练（mv savedb → 起服 → 老号能进）记在 deploy/BACKUP.md §4，这里锁语义。
package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestC0SnapshotSealsChecksums(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "char_a.json", `{"name":"A","level":42}`)
	write(t, dir, "accounts.json", `{"a":1}`)

	if _, err := Snapshot(dir, "s1"); err != nil {
		t.Fatal(err)
	}
	snapDir := filepath.Join(SnapDir(dir), "s1")
	if _, err := os.Stat(filepath.Join(snapDir, SumFile)); err != nil {
		t.Fatalf("快照没盖章：%v", err)
	}
	ms, err := ListAt(SnapDir(dir))
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 1 || ms[0].Sum != "ok" {
		t.Fatalf("盖章快照应校验通过：%+v", ms)
	}
	// 清单本身不该被列进校验（否则永远对不上）
	b, _ := os.ReadFile(filepath.Join(snapDir, SumFile))
	if strings.Contains(string(b), SumFile) {
		t.Fatalf("清单把自身也算进去了：%s", b)
	}

	// 静默损坏：网络盘掉一次包就可能出现。列表要标 ✗，回滚要硬报错。
	write(t, dir, "char_b.json", `{"name":"B"}`)
	if _, err := Snapshot(dir, "s2"); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(SnapDir(dir), "s2", "char_b.json")
	if err := os.WriteFile(bad, []byte(`{"name":"B"`), 0644); err != nil { // 截断
		t.Fatal(err)
	}
	ms, _ = ListAt(SnapDir(dir))
	var hit *Snap
	for i := range ms {
		if ms[i].Name == "s2" {
			hit = &ms[i]
		}
	}
	if hit == nil || hit.Sum != "bad" || !strings.Contains(hit.Miss, "char_b.json") {
		t.Fatalf("损坏的快照要标 ✗ 并指出文件：%+v", hit)
	}
	if _, err := RestoreFrom(filepath.Join(SnapDir(dir), "s2"), t.TempDir()); err == nil ||
		!strings.Contains(err.Error(), "快照已损坏") {
		t.Fatalf("从损坏快照回滚必须硬报错，得：%v", err)
	}
	// 好的一份仍能回
	if _, err := RestoreFrom(filepath.Join(SnapDir(dir), "s1"), dir); err != nil {
		t.Fatalf("正常回滚报错：%v", err)
	}
}

func TestC0MirrorOffSite(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "char_a.json", `{"name":"A","level":7}`)
	if _, err := Snapshot(dir, "s1"); err != nil {
		t.Fatal(err)
	}
	bak := filepath.Join(t.TempDir(), "reliquia-bak") // 另一块盘的语义：路径与 savedb 无父子关系
	n, err := Mirror(SnapDir(dir), bak, "s1")
	if err != nil {
		t.Fatalf("出盘失败：%v", err)
	}
	if n != 2 { // 只有角色档 + SHA256SUMS（accounts.json 这份档里本来就没有）
		t.Fatalf("复制了 %d 个文件，期望 2（角色档 + 清单）", n)
	}
	if got := read(t, bak, filepath.Join("s1", "char_a.json")); got != `{"name":"A","level":7}` {
		t.Fatalf("异地内容不对：%q", got)
	}
	if _, err := os.Stat(filepath.Join(bak, "s1", SumFile)); err != nil {
		t.Fatalf("异地要带清单（rclone 半截上传时靠它判废）：%v", err)
	}
	if LatestLabel(bak) != "s1" {
		t.Fatalf("LATEST 指针不对：%q", LatestLabel(bak))
	}
	// 异地的目录结构就是"一层标签目录"，所以 -list -backup-dir 能直接列
	ms, err := ListAt(bak)
	if err != nil || len(ms) != 1 || ms[0].Sum != "ok" {
		t.Fatalf("异地列表不对：%+v err=%v", ms, err)
	}

	// 异地目录指向快照自己里面 = 同一块盘的同一棵树，不叫备份，要拦住
	if _, err := Mirror(SnapDir(dir), filepath.Join(SnapDir(dir), "x"), "s1"); err == nil ||
		!strings.Contains(err.Error(), "不叫备份") {
		t.Fatalf("把备份目录套在快照里应报错，得：%v", err)
	}
	// 直接指到快照根上也不行：镜像出来的标签目录会落回原树
	if _, err := Mirror(SnapDir(dir), SnapDir(dir), "s1"); err == nil {
		t.Fatal("异地目录等于快照目录时应报错")
	}
	// 没有的标签要报错而不是建个空目录
	if _, err := Mirror(SnapDir(dir), bak, "nope"); err == nil {
		t.Fatal("镜像不存在的快照没报错")
	}
}

func TestC0PruneKeepAndDays(t *testing.T) {
	root := t.TempDir()
	now := time.Now().UTC()
	mk := func(d int) string {
		label := now.AddDate(0, 0, -d).Format(snapLayout)
		if err := os.MkdirAll(filepath.Join(root, label), 0755); err != nil {
			t.Fatal(err)
		}
		write(t, root, filepath.Join(label, "char_a.json"), `{"name":"A"}`)
		return label
	}
	old := mk(60) // 60 天前
	mid := mk(10) // 10 天前
	newer := mk(2)
	newest := mk(0)

	// 只给份数：等价于老行为，删最旧
	gone, err := Prune(root, 3, 0)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(gone, ",") != old {
		t.Fatalf("keep=3 应删最旧一份，删了 %v", gone)
	}
	// 天数+份数：60 天前那份已被删；剩下 3 份里只有 10 天前那超过 5 天，但它是"最近 3 份"以内 → 留
	if _, err := Prune(root, 3, 5); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{mid, newer, newest} {
		if _, err := os.Stat(filepath.Join(root, want)); err != nil {
			t.Fatalf("keep 之内的不该删：%v", err)
		}
	}
	// keep=0 时只看天数：10 天前与新建的 8 天前那两份都超龄
	if _, err := mkDay(root, 8); err != nil {
		t.Fatal(err)
	}
	gone, err = Prune(root, 0, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(gone) != 2 {
		t.Fatalf("keep=0/days=5 应删掉超龄的两份，删了 %v", gone)
	}
	// 两个都不给 = 不动
	before, _ := os.ReadDir(root)
	if _, err := Prune(root, 0, 0); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadDir(root)
	if len(before) != len(after) {
		t.Fatalf("keep=0 days=0 不该清理：%v → %v", before, after)
	}
}

// mkDay 在 root 里造一个 N 天前时间戳的快照目录（返回标签）。
func mkDay(root string, d int) (string, error) {
	label := time.Now().UTC().AddDate(0, 0, -d).Format(snapLayout)
	if err := os.MkdirAll(filepath.Join(root, label), 0755); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(root, label, "char_a.json"), []byte(`{"name":"A"}`), 0644); err != nil {
		return "", err
	}
	return label, nil
}

func TestC0RestoreIntoMissingDir(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "char_a.json", `{"name":"A","level":9,"gold":1234}`)
	if _, err := Snapshot(dir, "s1"); err != nil {
		t.Fatal(err)
	}
	bak := filepath.Join(t.TempDir(), "bak")
	if _, err := Mirror(SnapDir(dir), bak, "s1"); err != nil {
		t.Fatal(err)
	}

	// 灾难现场：整块盘没了 → savedb 目录不存在。回滚必须能建目录。
	fresh := filepath.Join(t.TempDir(), "savedb-new")
	if _, err := os.Stat(fresh); !os.IsNotExist(err) {
		t.Fatal("目标目录本就不该存在")
	}
	n, err := RestoreFrom(filepath.Join(bak, "s1"), fresh)
	if err != nil {
		t.Fatalf("从异地回滚到不存在的目录应能建：%v", err)
	}
	if n != 1 {
		t.Fatalf("覆盖 %d 个文件，期望 1", n)
	}
	if got := read(t, fresh, "char_a.json"); !strings.Contains(got, `"level":9`) {
		t.Fatalf("回滚内容不对：%q", got)
	}
	// 清单不该被复制进 savedb（它不属于存档文件）
	if got := read(t, fresh, SumFile); got != "" {
		t.Fatal("SHA256SUMS 被当存档文件回滚进了 savedb")
	}
	// RestoreFrom 的源不存在时报错带路径，方便抄错命令时定位
	if _, err := RestoreFrom(filepath.Join(bak, "nope"), fresh); err == nil ||
		!strings.Contains(err.Error(), "nope") {
		t.Fatalf("源目录不存在要在错误里带上路径：%v", err)
	}
}
