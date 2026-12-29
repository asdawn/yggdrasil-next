package nxstore

import (
	"os"
	"path/filepath"
)

// Backup writes a SQLite snapshot including committed WAL pages. Keep the
// previous snapshot until the new file is complete. Caller owns this world.
func (d *DB) Backup(dir string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	tmp, err := os.CreateTemp(dir, ".checkpoint-*.sqlite")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Close(); err != nil {
		return err
	}
	if _, err = d.sql.Exec("VACUUM INTO ?", name); err != nil {
		return err
	}
	return os.Rename(name, filepath.Join(dir, "before-start.sqlite"))
}
