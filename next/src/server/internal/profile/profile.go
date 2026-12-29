// Package profile 在 flag.Parse 之后、任何摘要/日志/库操作之前分派 legacy / next。
package profile

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	Legacy = "legacy"
	Next   = "next"
)

var worldRE = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

// Flags 是 Resolve 需要的已解析参数（只读）。
type Flags struct {
	Profile   string
	World     string
	Dataspec  string
	Maps      string
	Listen    string
	HTTP      string
	Store     string
	SaveDB    string
	LogDir    string
	InitNext  bool
	AllowGM   bool
	Accounts  string
	Lua       string
	Visited   map[string]bool // flag.Visit 名称集合；nil 表示未知
	// DigestOnly：-print-digest / -export-display 等只读路径，不要求 world/存档/监听。
	DigestOnly bool
}

// Config 是分派后的启动配置。
type Config struct {
	Profile  string
	World    string
	Dataspec string // 绝对路径
	Maps     []string
	Listen   string
	HTTP     string
	Store    string
	SaveDB   string // 绝对路径；next 独占世界根
	LogDir   string
	InitNext bool
}

// Resolve 校验并规范化。profile 空串视作 legacy。
func Resolve(f Flags) (Config, error) {
	p := strings.TrimSpace(f.Profile)
	if p == "" {
		p = Legacy
	}
	switch p {
	case Legacy:
		return resolveLegacy(f)
	case Next:
		return resolveNext(f)
	default:
		return Config{}, fmt.Errorf("未知 -profile=%q（仅 legacy|next）", p)
	}
}

func resolveLegacy(f Flags) (Config, error) {
	if f.Visited != nil {
		if f.Visited["world"] && strings.TrimSpace(f.World) != "" {
			return Config{}, fmt.Errorf("legacy 拒绝 -world（next 专属）")
		}
		if f.Visited["init-next"] && f.InitNext {
			return Config{}, fmt.Errorf("legacy 拒绝 -init-next")
		}
	}
	ds, err := absExistingDir(f.Dataspec, "dataspec")
	if err != nil {
		return Config{}, err
	}
	maps := splitMaps(f.Maps)
	if len(maps) == 0 {
		return Config{}, fmt.Errorf("legacy -maps 不能为空")
	}
	return Config{
		Profile:  Legacy,
		Dataspec: ds,
		Maps:     maps,
		Listen:   f.Listen,
		HTTP:     f.HTTP,
		Store:    f.Store,
		SaveDB:   f.SaveDB,
		LogDir:   f.LogDir,
	}, nil
}

func resolveNext(f Flags) (Config, error) {
	if f.AllowGM {
		return Config{}, fmt.Errorf("next 禁用 -allow-gm")
	}
	if f.Visited != nil && f.Visited["lua"] && strings.TrimSpace(f.Lua) != "" {
		return Config{}, fmt.Errorf("next 禁用 -lua")
	}
	if f.Visited != nil && f.Visited["accounts"] && strings.TrimSpace(f.Accounts) != "" && f.Accounts != "off" {
		return Config{}, fmt.Errorf("next 禁用旧 -accounts 路径")
	}
	ds, err := absExistingDir(f.Dataspec, "dataspec")
	if err != nil {
		return Config{}, err
	}
	if err := rejectLegacyDataspecRoot(ds); err != nil {
		return Config{}, err
	}
	if f.DigestOnly {
		return Config{Profile: Next, Dataspec: ds}, nil
	}
	world := strings.TrimSpace(f.World)
	if world == "" {
		return Config{}, fmt.Errorf("next 必填 -world（[a-z][a-z0-9_-]{0,31}）")
	}
	if !worldRE.MatchString(world) {
		return Config{}, fmt.Errorf("next -world=%q 非法", world)
	}
	maps := splitMaps(f.Maps)
	if len(maps) == 0 {
		return Config{}, fmt.Errorf("next -maps 不能为空")
	}
	if maps[0] != "royalia" {
		return Config{}, fmt.Errorf("next 首图必须是出生图 royalia，收到 %q", maps[0])
	}
	seen := map[string]bool{}
	for _, m := range maps {
		if m == "" {
			return Config{}, fmt.Errorf("next -maps 含空键")
		}
		if seen[m] {
			return Config{}, fmt.Errorf("next -maps 重复键 %q", m)
		}
		seen[m] = true
	}
	store := strings.TrimSpace(f.Store)
	if store != "sqlite" {
		return Config{}, fmt.Errorf("next 必须 -store sqlite，收到 %q", store)
	}
	if strings.TrimSpace(f.Listen) == "" || strings.TrimSpace(f.HTTP) == "" {
		return Config{}, fmt.Errorf("next 必填 -listen 与 -http")
	}
	save, err := absPath(f.SaveDB)
	if err != nil {
		return Config{}, fmt.Errorf("next -savedb: %w", err)
	}
	if save == "" {
		return Config{}, fmt.Errorf("next 必填独占 -savedb 根")
	}
	if err := rejectLegacySaveRoot(save); err != nil {
		return Config{}, err
	}
	if sameOrNested(ds, save) {
		return Config{}, fmt.Errorf("next 表根与存档根不可相同或嵌套：%s / %s", ds, save)
	}
	st, err := os.Stat(save)
	if err != nil {
		if os.IsNotExist(err) {
			if !f.InitNext {
				return Config{}, fmt.Errorf("next 存档根不存在：%s（首次须 -init-next）", save)
			}
		} else {
			return Config{}, err
		}
	} else if !st.IsDir() {
		return Config{}, fmt.Errorf("next -savedb 不是目录：%s", save)
	} else if !f.InitNext {
		if err := rejectLegacyLayoutInSave(save); err != nil {
			return Config{}, err
		}
	}
	logDir := f.LogDir
	if logDir != "" && logDir != "off" && logDir != "none" {
		logDir, err = absPath(logDir)
		if err != nil {
			return Config{}, err
		}
	}
	return Config{
		Profile:  Next,
		World:    world,
		Dataspec: ds,
		Maps:     maps,
		Listen:   f.Listen,
		HTTP:     f.HTTP,
		Store:    store,
		SaveDB:   save,
		LogDir:   logDir,
		InitNext: f.InitNext,
	}, nil
}

func splitMaps(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func absPath(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", nil
	}
	return filepath.Abs(p)
}

func absExistingDir(p, label string) (string, error) {
	a, err := absPath(p)
	if err != nil {
		return "", err
	}
	if a == "" {
		return "", fmt.Errorf("%s 路径为空", label)
	}
	st, err := os.Stat(a)
	if err != nil {
		return "", fmt.Errorf("%s %s: %w", label, a, err)
	}
	if !st.IsDir() {
		return "", fmt.Errorf("%s 不是目录：%s", label, a)
	}
	return a, nil
}

func rejectLegacyDataspecRoot(abs string) error {
	base := strings.ToLower(filepath.Base(abs))
	if base == "dataspec" || base == "dataspec_p3" {
		return fmt.Errorf("next 禁止指向旧表根 %s", abs)
	}
	return nil
}

func rejectLegacySaveRoot(abs string) error {
	base := strings.ToLower(filepath.Base(abs))
	if base == "savedb" {
		// server/savedb 或任意 …/savedb
		return fmt.Errorf("next 禁止复用旧存档目录名 savedb：%s", abs)
	}
	// 旧 sqlite 文件名痕迹
	if _, err := os.Stat(filepath.Join(abs, "reliquia.db")); err == nil {
		return fmt.Errorf("next 存档根含旧 reliquia.db，拒绝：%s", abs)
	}
	if _, err := os.Stat(filepath.Join(abs, "accounts.json")); err == nil {
		return fmt.Errorf("next 存档根含旧 accounts.json，拒绝：%s", abs)
	}
	return nil
}

func rejectLegacyLayoutInSave(abs string) error {
	return rejectLegacySaveRoot(abs)
}

func sameOrNested(a, b string) bool {
	a = filepath.Clean(a)
	b = filepath.Clean(b)
	if strings.EqualFold(a, b) {
		return true
	}
	sep := string(os.PathSeparator)
	al, bl := strings.ToLower(a), strings.ToLower(b)
	return strings.HasPrefix(bl, al+sep) || strings.HasPrefix(al, bl+sep)
}

// VisitedFromFlag 把 flag.Visit 名字收成集合，便于测试注入。
func VisitedFromFlag(names ...string) map[string]bool {
	m := map[string]bool{}
	for _, n := range names {
		m[n] = true
	}
	return m
}
