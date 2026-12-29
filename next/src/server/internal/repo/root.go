// Package repo 定位 next 工程根。
package repo

import (
	"os"
	"path/filepath"
	"runtime"
)

const marker = ".next-root"

// Root 返回 next 工程根（含 .next-root）。命令与测试路径均相对此根。
func Root() string {
	if r := walk(callerDir()); r != "" {
		return r
	}
	if wd, err := os.Getwd(); err == nil {
		if r := walk(wd); r != "" {
			return r
		}
	}
	panic("repo: 找不到 next 工程根（向上没有 .next-root）")
}

// GitRoot 返回含 .git 的单体仓库根（工具链/builds 等仍可能在此）。
func GitRoot() string {
	if r := walkGit(callerDir()); r != "" {
		return r
	}
	if wd, err := os.Getwd(); err == nil {
		if r := walkGit(wd); r != "" {
			return r
		}
	}
	return Root()
}

func callerDir() string {
	_, file, _, ok := runtime.Caller(1)
	if !ok {
		return ""
	}
	return filepath.Dir(file)
}

func walk(dir string) string {
	if dir == "" {
		return ""
	}
	for {
		p := filepath.Join(dir, marker)
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

func walkGit(dir string) string {
	if dir == "" {
		return ""
	}
	for {
		git := filepath.Join(dir, ".git")
		if st, err := os.Stat(git); err == nil && (st.IsDir() || st.Mode().IsRegular()) {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}
