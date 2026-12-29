package dataspec

import (
	"fmt"
	"sync/atomic"
)

// NextStore 持有当前已发布的 next 规则包（不可变指针交换）。
type NextStore struct {
	v atomic.Pointer[NextPack]
}

// Pin 返回当前包；无包时 Lease.Pack == nil。
type Lease struct {
	Pack *NextPack
}

func (s *NextStore) Pin() Lease {
	return Lease{Pack: s.v.Load()}
}

// Publish 仅当 expectedDigest 与当前 rules 一致（或首次空）时切换。
// 失败不改指针——调用方继续用旧 Pin（B02 热更失败保旧快照）。
func (s *NextStore) Publish(candidate *NextPack, expectedDigest string) error {
	if candidate == nil {
		return fmt.Errorf("Publish: candidate nil")
	}
	cur := s.v.Load()
	if cur == nil {
		if expectedDigest != "" && expectedDigest != candidate.RulesDigest {
			return fmt.Errorf("Publish: 空库 expected=%s ≠ candidate=%s", expectedDigest, candidate.RulesDigest)
		}
		s.v.Store(candidate)
		return nil
	}
	if cur.RulesDigest != expectedDigest {
		return fmt.Errorf("Publish: 期望 rules=%s 实际=%s（未切换）", expectedDigest, cur.RulesDigest)
	}
	// M0：在线热更仅允许 display/assets 相同且 ABI 相同的规则更新；否则要求重启。
	if candidate.Manifest.RuleABI != cur.Manifest.RuleABI ||
		candidate.DisplayDigest != cur.DisplayDigest ||
		candidate.AssetsDigest != cur.AssetsDigest {
		return fmt.Errorf("RESTART_REQUIRED: ABI/display/assets 变化，拒绝热更")
	}
	if candidate.Manifest.Release <= cur.Manifest.Release {
		return fmt.Errorf("Publish: release %d 未递增（当前 %d）", candidate.Manifest.Release, cur.Manifest.Release)
	}
	s.v.Store(candidate)
	return nil
}
