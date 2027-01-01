package nxstore

import "reliquia/server/internal/next/attire"

import "database/sql"

const (
	GemLife    = 2000001
	GemSoul    = 2000002
	GemHarmony = 2000004
	LifeJewel  = 2000060
)

// The source is always in the bag. The server derives the next level from
// the selected instance, never from the client's preview.
type GemUpgrade struct {
	Source, SourceRev, Target, TargetRev, Box int64
	Slot, TargetSlot, SourceQty               int
}

func SocketStone(tpl int) bool { return tpl >= 2010001 && tpl <= 2010045 && tpl%10 >= 1 && tpl%10 <= 5 }

func IsGem(tpl int) bool {
	return tpl == GemLife || tpl == GemSoul || tpl == GemHarmony
}

func nextGem(plus int) int {
	switch {
	case plus < 0 || plus >= 15:
		return 0
	case plus < 6:
		return GemLife
	case plus < 9:
		return GemSoul
	default:
		return GemHarmony
	}
}

// ArmouredCloak includes old drift drops that used the guard cloak family.
func ArmouredCloak(tpl int) bool {
	return tpl == FeatherCloak || tpl/1000 == 1064 || tpl/1000 == 1076
}

// Only equipment with an actual combat stat may consume a gem. The hero's
// sword is permanent and must be accessible while still equipped.
func gemGearSlot(tpl int) int {
	if p, ok := attire.Get(tpl); ok && p.Slot != 2 {
		return p.Slot
	}
	family, level := tpl/1000, tpl%1000
	if level < 1 || level > 200 {
		return 0
	}
	switch {
	case family >= 1001 && family <= 1006, family >= 1021 && family <= 1023, tpl == SpineBow, tpl == 1090001:
		return 1
	case family >= 1031 && family <= 1035, family >= 1041 && family <= 1045, family >= 1051 && family <= 1055:
		return family%10 + 2
	case tpl == 1073022:
		return 7
	case ArmouredCloak(tpl):
		return 11
	case family == 1077, family == 1078:
		return family - 1073
	case tpl == 1090002:
		return 4
	}
	return 0
}

func (d *DB) ApplyGem(cid int64, op GemUpgrade) (int64, error) {
	if op.Source <= 0 || op.Target <= 0 || op.Source == op.Target || op.SourceRev <= 0 || op.TargetRev <= 0 ||
		op.Slot < 0 || op.Slot >= 80 || op.TargetSlot < 0 || op.TargetSlot >= 80 ||
		(op.Box != BoxBag && op.Box != BoxEquip) {
		return 0, ErrRange
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	gem, bind, err := chosenMaterial(tx, cid, op.Slot, op.Source, op.SourceRev, op.SourceQty)
	if err != nil {
		return 0, err
	}
	var tpl, plus, addition, j1, j2 int
	err = tx.QueryRow("SELECT tpl,plus,addition,jewel1,jewel2 FROM holding WHERE cid=? AND container=? AND slot=? AND iid=? AND rev=? AND qty=1 AND dur>0 AND max_dur>0",
		cid, op.Box, op.TargetSlot, op.Target, op.TargetRev).Scan(&tpl, &plus, &addition, &j1, &j2)
	if err == sql.ErrNoRows {
		return 0, ErrRevision
	}
	if err != nil {
		return 0, err
	}
	slot := gemGearSlot(tpl)
	if slot == 0 || op.Box == BoxEquip && slot != op.TargetSlot {
		return 0, ErrUnmet
	}
	column := "plus=plus+1"
	switch {
	case SocketStone(gem):
		if j1 == 0 {
			column = "jewel1=?"
		} else if j2 == 0 {
			column = "jewel2=?"
		} else {
			return 0, ErrUnmet
		}
	case gem == LifeJewel:
		if addition >= 16 {
			return 0, ErrUnmet
		}
		column = "addition=CASE WHEN addition >= 12 THEN 16 ELSE addition+4 END"
	case !IsGem(gem) || nextGem(plus) != gem:
		return 0, ErrUnmet
	}
	if err = takeOne(tx, cid, op.Source); err != nil {
		return 0, err
	}
	args := []any{bind, bind, cid, op.Target, op.TargetRev}
	if SocketStone(gem) {
		args = append([]any{gem}, args...)
	}
	result, err := tx.Exec("UPDATE holding SET "+column+",bind=CASE WHEN bind>? THEN bind ELSE ? END,rev=rev+1 WHERE cid=? AND iid=? AND rev=?", args...)
	if err != nil {
		return 0, err
	}
	if count, err := result.RowsAffected(); err != nil {
		return 0, err
	} else if count != 1 {
		return 0, ErrRevision
	}
	rev, err := bumpBag(tx, cid)
	if err != nil {
		return 0, err
	}
	if err = d.commit(tx); err != nil {
		return 0, err
	}
	return rev, nil
}
