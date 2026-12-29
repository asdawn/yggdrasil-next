package nxstore

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

// Build a closed v0 fixture and open only a copy, twice. Cover persisted
// sites as well as player position. A second conversion would change all four.
func TestWildFieldSaveCopy(t *testing.T) {
	source, target := t.TempDir(), t.TempDir()
	if err := Init(source, "next"); err != nil {
		t.Fatal(err)
	}
	old, err := sql.Open("sqlite", filepath.Join(source, "world.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.Exec(`PRAGMA user_version=0;
    INSERT INTO roster(cid,aid,name,name_key,track,look,sex,job,level,map_key,char_rev,x,y)
        VALUES(1,1,'a','a',1,1,1,1,100,'grassland',5,279,32),
              (2,2,'b','b',1,1,1,1,20,'royalia',3,87,32),
              (3,3,'c','c',1,1,1,1,170,'sands',3,336,7);
    INSERT INTO holding(iid,cid,tpl,slot,rev,dig_map,dig_x,dig_y)
        VALUES(2,1,2000051,1,7,'wasteland',408,32);
    INSERT INTO maze_event(world,id,map_key,x,y,plan,expires)
        VALUES('next',7,'cave',120,32,'12',888);
    INSERT INTO rescue_gift(world,cid,started,city,map_key,x,y)
        VALUES('next',1,333,2,'greenmarch',45,36);`)
	if err != nil {
		t.Fatal(err)
	}
	if err = old.Close(); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"world.sqlite", "next.root"} {
		b, err := os.ReadFile(filepath.Join(source, file))
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(target, file), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for attempt := 1; attempt <= 2; attempt++ {
		d, err := Open(target, "next")
		if err != nil {
			t.Fatal(err)
		}
		var ok bool
		err = d.sql.QueryRow(`SELECT
            (SELECT user_version FROM pragma_user_version)=1 AND
            (SELECT x=567 AND y=32 AND char_rev=5 FROM roster WHERE cid=1) AND
            (SELECT x=87 FROM roster WHERE cid=2) AND
            (SELECT x=624 AND y=7 FROM roster WHERE cid=3) AND
            (SELECT dig_x=792 AND dig_y=32 AND rev=7 FROM holding WHERE iid=2) AND
            (SELECT x=216 AND y=32 AND plan='12' FROM maze_event WHERE id=7) AND
            (SELECT x=45 AND y=36 FROM rescue_gift WHERE cid=1)`).Scan(&ok)
		d.Close()
		if err != nil || !ok {
			t.Fatalf("copy open %d: %v %v", attempt, ok, err)
		}
	}
}

func TestFieldUpgradeRollback(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// A failure after roster conversion must leave both the coordinates
	// and schema version untouched for a later retry.
	if _, err = db.Exec(`CREATE TABLE roster(map_key TEXT,x INTEGER,y INTEGER);
    INSERT INTO roster VALUES('cave',144,32)`); err != nil {
		t.Fatal(err)
	}
	if err := upgradeWildFields(db); err == nil {
		t.Fatal("expected missing holding table")
	}
	var x, ver int
	if err := db.QueryRow("SELECT x,user_version FROM roster,pragma_user_version").Scan(&x, &ver); err != nil || x != 144 || ver != 0 {
		t.Fatal(x, ver, err)
	}
}
