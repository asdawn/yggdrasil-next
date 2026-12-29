// backup.go — P6 C0-3：快照出异地（另一块盘/网络盘）+ 保留策略 + 从异地回滚。
//
// 为什么备份不在服务端进程里做：出盘要碰挂载点和网络凭据，这些东西一旦进了游戏进程，
// 服务端崩了备份也一起崩，而"服务端崩了"正是备份唯一被需要的时刻。所以服务端只保证
// "本机有一盖章的快照"（B3 已有），异地由这条命令 + 定时任务负责。
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"reliquia/server/internal/store"
)

// backupOpts 收着备份/恢复相关开关，免得 main 里散十几个变量。
type backupOpts struct {
	dir           string // -backup-dir
	snap          bool   // -snapshot
	mirror        bool   // -mirror
	label         string // -label
	list          bool   // -list
	restore       string // -restore（本机 savedb/snap）
	restoreBackup string // -restore-backup（异地目录，label 或 latest）
	prune         int    // -prune（本机保留份数）
	keep          int    // -backup-keep
	days          int    // -backup-days
}

func registerBackupFlags(fs *flag.FlagSet) *backupOpts {
	b := &backupOpts{}
	fs.StringVar(&b.dir, "backup-dir", "", "异地快照目录（另一块盘/网络盘/rclone mount）。不给就只在 savedb/snap 里打转，那不叫备份")
	fs.BoolVar(&b.snap, "snapshot", false, "立即做一次全量快照（配 -backup-dir 就顺手出盘）")
	fs.BoolVar(&b.mirror, "mirror", false, "只把已有快照复制到 -backup-dir（-label 缺省=本机最新一份）")
	fs.StringVar(&b.label, "label", "", "快照标签（空=UTC 时间戳 20060102-150405）")
	fs.BoolVar(&b.list, "list", false, "列出快照：本机 + 有 -backup-dir 时连异地一起列，带 sha 校验列")
	fs.StringVar(&b.restore, "restore", "", "回滚到本机 savedb/snap 里的快照（需 -yes）")
	fs.StringVar(&b.restoreBackup, "restore-backup", "", "回滚到 -backup-dir 里的快照（label 或 latest，需 -yes）")
	fs.IntVar(&b.prune, "prune", 14, "本机快照至少保留几份（0=不清理）。与服务端 -snap-keep 同默认值：两者清的是同一个 savedb/snap，写两个数会互相打架")
	fs.IntVar(&b.keep, "backup-keep", 30, "异地至少保留几份（0=不看份数）")
	fs.IntVar(&b.days, "backup-days", 45, "异地超过这几天份的删掉（0=不看天数）")
	return b
}

// requested 是否点名了备份类动作。注意不能用 -prune 的默认值判断：
// 它有缺省 14，一旦进条件，任何 -verify/-report 调用都会顺手清一遍本机快照目录。
func (b *backupOpts) requested() bool {
	return b.list || b.snap || b.mirror || b.restore != "" || b.restoreBackup != "" || b.dir != ""
}

// run 执行快照 / 出盘 / 保留 / 回滚。db 是 savedb 目录。
func (b *backupOpts) run(db string, yes bool) {
	switch {
	case b.restoreBackup != "":
		b.restoreFrom(db, b.dir, b.restoreBackup, yes, "异地")
		return
	case b.restore != "":
		b.restoreFrom(db, store.SnapDir(db), b.restore, yes, "本机")
		return
	}
	switch {
	case b.snap:
		b.snapshot(db)
	case b.mirror:
		b.doMirror(db, b.existingLabel(db))
		b.cleanup(db)
	default:
		b.cleanup(db)
	}
	if b.list {
		b.listAll(db)
	}
}

func (b *backupOpts) snapshot(db string) {
	name, err := store.Snapshot(db, b.label)
	if err != nil {
		fail("快照失败：%v", err)
	}
	line := fmt.Sprintf("已快照 %s → %s", name, filepath.Join(store.SnapDir(db), name))
	if hit := findSnap(mustList(store.SnapDir(db)), name); hit != nil {
		line += fmt.Sprintf("（角色 %d，%.1f KB，sha %s）", hit.Chars, float64(hit.Bytes)/1024, sumMark(*hit))
	}
	fmt.Println(line)
	if b.dir == "" {
		fmt.Println("提示：这份快照还在存档同一块盘上。真出事（盘坏了/误删整目录）时它跟存档一起没——配 -backup-dir 才算出盘。")
		return
	}
	b.doMirror(db, name)
	b.cleanup(db)
}

// existingLabel 给 -mirror 找源：-label 指定，否则取本机最新一份。
func (b *backupOpts) existingLabel(db string) string {
	if b.label != "" {
		return b.label
	}
	ms := mustList(store.SnapDir(db))
	if len(ms) == 0 {
		fail("本机没有快照可镜像（先 -snapshot）")
	}
	return ms[len(ms)-1].Name
}

func (b *backupOpts) doMirror(db, label string) {
	if b.dir == "" {
		fail("-mirror/-snapshot 要出盘就得给 -backup-dir（指向另一块盘或网络盘）")
	}
	n, err := store.Mirror(store.SnapDir(db), b.dir, label)
	if err != nil {
		fail("出盘失败：%v", err)
	}
	fmt.Printf("已出盘 %s → %s（%d 个文件，目标侧 sha 复算通过）\n", label, filepath.Join(b.dir, label), n)
}

// cleanup 按"份数 + 天数"清本机与异地。两份策略分开：本机是缓冲，异地是历史。
func (b *backupOpts) cleanup(db string) {
	if gone, err := store.Prune(store.SnapDir(db), b.prune, 0); err != nil {
		fmt.Fprintf(os.Stderr, "本机快照清理失败：%v\n", err)
	} else if len(gone) > 0 {
		fmt.Printf("本机清掉 %d 份（保留最近 %d）：%s\n", len(gone), b.prune, strings.Join(gone, " "))
	}
	if b.dir == "" {
		return
	}
	gone, err := store.Prune(b.dir, b.keep, b.days)
	if err != nil {
		fmt.Fprintf(os.Stderr, "异地快照清理失败：%v\n", err)
		return
	}
	if len(gone) > 0 {
		fmt.Printf("异地清掉 %d 份（至少 %d 份 / %d 天内）：%s\n", len(gone), b.keep, b.days, strings.Join(gone, " "))
	}
}

func (b *backupOpts) listAll(db string) {
	printSnaps("本机", store.SnapDir(db))
	if b.dir != "" {
		printSnaps("异地", b.dir)
		fmt.Printf("  最近出盘指针 %s = %q\n", filepath.Join(b.dir, store.LatestFile), store.LatestLabel(b.dir))
	}
}

func printSnaps(title, root string) {
	ms, err := store.ListAt(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s快照读取失败：%v\n", title, err)
		return
	}
	fmt.Printf("%s快照 %d 份（%s）：\n", title, len(ms), root)
	for _, m := range ms {
		fmt.Printf("  %-16s 角色 %2d  %8.1f KB  %3d 天前  sha %s", m.Name, m.Chars, float64(m.Bytes)/1024, m.Age, sumMark(m))
		if m.Miss != "" {
			fmt.Printf(" ← %s", m.Miss)
		}
		fmt.Println()
	}
	if len(ms) == 0 {
		fmt.Println("  （空）")
	}
}

func sumMark(m store.Snap) string {
	switch m.Sum {
	case "ok":
		return "✓"
	case "bad":
		return "✗"
	default:
		return "未盖章"
	}
}

// restoreFrom 从某个快照根目录回滚到 db。异地那条路是"存档盘整块没了"的唯一出路，
// 所以这里允许 db 目录不存在（store.RestoreFrom 会建），也不要求里面有旧档。
func (b *backupOpts) restoreFrom(db, root, label string, yes bool, title string) {
	if title == "异地" && root == "" {
		fail("-restore-backup 需要 -backup-dir 指向异地目录")
	}
	if label == "latest" {
		label = store.LatestLabel(root)
		if label == "" {
			fail("%s 里没有 %s 指针（-list 看有什么；-mirror 出盘时会自动写）", root, store.LatestFile)
		}
		fmt.Printf("latest → %s\n", label)
	}
	hit := findSnap(mustList(root), label)
	if hit == nil {
		fail("%s目录没有快照 %q（-list 看可用时点）", title, label)
	}
	if hit.Sum == "bad" {
		fail("这份快照 sha 校验没过（%s）——换一份，别硬回", hit.Miss)
	}
	if hit.Sum == "none" {
		fmt.Println("注：这份快照没有 SHA256SUMS（C0-3 之前打的），跳过校验直接回。")
	}
	if alive(db) {
		fmt.Printf("注意：%s 目录当前就有存档在用——回滚前确认服务端已停（deploy/BACKUP.md §2）\n", db)
	}
	if !yes {
		fmt.Printf("将要：%s（%d 个角色档，%.1f KB，%d 天前）覆盖回 %s\n确认请加 -yes（务必先停服）\n",
			hit.Name, hit.Chars, float64(hit.Bytes)/1024, hit.Age, db)
		os.Exit(3)
	}
	n, err := store.RestoreFrom(hit.Path, db)
	if err != nil {
		fail("回滚中断（已覆盖 %d 个文件）：%v", n, err)
	}
	fmt.Printf("已回滚 %d 个文件（%s快照 %s）\n", n, title, hit.Name)
	fmt.Println("起服后请核三件事：老号能免密进、等级金币对得上、新号还能注册")
}

func alive(db string) bool {
	fs, _ := filepath.Glob(filepath.Join(db, "char_*.json"))
	return len(fs) > 0
}

func mustList(root string) []store.Snap {
	ms, err := store.ListAt(root)
	if err != nil {
		fail("读快照目录 %s：%v", root, err)
	}
	return ms
}

func findSnap(ms []store.Snap, label string) *store.Snap {
	for i := range ms {
		if ms[i].Name == label {
			return &ms[i]
		}
	}
	return nil
}

func fail(f string, a ...any) {
	fmt.Fprintf(os.Stderr, f+"\n", a...)
	os.Exit(1)
}
