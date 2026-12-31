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
		if _, err := tx.Exec("PRAGMA user_version=2"); err != nil {
			return err
		}
	}
	_, err := tx.Exec("UPDATE roster SET satchel=1 WHERE cid=?", cid)
	return err
}
