package nxstore

import (
	"database/sql"
	"fmt"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/next/satchel"
)

const satchelVersion = 2

// OpenWithItems makes the authoritative item catalog available to the store.
// Merely opening a world, or creating a legacy character, keeps version 1.
func OpenWithItems(dir, world string, items []dataspec.NextItem) (*DB, error) {
	if len(items) == 0 {
		return nil, fmt.Errorf("行囊缺少物品表，拒绝写入")
	}
	table, err := satchel.NewCatalog(items)
	if err != nil {
		return nil, err
	}
	return openWorld(dir, world, &table)
}

// PrepareSatchel lets a listener serving a legacy world opened with Open
// install its item table before it accepts any clients. Never replace a table
// already in use, or upgrade a world merely because the server started.
func (d *DB) PrepareSatchel(items []dataspec.NextItem) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.table != nil {
		return nil
	}
	if len(items) == 0 {
		return fmt.Errorf("行囊缺少物品表，拒绝写入")
	}
	table, err := satchel.NewCatalog(items)
	if err != nil {
		return err
	}
	d.table = &table
	return nil
}

// Check the version and its defining column before running any schema setup.
func checkBagVersion(db *sql.DB, ver int, table *satchel.Catalog) error {
	if ver > satchelVersion {
		return fmt.Errorf("存档版本 %d 高于当前版本 %d，拒绝写入", ver, satchelVersion)
	}
	if ver == satchelVersion {
		if table == nil {
			return fmt.Errorf("存档版本 2 含多格行囊，请使用支持多格行囊及完整物品表的服务端恢复。拒绝写入")
		}
		var valid bool
		if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM roster WHERE satchel=1)").Scan(&valid); err != nil || !valid {
			return fmt.Errorf("存档版本 2 缺少多格行囊角色记录，请检查备份。拒绝写入")
		}
	}
	return nil
}

// Called during creation or explicit conversion while holding d.mu. DDL,
// version guard, equipment and receipt share the same rollback boundary.
func (d *DB) enableSatchel(tx *sql.Tx, cid int64) error {
	if !d.multi.Load() {
		if _, err := tx.Exec("ALTER TABLE roster ADD COLUMN satchel INTEGER NOT NULL DEFAULT 0 CHECK(satchel IN (0,1))"); err != nil {
			return err
		}
		if err := expandSatchels(tx); err != nil {
			return err
		}
		if _, err := tx.Exec("PRAGMA user_version=2"); err != nil {
			return err
		}
	}
	_, err := tx.Exec("UPDATE roster SET satchel=1 WHERE cid=?", cid)
	return err
}

// The legacy grid stored y*8+x. Retain both coordinates when adding two
// columns. The marker commits with the move, including on PostgreSQL.
func expandSatchels(tx *sql.Tx) error {
	for _, q := range []string{
		"CREATE TABLE IF NOT EXISTS bag_geometry (k INTEGER PRIMARY KEY, cols INTEGER NOT NULL)",
		"INSERT INTO bag_geometry(k,cols) VALUES (1,8) ON CONFLICT(k) DO NOTHING",
	} {
		if _, err := tx.Exec(q); err != nil {
			return err
		}
	}
	var cols int
	if err := tx.QueryRow("SELECT cols FROM bag_geometry WHERE k=1").Scan(&cols); err != nil {
		return err
	}
	if cols == satchel.Columns {
		return nil
	}
	if cols != 8 {
		return fmt.Errorf("不支持的行囊列数 %d", cols)
	}
	// Move from high to low so unique position indexes remain valid.
	for i := 39; i >= 8; i-- {
		if _, err := tx.Exec("UPDATE holding SET slot=? WHERE container=? AND slot=? AND cid IN (SELECT cid FROM roster WHERE satchel=1)", i/8*satchel.Columns+i%8, BoxBag, i); err != nil {
			return err
		}
	}
	_, err := tx.Exec("UPDATE bag_geometry SET cols=? WHERE k=1", satchel.Columns)
	return err
}

func upgradeBagGeometry(pool *sql.DB) error {
	tx, err := pool.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = expandSatchels(tx); err != nil {
		return err
	}
	return tx.Commit()
}
