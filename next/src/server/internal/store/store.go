// Package store 角色存盘抽象（完整实现计划 D2 双轨）：
// JSON 文件（现状，缺省）与 SQLite（modernc 零 CGO）实现同一 BlobStore；
// PG schema 属部署期（docs 见 deploy/schema_postgres.sql，表结构与本库对齐）。
package store

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// BlobStore 以规范化 cred 为键存角色 JSON 原文（字段演进不动存储层）。
type BlobStore interface {
	Load(cred string) (blob []byte, found bool, err error)
	Save(cred string, blob []byte) error
	Delete(cred string) error
	Close() error
}

// NormCred 账号名规范化（文件名安全 + 大小写不敏感）。
func NormCred(cred string) string {
	safe := strings.NewReplacer("/", "_", "\\", "_", "..", "_", ":", "_").Replace(strings.ToLower(strings.TrimSpace(cred)))
	if safe == "" {
		safe = "unnamed"
	}
	return safe
}

// ---------- 内存（测试/无存盘模式） ----------

type memStore struct {
	mu sync.Mutex
	m  map[string][]byte
}

// NewMem 返回进程内存储（不落盘，单测/演示用）。
func NewMem() BlobStore { return &memStore{m: map[string][]byte{}} }

func (s *memStore) Load(cred string) ([]byte, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.m[NormCred(cred)]
	if !ok {
		return nil, false, nil
	}
	return append([]byte(nil), b...), true, nil
}

func (s *memStore) Save(cred string, blob []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[NormCred(cred)] = append([]byte(nil), blob...)
	return nil
}

func (s *memStore) Delete(cred string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, NormCred(cred))
	return nil
}

func (s *memStore) Close() error { return nil }

// ---------- JSON 目录（现状行为，原子写） ----------

type jsonStore struct {
	dir string
}

// NewJSON 角色 JSON 存盘目录（char_<cred>.json）。
func NewJSON(dir string) (BlobStore, error) {
	if dir == "" {
		return nil, fmt.Errorf("store: empty dir")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, err
	}
	return &jsonStore{dir: dir}, nil
}

func (s *jsonStore) path(cred string) string {
	return filepath.Join(s.dir, "char_"+NormCred(cred)+".json")
}

func (s *jsonStore) Load(cred string) ([]byte, bool, error) {
	b, err := os.ReadFile(s.path(cred))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return b, true, nil
}

func (s *jsonStore) Save(cred string, blob []byte) error {
	tmp := s.path(cred) + ".tmp"
	if err := os.WriteFile(tmp, blob, 0644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path(cred)) // 原子替换
}

func (s *jsonStore) Delete(cred string) error {
	err := os.Remove(s.path(cred))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func (s *jsonStore) Close() error { return nil }
