package nxstore

import "reliquia/server/internal/next/attire"

import "database/sql"

// PC drops currently have the base durability tier. Exclude presets and proofs.
func gearDurability(tpl int) int {
	if attire.Has(tpl) || tpl >= 1001001 && tpl < 1090000 && tpl != 1071001 && tpl != 1072001 {
		return 1000
	}
	return 0
}

// CastHands holds the main and offhand instance IDs at skill commitment.
// An empty pair means unarmed. Only immediate attacks use nil for live slots.
type CastHands [2]int64

// Return the bag revision and whether either hand crossed the zero boundary
// in this transaction. A second lookup could see a different loadout.
func wearHands(tx *sql.Tx, cid int64, hands *CastHands) (int64, bool, error) {
	const wear = `UPDATE holding SET dur=dur-1, rev=rev+1 WHERE cid=? AND dur>0 AND (tpl BETWEEN 1001001 AND 1089999 OR tpl BETWEEN 1101001 AND 1212200) AND `
	var rows *sql.Rows
	var err error
	if hands == nil {
		rows, err = tx.Query(wear+`container=? AND slot IN (1,2) RETURNING dur`, cid, BoxEquip)
	} else {
		// A swap during flight can put either item back in this player's bag.
		// Never wear a replacement, a vaulted item or another owner's gear.
		rows, err = tx.Query(wear+`container IN (?,?) AND iid IN (?,?) RETURNING dur`, cid, BoxEquip, BoxBag, hands[0], hands[1])
	}
	if err != nil {
		return 0, false, err
	}
	defer rows.Close()
	var changed, broken bool
	for rows.Next() {
		var dur int
		if err := rows.Scan(&dur); err != nil {
			return 0, false, err
		}
		changed = true
		broken = broken || dur == 0
	}
	if err := rows.Err(); err != nil || !changed {
		return 0, false, err
	}
	rev, err := bumpBag(tx, cid)
	return rev, broken, err
}

// FieldImpact is the final position and health after one authoritative
// monster tick, including a possible return to camp.
type FieldImpact struct {
	MapKey          string
	X, Y, Board, HP int
	Layer           byte
	Roll            int
	CampPenalty     bool
}

func (d *DB) SaveImpact(cid int64, hit FieldImpact) (int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sql == nil {
		return 0, ErrMissing
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if err = saveLayer(tx, cid, hit.MapKey, hit.X, hit.Y, hit.Board, hit.HP, hit.Layer); err != nil {
		return 0, err
	}
	rev, err := wearArmour(tx, cid, hit.Roll, hit.CampPenalty)
	if err != nil {
		return 0, err
	}
	if err := d.commit(tx); err != nil {
		return 0, err
	}
	return rev, nil
}

func wearArmour(tx *sql.Tx, cid int64, roll int, campPenalty bool) (int64, error) {
	rows, err := tx.Query(`SELECT iid,slot FROM holding WHERE cid=? AND container=? AND dur>0
		AND (tpl BETWEEN 1001001 AND 1089999 OR tpl BETWEEN 1101001 AND 1212200) AND tpl NOT IN (1071001,1072001) ORDER BY slot`, cid, BoxEquip)
	if err != nil {
		return 0, err
	}
	// A return can wear the hands even when there is no armour. With
	// no intact gear at all, persist the camp without invalidating moves.
	var equipped bool
	var slots [9]int64
	armour := slots[:0]
	for rows.Next() {
		var iid int64
		var slot int
		if err := rows.Scan(&iid, &slot); err != nil {
			rows.Close()
			return 0, err
		}
		equipped = true
		if slot >= 3 && slot <= 11 {
			armour = append(armour, iid)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if !equipped || len(armour) == 0 && !campPenalty {
		return 0, nil
	}
	if len(armour) > 0 {
		if _, err = tx.Exec("UPDATE holding SET dur=dur-1, rev=rev+1 WHERE iid=?", armour[uint(roll)%uint(len(armour))]); err != nil {
			return 0, err
		}
	}
	if campPenalty {
		if _, err = tx.Exec(`UPDATE holding SET dur=CASE WHEN dur>(max_dur+49)/50 THEN dur-(max_dur+49)/50 ELSE 0 END, rev=rev+1 WHERE cid=? AND container=? AND dur>0 AND (tpl BETWEEN 1001001 AND 1089999 OR tpl BETWEEN 1101001 AND 1212200) AND tpl NOT IN (1071001,1072001)`, cid, BoxEquip); err != nil {
			return 0, err
		}
	}
	return bumpBag(tx, cid)
}
