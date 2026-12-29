// sqlite.go — D2 双轨之二：modernc.org/sqlite（零 CGO）存盘。
// 表结构与 deploy/schema_postgres.sql 对齐（cred 主键 + JSON 原文 + 冗余查询列）。
package store

import (
	"database/sql"
	"fmt"

	_ "modernc.org/sqlite" // 纯 Go 驱动（免 CGO，交叉编译友好——掌机/树莓派场景）
)

type sqliteStore struct {
	db *sql.DB
}

const sqliteSchema = `
CREATE TABLE IF NOT EXISTS character (
  cred     TEXT PRIMARY KEY,
  name     TEXT NOT NULL DEFAULT '',
  class_id INTEGER NOT NULL DEFAULT 0,
  level    INTEGER NOT NULL DEFAULT 1,
  data     TEXT NOT NULL,
  updated  INTEGER NOT NULL DEFAULT 0
);`

// NewSQLite 打开（或创建）SQLite 库文件。WAL 降低读写互斥抖动。
func NewSQLite(path string) (BlobStore, error) {
	if path == "" {
		return nil, fmt.Errorf("store: empty sqlite path")
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec("PRAGMA journal_mode=WAL;"); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec(sqliteSchema); err != nil {
		db.Close()
		return nil, err
	}
	return &sqliteStore{db: db}, nil
}

func (s *sqliteStore) Load(cred string) ([]byte, bool, error) {
	var data string
	err := s.db.QueryRow("SELECT data FROM character WHERE cred = ?", NormCred(cred)).Scan(&data)
	if err == sql.ErrNoRows {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return []byte(data), true, nil
}

func (s *sqliteStore) Save(cred string, blob []byte) error {
	// 冗余列轻量提取交给调用方语义：name/class/level 直接存 JSON 原文即可，
	// 查询列由 GM/后台按需回填；此处保证 UPSERT 幂等。
	_, err := s.db.Exec(`INSERT INTO character(cred, data, updated)
		VALUES(?, ?, strftime('%s','now'))
		ON CONFLICT(cred) DO UPDATE SET data=excluded.data, updated=excluded.updated`,
		NormCred(cred), string(blob))
	return err
}

func (s *sqliteStore) Delete(cred string) error {
	_, err := s.db.Exec("DELETE FROM character WHERE cred = ?", NormCred(cred))
	return err
}

func (s *sqliteStore) Close() error { return s.db.Close() }
