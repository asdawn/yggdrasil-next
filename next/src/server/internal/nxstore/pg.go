package nxstore

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/lib/pq"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/next/satchel"
)

// One database hosts one game world. The advisory lock, search path and
// every gameplay transaction belong to the same physical session. Never
// transparently reconnect a running simulation after losing its lease.
type worldConnector struct {
	driver.Connector
	used atomic.Bool
	lost chan struct{}
}

var ErrLeaseLost = errors.New("nxstore: PostgreSQL 会话已丢失，需要重启世界")

func (c *worldConnector) Connect(ctx context.Context) (driver.Conn, error) {
	if !c.used.CompareAndSwap(false, true) {
		return nil, ErrLeaseLost
	}
	raw, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	conn, ok := raw.(postgresSession)
	if !ok {
		raw.Close()
		return nil, errors.New("nxstore: unsupported PostgreSQL driver")
	}
	return &pgConn{postgresSession: conn, lost: c.lost}, nil
}

type postgresSession interface {
	driver.Conn
	driver.ConnBeginTx
	driver.ConnPrepareContext
	driver.ExecerContext
	driver.QueryerContext
	driver.Pinger
	driver.SessionResetter
	driver.Validator
}
type pgConn struct {
	postgresSession
	lost chan struct{}
}

func (p *pgConn) Close() error {
	// database/sql closes each physical driver connection once. A detected
	// disconnect must also retire the live game loop, not just fail writes.
	close(p.lost)
	return p.postgresSession.Close()
}

// LeaseLost is nil for file worlds. The server must stop on a lost session.
func (d *DB) LeaseLost() <-chan struct{} { return d.leaseLost }

// ProbeLease uses the existing session and will never acquire a new lock.
// Do not mistake a busy pool for a broken session.
func (d *DB) ProbeLease(ctx context.Context) error { return d.sql.PingContext(ctx) }

// nxstore statements use positional ? parameters. Only SQL templates
// pass through this function. Values are always sent separately to pq.
func pgBind(q string) string {
	if !strings.Contains(q, "?") {
		return q
	}
	var out strings.Builder
	out.Grow(len(q) + 12)
	var quote byte
	n := 0
	for i := 0; i < len(q); i++ {
		c := q[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
		} else if c == '\'' || c == '"' {
			quote = c
		} else if c == '?' {
			n++
			out.WriteByte('$')
			out.WriteString(strconv.Itoa(n))
			continue
		}
		out.WriteByte(c)
	}
	return out.String()
}

func (p *pgConn) Prepare(q string) (driver.Stmt, error) { return p.postgresSession.Prepare(pgBind(q)) }
func (p *pgConn) PrepareContext(ctx context.Context, q string) (driver.Stmt, error) {
	return p.postgresSession.PrepareContext(ctx, pgBind(q))
}
func (p *pgConn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	return p.postgresSession.ExecContext(ctx, pgBind(q), args)
}
func (p *pgConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	return p.postgresSession.QueryContext(ctx, pgBind(q), args)
}

// Game flags are stored as 0/1 integers on both backends.
func (p *pgConn) CheckNamedValue(v *driver.NamedValue) error {
	if b, ok := v.Value.(bool); ok {
		v.Value = int64(0)
		if b {
			v.Value = int64(1)
		}
		return nil
	}
	return driver.ErrSkip
}

const pgVersion = "2"
const pgSchema = "yggdrasil_next"

// Keep the new-world and v1 migration paths identical. The caller owns
// the world lease and checks all required tables in the same transaction.
const pgEquipmentV2 = `
ALTER TABLE roster ADD COLUMN fairy_tier BIGINT NOT NULL DEFAULT 0;
ALTER TABLE holding
 ADD COLUMN jewel1 BIGINT NOT NULL DEFAULT 0,
 ADD COLUMN jewel2 BIGINT NOT NULL DEFAULT 0,
 ADD COLUMN addition BIGINT NOT NULL DEFAULT 0,
 ADD COLUMN plain BIGINT NOT NULL DEFAULT 0,
 ADD COLUMN blessing BIGINT NOT NULL DEFAULT 0;
UPDATE holding SET grade=5 WHERE tpl=1090001 AND grade=0;
`

// All IDs start above 2^48. Keep SQLite's signed 64-bit integer semantics.
// The base table definitions are shared, including the partial unique
// indexes for ordinary names and one-per-account hero templates.
func postgresSchema() string {
	const base = schema + roadSchema + trainingSchema + rescueSchema + treasureSchema + mazeSchema + noaSchema + towerSchema
	return strings.NewReplacer("INTEGER", "BIGINT", "BLOB", "BYTEA").Replace(base) + `
ALTER TABLE roster
 ADD COLUMN x BIGINT NOT NULL DEFAULT 48,
 ADD COLUMN y BIGINT NOT NULL DEFAULT 28,
 ADD COLUMN layer BIGINT NOT NULL DEFAULT 0,
 ADD COLUMN board BIGINT NOT NULL DEFAULT 0,
 ADD COLUMN hp BIGINT NOT NULL DEFAULT 0,
 ADD COLUMN beasts BIGINT NOT NULL DEFAULT 0,
 ADD COLUMN fangs BIGINT NOT NULL DEFAULT 0,
 ADD COLUMN kit BIGINT NOT NULL DEFAULT 0,
 ADD COLUMN str_n BIGINT NOT NULL DEFAULT 0,
 ADD COLUMN agi_n BIGINT NOT NULL DEFAULT 0,
 ADD COLUMN vit_n BIGINT NOT NULL DEFAULT 0,
 ADD COLUMN spi_n BIGINT NOT NULL DEFAULT 0,
 ADD COLUMN bag_rev BIGINT NOT NULL DEFAULT 1,
 ADD COLUMN starter_supplies BIGINT NOT NULL DEFAULT 0 CHECK(starter_supplies IN (0,1)),
 ADD COLUMN satchel BIGINT NOT NULL DEFAULT 0 CHECK(satchel IN (0,1));
ALTER TABLE holding
 ADD COLUMN dig_map TEXT NOT NULL DEFAULT '',
 ADD COLUMN dig_x BIGINT NOT NULL DEFAULT 0,
 ADD COLUMN dig_y BIGINT NOT NULL DEFAULT 0,
 ADD COLUMN container BIGINT NOT NULL DEFAULT 2,
 ADD COLUMN qty BIGINT NOT NULL DEFAULT 1,
 ADD COLUMN dur BIGINT NOT NULL DEFAULT 1000,
 ADD COLUMN max_dur BIGINT NOT NULL DEFAULT 1000,
 ADD COLUMN grade BIGINT NOT NULL DEFAULT 0,
 ADD COLUMN plus BIGINT NOT NULL DEFAULT 0,
 ADD COLUMN rune1 BIGINT NOT NULL DEFAULT 0,
 ADD COLUMN rune2 BIGINT NOT NULL DEFAULT 0;
CREATE INDEX holding_owner ON holding(cid,container,iid);
CREATE INDEX roster_account ON roster(aid,cid);
CREATE INDEX receipt_tx ON receipt(tx);
ALTER TABLE expedition_rewards ADD COLUMN rowid BIGINT GENERATED ALWAYS AS IDENTITY UNIQUE;
CREATE INDEX expedition_queue ON expedition_rewards(world,cid,rowid) WHERE pending=1;
INSERT INTO idseq(k,n) VALUES('serial',1);
`
}

// OpenPostgres starts only on an explicitly initialized world. Initialization
// is atomic and never adopts an existing namespace or imports a file save.
func OpenPostgres(dsn, world string, items []dataspec.NextItem, init bool) (*DB, error) {
	if strings.TrimSpace(dsn) == "" {
		return nil, errors.New("请设置 YGG_POSTGRES_DSN，临时文件服请显式指定 -store sqlite")
	}
	if strings.TrimSpace(world) == "" || world != strings.TrimSpace(world) {
		return nil, errors.New("世界名无效")
	}
	if len(items) == 0 {
		return nil, errors.New("行囊缺少物品表，拒绝写入")
	}
	catalog, err := satchel.NewCatalog(items)
	if err != nil {
		return nil, err
	}
	cfg, err := pq.NewConfig(dsn)
	if err != nil {
		return nil, errors.New("YGG_POSTGRES_DSN 格式错误")
	}
	if cfg.ConnectTimeout <= 0 {
		cfg.ConnectTimeout = 5 * time.Second
	}
	if cfg.Runtime == nil {
		cfg.Runtime = make(map[string]string)
	}
	cfg.Runtime["search_path"] = pgSchema
	cfg.Runtime["statement_timeout"] = "15000"
	cfg.Runtime["lock_timeout"] = "5000"
	cfg.ApplicationName = "yggdrasil-next"
	connector, err := pq.NewConnectorConfig(cfg)
	if err != nil {
		return nil, errors.New("PostgreSQL 连接参数错误")
	}
	lost := make(chan struct{})
	pool := sql.OpenDB(&worldConnector{Connector: connector, lost: lost})
	pool.SetMaxOpenConns(1)
	pool.SetMaxIdleConns(1)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := setupWorld(ctx, pool, world, init); err != nil {
		pool.Close()
		return nil, err
	}
	db := &DB{sql: pool, world: world, table: &catalog, leaseLost: lost}
	// PostgreSQL always has the satchel column. The per-character value
	// still decides whether the compact or multi-cell rules apply.
	if err := upgradeBagGeometry(pool); err != nil {
		pool.Close()
		return nil, err
	}
	db.multi.Store(true)
	return db, nil
}

func setupWorld(ctx context.Context, pool *sql.DB, world string, init bool) error {
	if err := pool.PingContext(ctx); err != nil {
		return errors.New("无法连接 PostgreSQL，请检查地址、数据库、凭据及 TLS 配置")
	}
	var acquired bool
	if err := pool.QueryRowContext(ctx, "SELECT pg_try_advisory_lock(1885824329, 1)").Scan(&acquired); err != nil {
		return err
	}
	if !acquired {
		return errors.New("PostgreSQL 世界已被占用")
	}
	tx, err := pool.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var exists bool
	if err = tx.QueryRowContext(ctx, "SELECT to_regnamespace(?) IS NOT NULL", pgSchema).Scan(&exists); err != nil {
		return err
	}
	if init {
		if exists {
			return errors.New("已有 yggdrasil_next，拒绝覆盖，请去掉 -init")
		}
		if _, err = tx.ExecContext(ctx, "CREATE SCHEMA "+pgSchema); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, postgresSchema()+pgEquipmentV2); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO meta(k,v) VALUES('world',?),('version',?)", world, pgVersion); err != nil {
			return err
		}
	} else if !exists {
		return errors.New("缺少 yggdrasil_next，首次需要 -init")
	}
	var saved, version string
	if err = tx.QueryRowContext(ctx, "SELECT w.v,s.v FROM meta w, meta s WHERE w.k='world' AND s.k='version'").Scan(&saved, &version); err != nil {
		return fmt.Errorf("PostgreSQL 存档元数据错误: %w", err)
	}
	if saved != world {
		return fmt.Errorf("PostgreSQL 已绑定世界 %q，与 -world 不符", saved)
	}
	if version == "1" {
		if _, err = tx.ExecContext(ctx, pgEquipmentV2); err != nil {
			return fmt.Errorf("PostgreSQL 装备字段升级失败: %w", err)
		}
		if _, err = tx.ExecContext(ctx, "UPDATE meta SET v=? WHERE k='version'", pgVersion); err != nil {
			return err
		}
		version = pgVersion
	}
	if version != pgVersion {
		return fmt.Errorf("不支持的 PostgreSQL 存档版本 %q", version)
	}
	// Do not repair missing tables on a live schema. Recreating an empty
	// receipt, wallet or reward table would conceal data loss.
	if _, err := tx.ExecContext(ctx, pgCheckColumns); err != nil {
		return fmt.Errorf("PostgreSQL 存档结构不完整，请检查备份: %w", err)
	}
	if err := migrateNamed(tx); err != nil {
		return fmt.Errorf("PostgreSQL 英灵装备升级失败: %w", err)
	}
	if err := checkPostgresSerial(ctx, tx); err != nil {
		return fmt.Errorf("PostgreSQL 存档序号校验失败，拒绝启动: %w", err)
	}
	return tx.Commit()
}

// All five kinds share one counter. A transfer can issue the last receipt
// without creating an item, and salvage retains an IID after deleting it.
// Accept gaps, but never infer a replacement counter from the surviving rows.
func checkPostgresSerial(ctx context.Context, tx *sql.Tx) error {
	var next, highest int64
	err := tx.QueryRowContext(ctx, `
SELECT n, GREATEST(0,
    (SELECT MAX(aid) FROM account),
    (SELECT MAX(cid) FROM roster),
    (SELECT MAX(tx) FROM receipt),
    (SELECT MAX(iid) FROM holding),
    (SELECT MAX(iid) FROM salvage_log))
FROM idseq WHERE k='serial'`).Scan(&next, &highest)
	if errors.Is(err, sql.ErrNoRows) {
		return errSerial
	}
	if err != nil {
		return err
	}
	if next <= 0 || next >= idPrefix {
		return errSerial
	}
	if idPrefix+next <= highest {
		return errors.New("发号序列回退，请检查备份")
	}
	return nil
}

// One round trip. Resolve the columns used by gameplay without scanning
// any player rows. meta and idseq are read separately during setup.
const pgCheckColumns = `
SELECT aid,login_key,pass_hash,token_hash,token_ver,roster_rev FROM account LIMIT 0;
SELECT cid,aid,name,name_key,track,look,sex,job,level,map_key,char_rev,x,y,layer,board,hp,beasts,fangs,kit,
       str_n,agi_n,vit_n,spi_n,bag_rev,starter_supplies,satchel,fairy_tier FROM roster LIMIT 0;
SELECT aid,op,param_hash,kind,status,code,cid,roster_rev,tx FROM receipt LIMIT 0;
SELECT cid,coin,rev FROM wallet LIMIT 0;
SELECT iid,cid,rev,tpl,grade,plus,rune1,rune2,bind,powder FROM salvage_log LIMIT 0;
SELECT iid,cid,tpl,slot,rev,bind,dig_map,dig_x,dig_y,container,qty,dur,max_dur,grade,plus,rune1,rune2,
       jewel1,jewel2,addition,plain,blessing FROM holding LIMIT 0;
SELECT world,cid,rev,steps,bronze,forged,tempered,socket,vaults,best FROM bell_chapter LIMIT 0;
SELECT world,cid,owned,relic,sites FROM expedition_gear LIMIT 0;
SELECT world,occurrence,cid,damage,counters,objectives,pending,rowid FROM expedition_rewards LIMIT 0;
SELECT world,occurrence,until_at FROM expedition_paths LIMIT 0;
SELECT world,occurrence,cid,cart,breaks FROM road_runs LIMIT 0;
SELECT world,occurrence,cid,layout,plates,elapsed FROM well_challenges LIMIT 0;
SELECT world,occurrence,cid,flags FROM well_runs LIMIT 0;
SELECT world,cid,flags,tool,equipped FROM road_progress LIMIT 0;
SELECT cid,xp,job,gear,s1,s2,s3,s4,s5,s6 FROM training LIMIT 0;
SELECT world,started,state FROM rescue_round LIMIT 0;
SELECT world,cid,started,city,map_key,x,y,delivered FROM rescue_gift LIMIT 0;
SELECT world,cid,rev,city,stage,done,stone_x,stone_y,chest_x,chest_y FROM treasure_chart LIMIT 0;
SELECT world,id,map_key,x,y,plan,cleared,expires FROM maze_event LIMIT 0;
SELECT cid,state,xp10,hits10,skill1,skill2,skill3,skill4,skill5,skill6,gear10 FROM noa LIMIT 0;
SELECT cid,occurrence,cleared,highest FROM tower_progress LIMIT 0;
`
