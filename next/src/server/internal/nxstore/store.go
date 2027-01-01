// Package nxstore 提供 PostgreSQL 世界和兼容的 SQLite 文件世界：账号、名册、回执。提交前失败则整笔没有。
package nxstore

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"reliquia/server/internal/next/attire"
	"reliquia/server/internal/next/satchel"

	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE IF NOT EXISTS meta (k TEXT PRIMARY KEY, v TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS idseq (k TEXT PRIMARY KEY, n INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS account (
  aid INTEGER PRIMARY KEY,
  login_key TEXT NOT NULL UNIQUE,
  pass_hash BLOB NOT NULL,
  token_hash BLOB NOT NULL,
  token_ver INTEGER NOT NULL,
  roster_rev INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS roster (
  cid INTEGER PRIMARY KEY,
  aid INTEGER NOT NULL,
  name TEXT NOT NULL,
  name_key TEXT NOT NULL,
  track INTEGER NOT NULL,
  look INTEGER NOT NULL,
  sex INTEGER NOT NULL,
  job INTEGER NOT NULL,
  level INTEGER NOT NULL,
  map_key TEXT NOT NULL,
  char_rev INTEGER NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS ordinary_name ON roster(name_key) WHERE track=1;
CREATE UNIQUE INDEX IF NOT EXISTS hero_once ON roster(aid,look) WHERE track=2;
CREATE TABLE IF NOT EXISTS receipt (
  aid INTEGER NOT NULL,
  op BLOB NOT NULL,
  param_hash BLOB NOT NULL,
  kind INTEGER NOT NULL,
  status INTEGER NOT NULL,
  code INTEGER NOT NULL,
  cid INTEGER NOT NULL,
  roster_rev INTEGER NOT NULL,
  tx INTEGER NOT NULL,
  PRIMARY KEY (aid, op)
);
CREATE TABLE IF NOT EXISTS wallet (
  cid INTEGER PRIMARY KEY,
  coin INTEGER NOT NULL,
  rev INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS salvage_log (
  iid INTEGER PRIMARY KEY,
  cid INTEGER NOT NULL,
  rev INTEGER NOT NULL,
  tpl INTEGER NOT NULL,
  grade INTEGER NOT NULL,
  plus INTEGER NOT NULL,
  rune1 INTEGER NOT NULL,
  rune2 INTEGER NOT NULL,
  bind INTEGER NOT NULL,
  powder INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS holding (
  iid INTEGER PRIMARY KEY,
  cid INTEGER NOT NULL,
  tpl INTEGER NOT NULL,
  slot INTEGER NOT NULL,
  rev INTEGER NOT NULL,
  bind INTEGER NOT NULL DEFAULT 0
);
`

type DB struct {
	table     *satchel.Catalog
	multi     atomic.Bool
	world     string
	mu        sync.Mutex
	sql       *sql.DB
	lock      *os.File
	leaseLost chan struct{}
	Hook      func() error
}

type Account struct {
	AID       int64
	Login     string
	TokenVer  int64
	RosterRev int64
	Token     string
}

type Person struct {
	Satchel bool
	Noa     byte
	Layer   byte
	CID     int64
	AID     int64
	Name    string
	Track   int
	Look    int
	Sex     int
	Job     int
	Level   int
	MapKey  string
	CharRev int64
	X       int
	Y       int
	Board   int
}

type Holding struct {
	Site                               DigSite
	IID                                int64
	CID                                int64
	Tpl                                int
	Slot                               int
	Rev                                int64
	Bind                               int
	Container                          int
	Qty                                int
	Dur                                int
	MaxDur                             int
	Grade, Plus, Rune1, Rune2          int
	Jewel1, Jewel2, Addition, Blessing int
	Plain                              bool
}

type Receipt struct {
	Op        []byte
	Hash      []byte
	Kind      int
	Status    int
	Code      int
	CID       int64
	RosterRev int64
	Tx        int64
}

func RejectRoot(dir string) error {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	for _, seg := range strings.Split(filepath.Clean(abs), string(os.PathSeparator)) {
		if strings.EqualFold(seg, "current") {
			return fmt.Errorf("存档根指向 current/: %s", abs)
		}
	}
	for _, name := range []string{"accounts.json", "reliquia.db"} {
		if _, err := os.Stat(filepath.Join(abs, name)); err == nil {
			return fmt.Errorf("存档根含旧文件 %s", name)
		}
	}
	return nil
}

func Init(dir, world string) error {
	if err := RejectRoot(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	marker := filepath.Join(dir, "next.root")
	if _, err := os.Stat(marker); err == nil {
		return fmt.Errorf("已有 next.root，拒绝覆盖 %s", dir)
	}
	if err := os.WriteFile(marker, []byte(world+"\n"), 0o644); err != nil {
		return err
	}
	db, err := Open(dir, world)
	if err != nil {
		return err
	}
	return db.Close()
}

func Open(dir, world string) (*DB, error) {
	return openWorld(dir, world, nil)
}

func openWorld(dir, world string, table *satchel.Catalog) (*DB, error) {
	if err := RejectRoot(dir); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(filepath.Join(dir, "next.root"))
	if err != nil {
		return nil, fmt.Errorf("缺少 next.root（首次需要 -init）：%w", err)
	}
	if strings.TrimSpace(string(b)) != world {
		return nil, fmt.Errorf("next.root 世界=%q 与 -world=%q 不符", strings.TrimSpace(string(b)), world)
	}
	lock, err := os.OpenFile(filepath.Join(dir, "world.sqlite"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := lockExclusiveNB(lock); err != nil {
		lock.Close()
		return nil, fmt.Errorf("存档根已被占用")
	}
	release := func() {
		unlockFile(lock)
		_ = lock.Close()
	}
	sqlDB, err := sql.Open("sqlite", filepath.Join(dir, "world.sqlite"))
	if err != nil {
		release()
		return nil, err
	}
	var ver int
	if err := sqlDB.QueryRow(`PRAGMA user_version`).Scan(&ver); err != nil {
		sqlDB.Close()
		release()
		return nil, err
	}
	if err := checkBagVersion(sqlDB, ver, table); err != nil {
		sqlDB.Close()
		release()
		return nil, err
	}
	sqlDB.SetMaxOpenConns(1)
	if _, err := sqlDB.Exec(schema + roadSchema + trainingSchema + rescueSchema + treasureSchema + mazeSchema + noaSchema + towerSchema); err != nil {
		sqlDB.Close()
		release()
		return nil, err
	}
	if err := migrateHoldingBind(sqlDB); err != nil {
		sqlDB.Close()
		release()
		return nil, err
	}
	if err := migrateRosterPlace(sqlDB); err != nil {
		sqlDB.Close()
		release()
		return nil, err
	}
	if err := migrateBag(sqlDB); err != nil {
		sqlDB.Close()
		release()
		return nil, err
	}
	if err := migrateTrail(sqlDB); err != nil {
		sqlDB.Close()
		release()
		return nil, err
	}
	if err := addColumns(sqlDB, "noa", map[string]string{"gear10": "INTEGER"}); err != nil {
		sqlDB.Close()
		release()
		return nil, err
	}
	if _, err := sqlDB.Exec(`INSERT INTO idseq(k,n) VALUES('serial',1) ON CONFLICT(k) DO NOTHING`); err != nil {
		sqlDB.Close()
		release()
		return nil, err
	}
	if ver == 0 {
		if err := upgradeWildFields(sqlDB); err != nil {
			sqlDB.Close()
			release()
			return nil, err
		}
	}
	d := &DB{sql: sqlDB, lock: lock, world: world, table: table}
	if ver == satchelVersion {
		if err := upgradeBagGeometry(sqlDB); err != nil {
			sqlDB.Close()
			release()
			return nil, err
		}
	}
	d.multi.Store(ver == satchelVersion)
	return d, nil
}

func (d *DB) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	var err error
	if d.sql != nil {
		err = d.sql.Close()
		// 不置 nil：收尾竞态里迟到的连接再查库时，database/sql 会返回
		// “database is closed” 错误而不是空指针崩溃；置 nil 只留给零值 DB。
	}
	if d.lock != nil {
		unlockFile(d.lock)
		_ = d.lock.Close()
		d.lock = nil
	}
	return err
}

// BindStarter 是角色绑定域：起装创建即绑，不移交、不变现（契约 §二第 5 条）。
const BindStarter = 1

// migrateHoldingBind 给旧 M0 库的 holding 补 bind 列。
// 补列前写进 holding 的行都来自 CreatePerson 的起装，默认值取 BindStarter。
func migrateHoldingBind(db *sql.DB) error {
	rows, err := db.Query(`PRAGMA table_info(holding)`)
	if err != nil {
		return err
	}
	hasBind := false
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			rows.Close()
			return err
		}
		if name == "bind" {
			hasBind = true
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if hasBind {
		return nil
	}
	_, err = db.Exec(`ALTER TABLE holding ADD COLUMN bind INTEGER NOT NULL DEFAULT 1`)
	return err
}

// migrateRosterPlace 记下迈锡尼落点和看板。新号默认出生格 (48,28)。
func migrateRosterPlace(db *sql.DB) error {
	rows, err := db.Query(`PRAGMA table_info(roster)`)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			rows.Close()
			return err
		}
		have[name] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if !have["x"] {
		if _, err := db.Exec(`ALTER TABLE roster ADD COLUMN x INTEGER NOT NULL DEFAULT 48`); err != nil {
			return err
		}
	}
	if !have["y"] {
		if _, err := db.Exec(`ALTER TABLE roster ADD COLUMN y INTEGER NOT NULL DEFAULT 28`); err != nil {
			return err
		}
	}
	if !have["layer"] {
		if _, err := db.Exec("ALTER TABLE roster ADD COLUMN layer INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
	}
	if !have["board"] {
		if _, err := db.Exec(`ALTER TABLE roster ADD COLUMN board INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	return nil
}

// FieldPlace records the position and health to restore on the next login.
type FieldPlace struct {
	MapKey          string
	X, Y, Board, HP int
	Layer           byte
}

func (d *DB) SavePlace(cid int64, mapKey string, x, y, board, hp int) error {
	return d.SaveLayer(cid, mapKey, x, y, board, hp, 0)
}
func (d *DB) SaveLayer(cid int64, mapKey string, x, y, board, hp int, level byte) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sql == nil {
		return nil
	}
	return saveLayer(d.sql, cid, mapKey, x, y, board, hp, level)
}

func saveLayer(exec interface {
	Exec(string, ...any) (sql.Result, error)
}, cid int64, mapKey string, x, y, board, hp int, level byte) error {
	switch mapKey {
	case "royalia", "grassland", "cave", "sylvan", "greenmarch", "arcana", "shadowmoor", "frostvalley", "elfwood", "tower", "sands", "wasteland":
	default:
		return fmt.Errorf("nxstore: 地图未开放")
	}
	_, err := exec.Exec(`UPDATE roster SET map_key=?, x=?, y=?, board=?, hp=?, layer=? WHERE cid=?`, mapKey, x, y, board, hp, level, cid)
	return err
}

// Trail 是猎证计数和当前生命。hp 为 0 表示尚未扣过，按面板满血。
func (d *DB) Trail(cid int64) (hp, beasts, fangs, kit int, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sql == nil {
		return 0, 0, 0, 0, nil
	}
	err = d.sql.QueryRow(`SELECT hp, beasts, fangs, kit FROM roster WHERE cid=?`, cid).Scan(&hp, &beasts, &fangs, &kit)
	return hp, beasts, fangs, kit, err
}

// Bits 4–5 are promotions and 9–13 are the five public boss seals.
// The remaining bits include book choices and private tower progress.
const publicProofs = 16 | 32 | 31<<9

// A kill has one set of eligible participants, even if a socket closes
// before the corresponding party notifications can be delivered.
func (d *DB) AddBossProof(cid int64, proof int, helpers ...int64) error {
	if proof == 0 || proof&^publicProofs != 0 {
		return ErrRange
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sql == nil {
		return nil
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range append([]int64{cid}, helpers...) {
		res, err := tx.Exec(`UPDATE roster SET kit=kit|? WHERE cid=?`, proof, id)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return ErrMissing
		}
	}
	return d.commit(tx)
}

func (d *DB) SaveTrail(cid int64, beasts, fangs, kit int) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sql == nil {
		return nil
	}
	// A helper can finish another kill before seeing the award. Never
	// overwrite permanent proofs with that connection's older local kit.
	_, err := d.sql.Exec(`UPDATE roster SET beasts=?, fangs=?, kit=(kit&?)|? WHERE cid=?`, beasts, fangs, publicProofs, kit, cid)
	return err
}

// SetLevel 是夹具通道，会话测试用它抬等级放行技能。
func (d *DB) SetLevel(cid int64, level int) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sql == nil {
		return nil
	}
	_, err := d.sql.Exec(`UPDATE roster SET level=? WHERE cid=?`, level, cid)
	return err
}

func HashPass(pass string) []byte {
	sum := sha256.Sum256([]byte("nx-pass-v1:" + pass))
	return sum[:]
}

// Keep the serial in the low 48 bits below the fixed prefix. Check
// the range in the same statement that reserves the next ID.
const idPrefix int64 = 1 << 48

var errSerial = errors.New("nxstore: 发号序列缺失、越界或已耗尽")

func (d *DB) alloc(tx *sql.Tx) (int64, error) {
	var n int64
	err := tx.QueryRow(`UPDATE idseq SET n=n+1 WHERE k='serial' AND n>0 AND n<? RETURNING n`, idPrefix).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, errSerial
	}
	if err != nil {
		return 0, err
	}
	return idPrefix | (n - 1), nil
}

func (d *DB) commit(tx *sql.Tx) error {
	if d.Hook != nil {
		if err := d.Hook(); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func (d *DB) Register(login string, pass []byte) (Account, error) {
	tx, err := d.sql.Begin()
	if err != nil {
		return Account{}, err
	}
	var exists int
	if err := tx.QueryRow(`SELECT COUNT(1) FROM account WHERE login_key=?`, login).Scan(&exists); err != nil {
		tx.Rollback()
		return Account{}, err
	}
	if exists > 0 {
		tx.Rollback()
		return Account{}, ErrExists
	}
	aid, err := d.alloc(tx)
	if err != nil {
		tx.Rollback()
		return Account{}, err
	}
	plain, token, err := newToken()
	if err != nil {
		tx.Rollback()
		return Account{}, err
	}
	if _, err := tx.Exec(`INSERT INTO account(aid,login_key,pass_hash,token_hash,token_ver,roster_rev) VALUES(?,?,?,?,1,0)`,
		aid, login, pass, token); err != nil {
		tx.Rollback()
		return Account{}, err
	}
	if err := d.commit(tx); err != nil {
		return Account{}, err
	}
	return Account{AID: aid, Login: login, TokenVer: 1, Token: plain}, nil
}

var ErrExists = errors.New("nxstore: 已存在")
var ErrAuth = errors.New("nxstore: 认证失败")
var ErrMissing = errors.New("nxstore: 没有这一行")
var ErrRevision = errors.New("nxstore: 修订不符")
var ErrOwner = errors.New("nxstore: 不是持有人")
var ErrBound = errors.New("nxstore: 角色绑定物不可移交")

const receiptMove = 4 // 库内移交种类，不是线上消息号

func (d *DB) Login(login string, pass []byte) (Account, error) {
	var a Account
	var hash []byte
	err := d.sql.QueryRow(`SELECT aid, token_ver, roster_rev, pass_hash FROM account WHERE login_key=?`, login).
		Scan(&a.AID, &a.TokenVer, &a.RosterRev, &hash)
	if err == sql.ErrNoRows || (err == nil && sha256Eq(hash, pass) == false) {
		return Account{}, ErrAuth
	}
	if err != nil {
		return Account{}, err
	}
	a.Login = login
	return a, nil
}

func sha256Eq(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	var v byte
	for i := range a {
		v |= a[i] ^ b[i]
	}
	return v == 0
}

func (d *DB) Account(aid int64) (Account, error) {
	var a Account
	err := d.sql.QueryRow(`SELECT aid, login_key, token_ver, roster_rev FROM account WHERE aid=?`, aid).
		Scan(&a.AID, &a.Login, &a.TokenVer, &a.RosterRev)
	return a, err
}

// Retired job 6 is projected as a mage at both roster and world entry.
// Never rewrite the original character, account receipts, or training data.
const rosterSelect = `SELECT cid, aid, name, track, look, sex,
 CASE WHEN track=1 AND job=6 THEN 2 ELSE job END, level, map_key, char_rev, x, y, board, layer,
 COALESCE((SELECT state FROM noa WHERE noa.cid=roster.cid),0)`

func (d *DB) rosterQuery() string {
	if d.multi.Load() {
		return rosterSelect + ", satchel FROM roster"
	}
	return rosterSelect + ", 0 FROM roster"
}

func (d *DB) People(aid int64) ([]Person, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	rows, err := d.sql.Query(d.rosterQuery()+` WHERE aid=? ORDER BY cid`, aid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Person
	for rows.Next() {
		var p Person
		if err := rows.Scan(&p.CID, &p.AID, &p.Name, &p.Track, &p.Look, &p.Sex, &p.Job, &p.Level, &p.MapKey, &p.CharRev, &p.X, &p.Y, &p.Board, &p.Layer, &p.Noa, &p.Satchel); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (d *DB) CountPeople(aid int64) (int, error) {
	var n int
	err := d.sql.QueryRow(`SELECT COUNT(1) FROM roster WHERE aid=?`, aid).Scan(&n)
	return n, err
}

func (d *DB) Person(cid int64) (Person, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var p Person
	err := d.sql.QueryRow(d.rosterQuery()+` WHERE cid=?`, cid).
		Scan(&p.CID, &p.AID, &p.Name, &p.Track, &p.Look, &p.Sex, &p.Job, &p.Level, &p.MapKey, &p.CharRev, &p.X, &p.Y, &p.Board, &p.Layer, &p.Noa, &p.Satchel)
	return p, err
}

func (d *DB) NameTaken(key string) (bool, error) {
	var n int
	err := d.sql.QueryRow(`SELECT COUNT(1) FROM roster WHERE name_key=? AND track=1`, key).Scan(&n)
	return n > 0, err
}

func (d *DB) FindReceipt(aid int64, op []byte) (Receipt, bool, error) {
	var r Receipt
	err := d.sql.QueryRow(`SELECT op, param_hash, kind, status, code, cid, roster_rev, tx FROM receipt WHERE aid=? AND op=?`, aid, op).
		Scan(&r.Op, &r.Hash, &r.Kind, &r.Status, &r.Code, &r.CID, &r.RosterRev, &r.Tx)
	if err == sql.ErrNoRows {
		return Receipt{}, false, nil
	}
	return r, err == nil, err
}

// CreatePerson 在一笔事务里写名册、钱包、已穿起装和回执。Hook 失败时都不在。
// tpl 是物品表模板号，slot 是已穿槽。空值拒绝，不再把职业号当成物品。
func (d *DB) CreatePerson(aid int64, op, param []byte, p Person, tpl, slot int, extra ...[2]int) (Receipt, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if p.Satchel && d.table == nil {
		return Receipt{}, ErrRange
	}
	if tpl <= 0 || slot <= 0 {
		return Receipt{}, fmt.Errorf("起装模板或槽位为空")
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return Receipt{}, err
	}
	var rev int64
	if err := tx.QueryRow(`SELECT roster_rev FROM account WHERE aid=?`, aid).Scan(&rev); err != nil {
		tx.Rollback()
		return Receipt{}, err
	}
	cid, err := d.alloc(tx)
	if err != nil {
		tx.Rollback()
		return Receipt{}, err
	}
	txID, err := d.alloc(tx)
	if err != nil {
		tx.Rollback()
		return Receipt{}, err
	}
	rev++
	if _, err := tx.Exec(`INSERT INTO roster(cid,aid,name,name_key,track,look,sex,job,level,map_key,char_rev,starter_supplies) VALUES(?,?,?,?,?,?,?,?,?,?,1,?)`,
		cid, aid, p.Name, strings.ToLower(p.Name), p.Track, p.Look, p.Sex, p.Job, p.Level, p.MapKey, p.Level == 1); err != nil {
		tx.Rollback()
		return Receipt{}, err
	}
	if p.Satchel {
		if err := d.enableSatchel(tx, cid); err != nil {
			tx.Rollback()
			return Receipt{}, err
		}
	}
	if _, err := tx.Exec(`UPDATE account SET roster_rev=? WHERE aid=?`, rev, aid); err != nil {
		tx.Rollback()
		return Receipt{}, err
	}
	if _, err := tx.Exec(`INSERT INTO wallet(cid, coin, rev) VALUES(?,0,1)`, cid); err != nil {
		tx.Rollback()
		return Receipt{}, err
	}
	// Issue starting equipment in the same transaction as the roster entry.
	outfit := append([][2]int{{tpl, slot}}, extra...)
	if p.Track == 2 && p.Look == 16 && tpl == 1090001 {
		outfit = append(outfit, [2]int{1090002, 4}, [2]int{1090003, 11})
	}
	for _, item := range outfit {
		iid, err := d.alloc(tx)
		if err != nil {
			tx.Rollback()
			return Receipt{}, err
		}
		grade, bind := 0, BindStarter
		if attire.Named(item[0]) {
			grade, bind = 5, 0
		}
		if _, err := tx.Exec(`INSERT INTO holding(iid, cid, tpl, slot, rev, bind, container, qty, dur, max_dur,grade) VALUES(?,?,?,?,1,?,?,1,1000,1000,?)`, iid, cid, item[0], item[1], bind, BoxEquip, grade); err != nil {
			tx.Rollback()
			return Receipt{}, err
		}
	}
	if p.Satchel {
		if _, err := previewSatchel(tx, cid, *d.table); err != nil {
			tx.Rollback()
			return Receipt{}, err
		}
	}
	r := Receipt{Op: op, Hash: param, Kind: 0x5003, Status: 1, Code: 0, CID: cid, RosterRev: rev, Tx: txID}
	if _, err := tx.Exec(`INSERT INTO receipt(aid,op,param_hash,kind,status,code,cid,roster_rev,tx) VALUES(?,?,?,?,?,?,?,?,?)`,
		aid, r.Op, r.Hash, r.Kind, r.Status, r.Code, r.CID, r.RosterRev, r.Tx); err != nil {
		tx.Rollback()
		return Receipt{}, err
	}
	if err := d.commit(tx); err != nil {
		return Receipt{}, err
	}
	if p.Satchel {
		d.multi.Store(true)
	}
	return r, nil
}

func (d *DB) Holdings(cid int64) ([]Holding, error) {
	return d.items("cid=? AND container IN (?,?)", cid, BoxBag, BoxEquip)
}

// CarriedItem looks up a single instance in the same containers as Holdings.
// Callers still check the instance and revision when committing an action.
func (d *DB) CarriedItem(cid, iid int64) (Holding, error) {
	if cid <= 0 || iid <= 0 {
		return Holding{}, ErrMissing
	}
	items, err := d.items("iid=? AND cid=? AND container IN (?,?)", iid, cid, BoxBag, BoxEquip)
	if err != nil {
		return Holding{}, err
	}
	if len(items) == 0 {
		return Holding{}, ErrMissing
	}
	return items[0], nil
}

func (d *DB) items(filter string, args ...any) ([]Holding, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sql == nil {
		return nil, ErrMissing
	}
	return readItems(d.sql, filter, args...)
}

type itemReader interface {
	Query(string, ...any) (*sql.Rows, error)
}

func readItems(db itemReader, filter string, args ...any) ([]Holding, error) {
	rows, err := db.Query(`SELECT iid, cid, tpl, slot, rev, bind, container, qty, dur, max_dur, grade, plus, rune1, rune2, dig_map, dig_x, dig_y, jewel1,jewel2,addition,blessing,plain FROM holding WHERE `+filter+` ORDER BY iid`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, rows.Err()
	}
	// Scan reuses a single destination. Copy the scalar fields into a
	// short local buffer before allocating the returned slice. Larger
	// snapshots reserve room for a full bag plus all equipped slots.
	// Vaults may have more rows, so this is only a capacity hint.
	var first [24]Holding
	n := 0
	var out []Holding
	var h Holding
	for {
		if err := rows.Scan(&h.IID, &h.CID, &h.Tpl, &h.Slot, &h.Rev, &h.Bind, &h.Container, &h.Qty, &h.Dur, &h.MaxDur, &h.Grade, &h.Plus, &h.Rune1, &h.Rune2, &h.Site.Map, &h.Site.X, &h.Site.Y, &h.Jewel1, &h.Jewel2, &h.Addition, &h.Blessing, &h.Plain); err != nil {
			return nil, err
		}
		if n < len(first) {
			first[n] = h
			n++
		} else {
			if out == nil {
				out = make([]Holding, n, 48+11)
				copy(out, first[:])
			}
			out = append(out, h)
		}
		if !rows.Next() {
			break
		}
	}
	if out == nil {
		out = append([]Holding(nil), first[:n]...)
	}
	return out, rows.Err()
}

// GrantHolding 放入一件无绑定的虚拟持有物（bind=0，可移交）。
// M0 只用于测试夹具验证移交回执机制；线上掉落走业务卡。
func (d *DB) GrantHolding(cid int64, tpl, slot int) (Holding, error) {
	if tpl <= 0 || slot <= 0 {
		return Holding{}, fmt.Errorf("模板或槽位为空")
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return Holding{}, err
	}
	if state, err := d.bagState(tx, cid); err != nil || state.multi {
		tx.Rollback()
		if err != nil {
			return Holding{}, err
		}
		// Synthetic M0 fixtures have no footprint in the item catalog.
		return Holding{}, ErrRange
	}
	var n int
	if err := tx.QueryRow(`SELECT COUNT(1) FROM roster WHERE cid=?`, cid).Scan(&n); err != nil {
		tx.Rollback()
		return Holding{}, err
	}
	if n != 1 {
		tx.Rollback()
		return Holding{}, ErrMissing
	}
	iid, err := d.alloc(tx)
	if err != nil {
		tx.Rollback()
		return Holding{}, err
	}
	if _, err := tx.Exec(`INSERT INTO holding(iid, cid, tpl, slot, rev, bind) VALUES(?,?,?,?,1,0)`, iid, cid, tpl, slot); err != nil {
		tx.Rollback()
		return Holding{}, err
	}
	if err := d.commit(tx); err != nil {
		return Holding{}, err
	}
	return Holding{IID: iid, CID: cid, Tpl: tpl, Slot: slot, Rev: 1, Bind: 0}, nil
}

func (d *DB) Wallet(cid int64) (coin, rev int64, err error) {
	err = d.sql.QueryRow(`SELECT coin, rev FROM wallet WHERE cid=?`, cid).Scan(&coin, &rev)
	if err == sql.ErrNoRows {
		return 0, 0, ErrMissing
	}
	return coin, rev, err
}

func (d *DB) Coin(cid int64) (int64, error) {
	var n int64
	err := d.sql.QueryRow(`SELECT coin FROM wallet WHERE cid=?`, cid).Scan(&n)
	if err == sql.ErrNoRows {
		return 0, ErrMissing
	}
	return n, err
}

// AddCoin 只在当前余额等于 expect 时改数。delta 为 0 且相符时不写。
func (d *DB) AddCoin(cid, expect, delta int64) (int64, error) {
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, err
	}
	var coin, rev int64
	if err := tx.QueryRow(`SELECT coin, rev FROM wallet WHERE cid=?`, cid).Scan(&coin, &rev); err != nil {
		tx.Rollback()
		if err == sql.ErrNoRows {
			return 0, ErrMissing
		}
		return 0, err
	}
	if coin != expect {
		tx.Rollback()
		return 0, ErrRevision
	}
	if delta == 0 {
		tx.Rollback()
		return coin, nil
	}
	if (delta > 0 && coin > (1<<62)-delta) || (delta < 0 && coin < -delta) {
		tx.Rollback()
		return 0, ErrRevision
	}
	next := coin + delta
	if _, err := tx.Exec(`UPDATE wallet SET coin=?, rev=? WHERE cid=? AND coin=?`, next, rev+1, cid, coin); err != nil {
		tx.Rollback()
		return 0, err
	}
	if err := d.commit(tx); err != nil {
		return 0, err
	}
	return next, nil
}

// GrantCoin 按击杀表加币，不跟客户端报价比对。回执是加完后的余额和钱包版本。
func (d *DB) GrantCoin(cid, delta int64) (coin, rev int64, err error) {
	if delta <= 0 {
		return 0, 0, ErrRange
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, 0, err
	}
	if err = tx.QueryRow(`SELECT coin, rev FROM wallet WHERE cid=?`, cid).Scan(&coin, &rev); err != nil {
		tx.Rollback()
		if err == sql.ErrNoRows {
			return 0, 0, ErrMissing
		}
		return 0, 0, err
	}
	if coin > (1<<62)-delta {
		tx.Rollback()
		return 0, 0, ErrRevision
	}
	coin += delta
	rev++
	if _, err = tx.Exec(`UPDATE wallet SET coin=?, rev=? WHERE cid=?`, coin, rev, cid); err != nil {
		tx.Rollback()
		return 0, 0, err
	}
	if err = d.commit(tx); err != nil {
		return 0, 0, err
	}
	return coin, rev, nil
}

// MoveHolding 把一件持有物交给另一名角色。回执记在交出方账号上。
// 角色绑定物（起装 bind=BindStarter）一律拒绝，返回 ErrBound，本人持有不变。
func (d *DB) MoveHolding(fromAID int64, op, param []byte, iid, toCID, expectRev int64) (Receipt, error) {
	tx, err := d.sql.Begin()
	if err != nil {
		return Receipt{}, err
	}
	var owner, rev int64
	var bind int
	if err := tx.QueryRow(`SELECT cid, rev, bind FROM holding WHERE iid=? AND container IN (?,?)`, iid, BoxBag, BoxEquip).Scan(&owner, &rev, &bind); err != nil {
		tx.Rollback()
		if err == sql.ErrNoRows {
			return Receipt{}, ErrMissing
		}
		return Receipt{}, err
	}
	var ownerAID int64
	if err := tx.QueryRow(`SELECT aid FROM roster WHERE cid=?`, owner).Scan(&ownerAID); err != nil {
		tx.Rollback()
		return Receipt{}, err
	}
	if ownerAID != fromAID {
		tx.Rollback()
		return Receipt{}, ErrOwner
	}
	if bind == BindStarter {
		tx.Rollback()
		return Receipt{}, ErrBound
	}
	if rev != expectRev {
		tx.Rollback()
		return Receipt{}, ErrRevision
	}
	var dest int
	if err := tx.QueryRow(`SELECT COUNT(1) FROM roster WHERE cid=?`, toCID).Scan(&dest); err != nil {
		tx.Rollback()
		return Receipt{}, err
	}
	if dest != 1 {
		tx.Rollback()
		return Receipt{}, ErrMissing
	}
	txID, err := d.alloc(tx)
	if err != nil {
		tx.Rollback()
		return Receipt{}, err
	}
	if err := d.transferHolding(tx, owner, toCID, iid, rev); err != nil {
		tx.Rollback()
		return Receipt{}, err
	}
	r := Receipt{Op: op, Hash: param, Kind: receiptMove, Status: 1, Code: 0, CID: owner, RosterRev: rev + 1, Tx: txID}
	if _, err := tx.Exec(`INSERT INTO receipt(aid,op,param_hash,kind,status,code,cid,roster_rev,tx) VALUES(?,?,?,?,?,?,?,?,?)`,
		fromAID, r.Op, r.Hash, r.Kind, r.Status, r.Code, r.CID, r.RosterRev, r.Tx); err != nil {
		tx.Rollback()
		return Receipt{}, err
	}
	if err := d.commit(tx); err != nil {
		return Receipt{}, err
	}
	return r, nil
}
