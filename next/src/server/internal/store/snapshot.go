// snapshot.go — P6 B3：存档快照与回滚（JSON 目录轨）。
//
// 口径：快照=把 savedb 根目录下的 char_*.json / accounts.json 整份复制到
// savedb/snap/<UTC 时间戳>/；不做增量、不引第三方，回滚就是反向复制。
// 为什么够用：内测档体量是"每人几 KB × 百人"，全量复制比增量少一半 bug。
// SQLite 轨的快照属部署期（PG 用 pg_dump，见 deploy/），此处只覆盖缺省 JSON。
//
// P6 C0-3 在这条轨上加了三件事，都是"备份存在但没用"的三个坑：
//   - 盖章（SHA256SUMS）：复制过程静默截断/编码损坏时，恢复现场才发现就晚了；
//   - 出盘（Mirror）：snap 躺在 savedb 里，盘死了两者同归——异地目录才是备份；
//   - 按天数保留（Prune 的 days）：只按份数清会让"30 天前那个还没被更新的档"消失。
package store

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// SumFile 快照内的校验清单名（sha256sum -c 可直接吃这格式）。
const SumFile = "SHA256SUMS"

// LatestFile 异地目录里的"最近一份"指针，恢复手册不必抄时间戳。
const LatestFile = "LATEST"

// snapLayout 缺省标签的时间格式（UTC，便于按天检索与保留策略算龄）。
const snapLayout = "20060102-150405"

// SnapDir 快照根目录（savedb/snap）。
func SnapDir(dir string) string { return filepath.Join(dir, "snap") }

// Snap 一个快照的概要。
type Snap struct {
	Name  string
	Path  string
	Chars int
	Bytes int64
	Sum   string // "ok"=校验通过 "none"=无清单（C0-3 之前的老快照）"bad"=内容对不上
	Miss  string // Sum=="bad" 时说明是哪个文件
	Age   int    // 距今天数（标签不可解析时按目录 mtime 算）
}

// Snapshot 全量复制 savedb 下的存档文件到 snap/<label>；label="" 用 UTC 时间戳。
// 返回快照目录名。空目录（无档）也建快照：停服快照的意义是"有这一刻的状态"，
// 哪怕一个号都没有，回滚演练也要能指着它。
func Snapshot(dir, label string) (string, error) {
	if dir == "" {
		return "", fmt.Errorf("snapshot: empty dir")
	}
	if label == "" {
		label = time.Now().UTC().Format(snapLayout)
	}
	if strings.ContainsAny(label, `/\..`) {
		return "", fmt.Errorf("snapshot: 非法标签 %q", label)
	}
	src, err := savedbFiles(dir)
	if err != nil {
		return "", err
	}
	dst := filepath.Join(SnapDir(dir), label)
	if err := os.MkdirAll(dst, 0755); err != nil {
		return "", err
	}
	for _, f := range src {
		if err := copyFile(f, filepath.Join(dst, filepath.Base(f))); err != nil {
			return "", err
		}
	}
	if _, err := Seal(dst); err != nil {
		return "", err
	}
	return label, nil
}

// savedbFiles 列出可快照的存档文件（char_*.json / accounts.json，忽略 snap 与临时文件）。
func savedbFiles(dir string) ([]string, error) {
	es, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range es {
		if e.IsDir() {
			continue
		}
		n := e.Name()
		if strings.HasSuffix(n, ".tmp") {
			continue
		}
		if (strings.HasPrefix(n, "char_") || n == "accounts.json") && strings.HasSuffix(n, ".json") {
			out = append(out, filepath.Join(dir, n))
		}
	}
	sort.Strings(out)
	return out, nil
}

// ListSnaps 按时间戳升序列出 savedb/snap 下的快照（含角色数与字节数）。
func ListSnaps(dir string) ([]Snap, error) { return ListAt(SnapDir(dir)) }

// ListAt 列出任意"快照根目录"下的快照（savedb/snap 与异地目录同结构：一层标签子目录）。
// 有 SHA256SUMS 就顺手复算：备份列表里出现 ✗，比恢复当晚才发现档坏了便宜得多。
func ListAt(root string) ([]Snap, error) {
	es, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Snap
	for _, e := range es {
		if !e.IsDir() {
			continue
		}
		s := Snap{Name: e.Name(), Path: filepath.Join(root, e.Name()), Sum: "none"}
		fs, err := os.ReadDir(s.Path)
		if err != nil {
			return nil, err
		}
		for _, f := range fs {
			if info, err := f.Info(); err == nil {
				if !f.IsDir() && f.Name() != SumFile {
					s.Bytes += info.Size()
				}
				if strings.HasPrefix(f.Name(), "char_") {
					s.Chars++
				}
			}
			if f.Name() == SumFile {
				s.Sum = "ok"
			}
		}
		s.Age = ageDays(e.Name(), s.Path)
		if s.Sum == "ok" {
			if bad, miss, err := verifyDir(s.Path); err != nil {
				s.Sum, s.Miss = "bad", err.Error()
			} else if bad != "" {
				s.Sum, s.Miss = "bad", bad+" "+miss
			}
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// ageDays 快照龄（天）：优先解析标签里的 UTC 时间戳，解析不了退回目录 mtime。
func ageDays(label, path string) int {
	if t, err := time.Parse(snapLayout, label); err == nil {
		return int(time.Since(t).Hours() / 24)
	}
	if info, err := os.Stat(path); err == nil {
		return int(time.Since(info.ModTime()).Hours() / 24)
	}
	return 0
}

// Seal 给快照目录写 SHA256SUMS（列 char_*/accounts.json，忽略清单自身与临时文件）。
// 已存在则重写——快照内容不该变，重写只在"老快照补盖章"时发生。返回盖章文件数。
func Seal(dir string) (int, error) {
	es, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	var b strings.Builder
	n := 0
	for _, e := range es {
		if e.IsDir() || e.Name() == SumFile || strings.HasSuffix(e.Name(), ".tmp") {
			continue
		}
		h, err := sha256File(filepath.Join(dir, e.Name()))
		if err != nil {
			return n, err
		}
		fmt.Fprintf(&b, "%s  %s\n", h, e.Name())
		n++
	}
	if err := os.WriteFile(filepath.Join(dir, SumFile), []byte(b.String()), 0644); err != nil {
		return n, err
	}
	return n, nil
}

// Verify 复算快照目录的 SHA256SUMS；返回（对不上的文件名，原因）。
// 清单缺失不算失败（返回 "",""）：C0-3 之前的老快照本来就没盖章。
func Verify(dir string) (string, string, error) { return verifyDir(dir) }

func verifyDir(dir string) (string, string, error) {
	b, err := os.ReadFile(filepath.Join(dir, SumFile))
	if os.IsNotExist(err) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 2 || len(f[0]) != 64 {
			return "", "", fmt.Errorf("清单行格式不对：%q", line)
		}
		h, err := sha256File(filepath.Join(dir, f[1]))
		if err != nil {
			return f[1], "读取失败", err
		}
		if h != f[0] {
			return f[1], fmt.Sprintf("sha256 不匹配（期望 %s… 实得 %s…）", f[0][:8], h[:8]), nil
		}
	}
	return "", "", nil
}

func sha256File(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Mirror 把 snapRoot/<label> 整份复制到 backupDir/<label>，目标侧复算后写 LATEST 指针。
// 先复制临时目录再改名：异地盘（网络盘/rclone mount）中途掉线时，留下的不是半份快照。
// label="" 表示 snapRoot 本身就是一个标签目录（用于直接镜像异地目录）。
func Mirror(snapRoot, backupDir, label string) (int, error) {
	if snapRoot == "" || backupDir == "" {
		return 0, fmt.Errorf("mirror: 缺来源或目标目录")
	}
	src := filepath.Join(snapRoot, label)
	if label == "" {
		src = snapRoot
		label = filepath.Base(src)
	}
	if inside(snapRoot, backupDir) || samePath(snapRoot, backupDir) {
		return 0, fmt.Errorf("mirror: 异地目录 %s 就在快照目录 %s 里面——同一块盘的同一棵树不叫备份，出事时一起没",
			backupDir, snapRoot)
	}
	if _, err := os.Stat(src); err != nil {
		return 0, fmt.Errorf("mirror: 无快照 %q：%w", label, err)
	}
	tmp := filepath.Join(backupDir, "."+label+".part")
	dst := filepath.Join(backupDir, label)
	if err := os.RemoveAll(tmp); err != nil {
		return 0, err
	}
	if err := os.MkdirAll(tmp, 0755); err != nil {
		return 0, err
	}
	n := 0
	es, err := os.ReadDir(src)
	if err != nil {
		return 0, err
	}
	for _, e := range es {
		if e.IsDir() || strings.HasSuffix(e.Name(), ".tmp") {
			continue
		}
		if err := copyFile(filepath.Join(src, e.Name()), filepath.Join(tmp, e.Name())); err != nil {
			return n, err
		}
		n++
	}
	if bad, why, err := verifyDir(tmp); err != nil || bad != "" {
		return n, fmt.Errorf("mirror: 复制后校验失败 %s %s (%v)", bad, why, err)
	}
	if err := os.RemoveAll(dst); err != nil {
		return n, err
	}
	if err := os.Rename(tmp, dst); err != nil {
		return n, err
	}
	if err := os.WriteFile(filepath.Join(backupDir, LatestFile), []byte(label+"\n"), 0644); err != nil {
		return n, err
	}
	return n, nil
}

func samePath(a, b string) bool {
	ra, err1 := filepath.Abs(a)
	rb, err2 := filepath.Abs(b)
	if err1 != nil || err2 != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return filepath.Clean(ra) == filepath.Clean(rb)
}

// inside 判断 child 是否在 parent 目录下（含不同写法/相对路径）。
func inside(parent, child string) bool {
	p, err := filepath.Abs(parent)
	if err != nil {
		return false
	}
	c, err := filepath.Abs(child)
	if err != nil {
		return false
	}
	p, c = filepath.Clean(p), filepath.Clean(c)
	rel, err := filepath.Rel(p, c)
	if err != nil {
		return strings.HasPrefix(c, p+string(os.PathSeparator))
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && rel != "."
}

// PruneSnaps 只保留最近 keep 份（keep<=0 = 不清理）；返回被删的目录名。
func PruneSnaps(dir string, keep int) ([]string, error) {
	ms, err := ListSnaps(dir)
	if err != nil {
		return nil, err
	}
	return pruneList(ms, keep, 0)
}

// Prune 对任意快照根目录按"份数 + 天数"双限清理：keep=至少保留最近几份，
// days=超过这么多天的才允许被删（0=不看天数）。keep<=0 且 days<=0 时不动。
// 为什么两份都要：只有份数会把日备份挤掉，只有天数会在一天内刷爆盘。
func Prune(root string, keep, days int) ([]string, error) {
	ms, err := ListAt(root)
	if err != nil {
		return nil, err
	}
	return pruneList(ms, keep, days)
}

func pruneList(ms []Snap, keep, days int) ([]string, error) {
	if keep <= 0 && days <= 0 {
		return nil, nil
	}
	var gone []string
	for i, m := range ms {
		if keep > 0 && len(ms)-i <= keep {
			break // 最近的 keep 份永远留
		}
		if days > 0 && m.Age <= days {
			continue // 没到龄的先留着（哪怕超出了份数）
		}
		if err := os.RemoveAll(m.Path); err != nil {
			return gone, err
		}
		gone = append(gone, m.Name)
	}
	return gone, nil
}

// Restore 用 savedb/snap/<label> 覆盖 savedb 根目录（反向复制）。
// 纪律：只覆盖快照里存在的同名文件，不删快照外的档——"回滚"与"清库"必须可分。
// 返回覆盖的文件数。调用方负责确认服务端已停（admin 侧用 -yes 把关）。
func Restore(dir, label string) (int, error) {
	return RestoreFrom(filepath.Join(SnapDir(dir), label), dir)
}

// RestoreFrom 把任意一个快照目录（savedb/snap/<label> 或异地 <backup>/<label>）
// 复制进 dstDir。dstDir 不存在时创建——盘死了 savedb 本来就没了，
// 如果回滚还要求目录已在，就等于逼人手搭目录，最容易在这一步敲错路径。
func RestoreFrom(srcDir, dstDir string) (int, error) {
	es, err := os.ReadDir(srcDir)
	if err != nil {
		return 0, fmt.Errorf("restore: 无快照目录 %q：%w", srcDir, err)
	}
	if bad, why, err := verifyDir(srcDir); err != nil {
		return 0, fmt.Errorf("restore: 快照清单读不了 %v", err)
	} else if bad != "" {
		return 0, fmt.Errorf("restore: 快照已损坏，%s %s——换一份（-list 看 ✗ 标记）", bad, why)
	}
	if err := os.MkdirAll(dstDir, 0755); err != nil {
		return 0, err
	}
	n := 0
	for _, e := range es {
		if e.IsDir() || e.Name() == SumFile || strings.HasSuffix(e.Name(), ".tmp") {
			continue
		}
		if err := copyFile(filepath.Join(srcDir, e.Name()), filepath.Join(dstDir, e.Name())); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// LatestLabel 读快照根目录的 LATEST 指针（异地目录用）；不存在返回空串。
func LatestLabel(root string) string {
	b, err := os.ReadFile(filepath.Join(root, LatestFile))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func copyFile(src, dst string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, b, 0644); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}
