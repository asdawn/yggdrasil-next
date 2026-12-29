package nxstore

import (
	"database/sql"
	"fmt"
)

// Version zero stored consecutive 96x64 sectors. Each sector's original
// footprint is now in the south-west. Keep east-camp arrivals on the safe
// road at the new eastern edge. City, camp, tower and instance grids stay put.
// The original personal treasure and convoy routes are entirely in sector 0.
func upgradeWildFields(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, row := range [][4]string{
		{"roster", "map_key", "x", "y"},
		{"holding", "dig_map", "dig_x", "dig_y"},
		{"maze_event", "map_key", "x", "y"},
		{"rescue_gift", "map_key", "x", "y"},
	} {
		query := fmt.Sprintf(`UPDATE %[1]s SET %[3]s = %[3]s + (%[3]s / 96)*96 +
        CASE WHEN %[3]s %% 96 >= 82 AND %[4]s BETWEEN 27 AND 37 THEN 96 ELSE 0 END
        WHERE %[2]s IN ('grassland','greenmarch','shadowmoor','cave','elfwood','frostvalley','sands','wasteland')
        AND %[3]s >= 82`, row[0], row[1], row[2], row[3])
		if _, err = tx.Exec(query); err != nil {
			return fmt.Errorf("迁移野外坐标 %s: %w", row[0], err)
		}
	}
	// Old binaries reject this value before writing any rows.
	if _, err = tx.Exec("PRAGMA user_version = 1"); err != nil {
		return err
	}
	return tx.Commit()
}
