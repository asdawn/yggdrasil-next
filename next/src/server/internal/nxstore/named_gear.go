package nxstore

import "database/sql"

// Only convert old gifts once. Binding caused by later crafting must
// survive a restart. SQLite and PostgreSQL use the same marker and SQL.
func migrateNamed(tx *sql.Tx) error {
	r, err := tx.Exec("INSERT INTO meta(k,v) VALUES('named-gear','1') ON CONFLICT(k) DO NOTHING")
	if err != nil {
		return err
	}
	if n, e := r.RowsAffected(); e != nil || n == 0 {
		return e
	}
	_, err = tx.Exec(`UPDATE holding
        SET grade=CASE WHEN grade=7 THEN 7 ELSE 5 END,bind=0,rev=rev+1
        WHERE (tpl BETWEEN 1090001 AND 1090003 OR tpl BETWEEN 1131100 AND 1180200)
          AND (bind<>0 OR grade NOT IN (5,7))`)
	return err
}
