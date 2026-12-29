-- 历史 P6 示例。不要用于 next-server。新版见 NEXT.md 和 server/internal/nxstore/pg.go。
-- 与 server/internal/store 的 character 表对齐；写策略见 服务端详细设计 §6：
-- 普通状态 1s 批量 UPSERT；交易/强化/转职=同步事务（含审计行）。

BEGIN;

CREATE TABLE IF NOT EXISTS account (
  id         BIGSERIAL PRIMARY KEY,
  name       TEXT UNIQUE NOT NULL,          -- 小写规范化（store.NormCred 同规则）
  token      TEXT NOT NULL DEFAULT '',      -- P2 免密 token（sha256 派生，轮换留 P3）
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- character 宽表 + data JSON 原文（渐进迁移：热字段提升列，全量真相仍在 data）
CREATE TABLE IF NOT EXISTS character (
  cred     TEXT PRIMARY KEY,
  name     TEXT NOT NULL DEFAULT '',
  class_id INTEGER NOT NULL DEFAULT 0,
  level    INTEGER NOT NULL DEFAULT 1,
  map_key  TEXT NOT NULL DEFAULT '',
  stage    INTEGER NOT NULL DEFAULT 1,      -- P2 转职阶段
  data     JSONB NOT NULL,                  -- world.CharData 全量
  updated  BIGINT NOT NULL DEFAULT 0,       -- unix 秒
  version  BIGINT NOT NULL DEFAULT 0        -- 乐观锁
);
CREATE INDEX IF NOT EXISTS character_level_idx ON character (level DESC);
CREATE INDEX IF NOT EXISTS character_map_idx ON character (map_key);

-- 以下为 服务端设计 §6 预留（P3+ 接线，首发不建避免空转维护）：
-- inventory / warehouse / quest_progress / trade_log(月分区) / guild / mail /
-- item_snapshot(审计) / ban / audit_log

COMMIT;
