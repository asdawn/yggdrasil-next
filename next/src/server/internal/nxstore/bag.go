package nxstore

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"

	"reliquia/server/internal/next/attire"
)

const (
	BoxBag   = 1
	BoxEquip = 2
	// BoxLocker 是角色的野外暂存物，独立于副本待领奖励。
	BoxLocker = 3
	goldBoot  = 1073022
	SpineBow  = 1074040 // 白·透脊长弓，首次穿戴绑定
	shopStack = 99
)

var (
	ErrSpace   = fmt.Errorf("nxstore: 没有空格")
	ErrBalance = fmt.Errorf("nxstore: 余额不足")
	ErrUnmet   = fmt.Errorf("nxstore: 不满足")
	ErrRange   = fmt.Errorf("nxstore: 范围")
)

func migrateBag(db *sql.DB) error {
	if err := addColumns(db, "holding", map[string]string{
		"dig_map":   "TEXT NOT NULL DEFAULT ''",
		"dig_x":     "INTEGER NOT NULL DEFAULT 0",
		"dig_y":     "INTEGER NOT NULL DEFAULT 0",
		"container": "INTEGER NOT NULL DEFAULT 2",
		"qty":       "INTEGER NOT NULL DEFAULT 1",
		"dur":       "INTEGER NOT NULL DEFAULT 1000",
		"max_dur":   "INTEGER NOT NULL DEFAULT 1000",
		"grade":     "INTEGER NOT NULL DEFAULT 0",
		"plus":      "INTEGER NOT NULL DEFAULT 0",
		"rune1":     "INTEGER NOT NULL DEFAULT 0",
		"rune2":     "INTEGER NOT NULL DEFAULT 0",
		"jewel1":    "INTEGER NOT NULL DEFAULT 0",
		"jewel2":    "INTEGER NOT NULL DEFAULT 0",
		"addition":  "INTEGER NOT NULL DEFAULT 0",
		"plain":     "INTEGER NOT NULL DEFAULT 0",
		"blessing":  "INTEGER NOT NULL DEFAULT 0",
	}); err != nil {
		return err
	}
	if _, err := db.Exec("CREATE INDEX IF NOT EXISTS holding_owner ON holding(cid,container,iid)"); err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	if err = migrateNamed(tx); err != nil {
		tx.Rollback()
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	// Former drops had both fields unset. Never reset wear on existing gear.
	if _, err := db.Exec(`UPDATE holding SET dur=1000,max_dur=1000 WHERE max_dur=0 AND dur=0 AND tpl BETWEEN 1001001 AND 1089999 AND tpl NOT IN (1071001,1072001)`); err != nil {
		return err
	}
	return addColumns(db, "roster", map[string]string{
		"fairy_tier": "INTEGER NOT NULL DEFAULT 0",
		"str_n":      "INTEGER NOT NULL DEFAULT 0",
		"agi_n":      "INTEGER NOT NULL DEFAULT 0",
		"vit_n":      "INTEGER NOT NULL DEFAULT 0",
		"spi_n":      "INTEGER NOT NULL DEFAULT 0",
		"bag_rev":    "INTEGER NOT NULL DEFAULT 1",
		// No retroactive supply entitlement for characters in older worlds.
		"starter_supplies": "INTEGER NOT NULL DEFAULT 0 CHECK(starter_supplies IN (0,1))",
	})
}

func migrateTrail(db *sql.DB) error {
	return addColumns(db, "roster", map[string]string{
		"fairy_tier": "INTEGER NOT NULL DEFAULT 0",
		"hp":         "INTEGER NOT NULL DEFAULT 0",
		"beasts":     "INTEGER NOT NULL DEFAULT 0",
		"fangs":      "INTEGER NOT NULL DEFAULT 0",
		"kit":        "INTEGER NOT NULL DEFAULT 0",
	})
}

func addColumns(db *sql.DB, table string, cols map[string]string) error {
	rows, err := db.Query(`PRAGMA table_info(` + table + `)`)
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
	for name, decl := range cols {
		if have[name] {
			continue
		}
		if _, err := db.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + name + ` ` + decl); err != nil {
			return err
		}
	}
	return nil
}

func HashToken(plain string) []byte {
	sum := sha256.Sum256([]byte("nx-token-v1:" + plain))
	return sum[:]
}

func newToken() (plain string, hash []byte, err error) {
	raw := make([]byte, 16)
	if _, err = rand.Read(raw); err != nil {
		return "", nil, err
	}
	plain = hex.EncodeToString(raw)
	return plain, HashToken(plain), nil
}

func (d *DB) IssueToken(aid int64) (plain string, ver int64, err error) {
	plain, hash, err := newToken()
	if err != nil {
		return "", 0, err
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return "", 0, err
	}
	err = tx.QueryRow(`UPDATE account SET token_hash=?, token_ver=token_ver+1 WHERE aid=? RETURNING token_ver`, hash, aid).Scan(&ver)
	if err != nil {
		tx.Rollback()
		return "", 0, err
	}
	if err := d.commit(tx); err != nil {
		return "", 0, err
	}
	return plain, ver, nil
}

func (d *DB) AuthToken(login string, hash []byte) (Account, error) {
	var a Account
	var got []byte
	err := d.sql.QueryRow(`SELECT aid, token_ver, roster_rev, token_hash FROM account WHERE login_key=?`, login).
		Scan(&a.AID, &a.TokenVer, &a.RosterRev, &got)
	if err == sql.ErrNoRows || (err == nil && !sha256Eq(got, hash)) {
		return Account{}, ErrAuth
	}
	if err != nil {
		return Account{}, err
	}
	a.Login = login
	return a, nil
}

func (d *DB) BagRev(cid int64) (int64, error) {
	rev, _, err := d.BagStatus(cid)
	return rev, err
}

func (d *DB) BagStatus(cid int64) (int64, bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sql == nil {
		return 0, false, ErrMissing
	}
	var n int64
	var pending bool
	err := d.sql.QueryRow(`SELECT bag_rev,starter_supplies FROM roster WHERE cid=?`, cid).Scan(&n, &pending)
	if err == sql.ErrNoRows {
		return 0, false, ErrMissing
	}
	return n, pending, err
}

func (d *DB) Axes(cid int64) ([4]int, error) {
	var a [4]int
	err := d.sql.QueryRow(`SELECT str_n, agi_n, vit_n, spi_n FROM roster WHERE cid=?`, cid).Scan(&a[0], &a[1], &a[2], &a[3])
	if err == sql.ErrNoRows {
		return a, ErrMissing
	}
	return a, err
}

func (d *DB) SaveAxes(cid, charRev int64, before, a [4]int) error {
	res, err := d.sql.Exec(`UPDATE roster SET str_n=?, agi_n=?, vit_n=?, spi_n=?
		WHERE cid=? AND char_rev=? AND str_n=? AND agi_n=? AND vit_n=? AND spi_n=?`,
		a[0], a[1], a[2], a[3], cid, charRev, before[0], before[1], before[2], before[3])
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrRevision
	}
	return nil
}

func (d *DB) SetDur(iid int64, dur int) error {
	res, err := d.sql.Exec(`UPDATE holding SET dur=?,rev=rev+1 WHERE iid=?`, dur, iid)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrMissing
	}
	return nil
}

// Keep ordinary medicines unbound and royal dew bound. Fill compatible
// stacks in slot order, then use at most one new slot.
// The purchase transaction also rolls back partial fills on ErrSpace.
func (d *DB) addPurchase(tx *sql.Tx, cid int64, tpl, qty int) error {
	// Equipment is never stacked, including two copies of the same blade.
	if tpl >= 1000000 && tpl < 2000000 {
		if _, ok := SmithPrice(tpl); !ok || qty != 1 {
			return ErrRange
		}
		slot, err := d.freeBag(tx, cid, tpl, 1)
		if err != nil {
			return err
		}
		iid, err := d.alloc(tx)
		if err != nil {
			return err
		}
		_, err = tx.Exec("INSERT INTO holding(iid,cid,tpl,slot,rev,bind,container,qty,dur,max_dur,grade,plain) VALUES(?,?,?,?,1,0,?,1,1000,1000,1,1)", iid, cid, tpl, slot, BoxBag)
		return err
	}
	bind := 0
	if tpl == ReassignDew {
		bind = BindStarter
	}
	return d.addPotionStack(tx, cid, tpl, qty, bind)
}

func (d *DB) addPotionStack(tx *sql.Tx, cid int64, tpl, qty, bind int) error {
	for qty > 0 {
		var iid int64
		var have int
		err := tx.QueryRow(fillStackSQL, cid, BoxBag, tpl, bind, shopStack).Scan(&iid, &have)
		if err == sql.ErrNoRows {
			slot, err := d.freeBag(tx, cid, tpl, qty)
			if err != nil {
				return err
			}
			iid, err = d.alloc(tx)
			if err != nil {
				return err
			}
			_, err = tx.Exec(`INSERT INTO holding(iid, cid, tpl, slot, rev, bind, container, qty, dur, max_dur) VALUES(?,?,?,?,1,?,?,?,0,0)`,
				iid, cid, tpl, slot, bind, BoxBag, qty)
			return err
		}
		if err != nil {
			return err
		}
		add := min(shopStack-have, qty)
		if _, err = tx.Exec(`UPDATE holding SET qty=qty+?, rev=rev+1 WHERE iid=?`, add, iid); err != nil {
			return err
		}
		qty -= add
	}
	return nil
}

// ClaimStarterSupplies places the entire pack or none. The entitlement,
// any partial stack fills and the single bag revision commit together.
func (d *DB) ClaimStarterSupplies(cid int64) (int64, bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sql == nil {
		return 0, false, ErrMissing
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	res, err := tx.Exec("UPDATE roster SET starter_supplies=0 WHERE cid=? AND starter_supplies=1", cid)
	if err != nil {
		return 0, false, err
	}
	if count, err := res.RowsAffected(); err != nil || count != 1 {
		return 0, false, err
	}
	if err = d.addPotionStack(tx, cid, 2100001, 5, BindStarter); err != nil {
		return 0, false, err
	}
	if err = d.addPotionStack(tx, cid, 2100011, 3, BindStarter); err != nil {
		return 0, false, err
	}
	rev, err := bumpBag(tx, cid)
	if err != nil {
		return 0, false, err
	}
	if err := d.commit(tx); err != nil {
		return 0, false, err
	}
	return rev, true, nil
}

func (d *DB) Buy(cid, expectRev, price int64, tpl, qty int) (coin, rev, bag int64, err error) {
	if tpl <= 0 || qty < 1 || qty > shopStack || price < 0 || tpl == ReassignDew && (price != DewPrice || qty != 1) {
		return 0, 0, 0, ErrRange
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, 0, 0, err
	}
	defer func() {
		if err != nil {
			tx.Rollback()
		}
	}()
	if err = tx.QueryRow(`SELECT coin, rev FROM wallet WHERE cid=?`, cid).Scan(&coin, &rev); err != nil {
		if err == sql.ErrNoRows {
			err = ErrMissing
		}
		return 0, 0, 0, err
	}
	if rev != expectRev {
		err = ErrRevision
		return 0, 0, 0, err
	}
	if coin < price {
		err = ErrBalance
		return 0, 0, 0, err
	}
	if err = d.addPurchase(tx, cid, tpl, qty); err != nil {
		return 0, 0, 0, err
	}
	next := coin - price
	if _, err = tx.Exec(`UPDATE wallet SET coin=?, rev=? WHERE cid=? AND coin=?`, next, rev+1, cid, coin); err != nil {
		return 0, 0, 0, err
	}
	bag, err = bumpBag(tx, cid)
	if err != nil {
		return 0, 0, 0, err
	}
	if err = d.commit(tx); err != nil {
		return 0, 0, 0, err
	}
	return next, rev + 1, bag, nil
}

// ClaimHuntBook commits the skill unlock and the bound item together. The
// predicate on kit also protects against a replay from a stale connection.
func (d *DB) ClaimHuntBook(cid int64, slot, tpl int) (int64, bool, error) {
	if tpl <= 0 || (slot != 2 && slot != 3) {
		return 0, false, ErrRange
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	query := `UPDATE roster SET kit=kit|1 WHERE cid=? AND (kit&3)=0 AND beasts>=10 AND fangs>=5`
	if slot == 3 {
		query = `UPDATE roster SET kit=kit|4 WHERE cid=? AND (kit&3) IN (1,2) AND (kit&4)=0`
	}
	res, err := tx.Exec(query, cid)
	if err != nil {
		return 0, false, err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return 0, false, ErrMissing
	}
	return d.commitDrop(tx, cid, FieldDrop{Tpl: tpl, Bind: BindStarter})
}

// Give 放入绑定的一件物品，不扣 AQUA。满包返回 ErrSpace。
func (d *DB) Give(cid int64, tpl int) (bag int64, err error) {
	return d.GiveBound(cid, tpl, BindStarter)
}

func (d *DB) GiveBound(cid int64, tpl, bind int) (bag int64, err error) {
	return d.grantHolding(cid, tpl, bind, 0, 0, false)
}

func (d *DB) GiveDrop(cid int64, tpl, bind, grade, plus int) (int64, error) {
	return d.grantHolding(cid, tpl, bind, grade, plus, true)
}

func validGrant(tpl, bind, grade, plus int) bool {
	return tpl > 0 && attire.ValidGrade(tpl, grade) && (bind == 0 || bind == BindStarter) &&
		grade >= 0 && grade <= 7 && plus >= 0 && plus <= 15 &&
		(grade == 0 && plus == 0 || gearDurability(tpl) != 0)
}

func (d *DB) grantHolding(cid int64, tpl, bind, grade, plus int, fromField bool) (bag int64, err error) {
	if !validGrant(tpl, bind, grade, plus) {
		return 0, ErrRange
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, err
	}
	defer func() {
		if err != nil {
			tx.Rollback()
		}
	}()
	var n int
	if err = tx.QueryRow(`SELECT COUNT(1) FROM roster WHERE cid=?`, cid).Scan(&n); err != nil {
		return 0, err
	}
	if n != 1 {
		err = ErrMissing
		return 0, err
	}
	bag, err = d.giveDropIn(tx, cid, tpl, bind, grade, plus, fromField)
	if err != nil {
		return 0, err
	}
	if err = d.commit(tx); err != nil {
		return 0, err
	}
	return bag, nil
}

func (d *DB) giveIn(tx *sql.Tx, cid int64, tpl, bind int) (bag int64, err error) {
	return d.giveDropIn(tx, cid, tpl, bind, 0, 0, false)
}

// A stack's capacity is independent of whether a particular reward or
// transfer is allowed to fill it. Equipment, charts and charms are unique.
func stackCapacity(tpl int) int {
	if tpl == LifeJewel || SocketStone(tpl) {
		return 999
	}
	switch {
	case tpl >= 2000001 && tpl <= 2000014, tpl >= 2000021 && tpl <= 2000023, tpl >= 2000041 && tpl <= 2000043:
		return 999
	case tpl == GoldCoin || tpl >= 2000031 && tpl <= 2000036 || tpl >= 2100101 && tpl <= 2100130:
		return 999
	case tpl >= 2100001 && tpl <= 2100003, tpl >= 2100011 && tpl <= 2100013, tpl == 2100021, tpl == TownScroll, tpl == 2000050:
		return shopStack
	}
	return 1
}

// Shared by forge capacity checks and delivery. A stack with its own
// metadata must never absorb a plain reward or be changed by a preview.
const openStackRows = ` FROM holding WHERE cid=? AND container=? AND slot BETWEEN 0 AND 79
 AND tpl=? AND bind=? AND qty>0 AND qty<? AND ` + plainVaultStack + ` ORDER BY slot LIMIT 1`
const openStackSQL = `SELECT iid` + openStackRows
const fillStackSQL = `SELECT iid,qty` + openStackRows

func deliveryLimit(tpl, bind int, fromField bool) int {
	stackLimit := stackCapacity(tpl)
	// Only bound HP/MP potions merge under the field pickup rules.
	// Satchel expedition supplies opt in, legacy expedition bags do not.
	if stackLimit == shopStack && (!fromField || bind != BindStarter || tpl == 2100021 || tpl == 2000050) {
		return 1
	}
	return stackLimit
}

func stackOne(tx *sql.Tx, cid int64, tpl, bind int, fromField bool) (bool, error) {
	stackLimit := deliveryLimit(tpl, bind, fromField)
	if stackLimit > 1 {
		res, err := tx.Exec("UPDATE holding SET qty=qty+1,rev=rev+1 WHERE iid=("+openStackSQL+")", cid, BoxBag, tpl, bind, stackLimit)
		if err != nil {
			return false, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return false, err
		}
		return n == 1, nil
	}
	return false, nil
}

func (d *DB) giveDropIn(tx *sql.Tx, cid int64, tpl, bind, grade, plus int, fromField bool) (int64, error) {
	if err := d.placeDropIn(tx, cid, tpl, bind, grade, plus, fromField); err != nil {
		return 0, err
	}
	return bumpBag(tx, cid)
}

// The caller bumps the bag revision once for the complete transaction.
func (d *DB) placeDropIn(tx *sql.Tx, cid int64, tpl, bind, grade, plus int, fromField bool) error {
	if !attire.ValidGrade(tpl, grade) {
		return ErrRange
	}
	if grade == 0 && plus == 0 {
		if merged, err := stackOne(tx, cid, tpl, bind, fromField); err != nil {
			return err
		} else if merged {
			return nil
		}
	}
	slot, err := d.freeBag(tx, cid, tpl, 1)
	if err != nil {
		return err
	}
	iid, err := d.alloc(tx)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO holding(iid, cid, tpl, slot, rev, bind, container, qty, dur, max_dur, grade, plus) VALUES(?,?,?,?,1,?,?,?,?,?,?,?)`,
		iid, cid, tpl, slot, bind, BoxBag, 1, gearDurability(tpl), gearDurability(tpl), grade, plus)
	return err
}

func (d *DB) Sell(cid, expectRev, iid, itemRev int64, qty int, pay int64) (coin, rev, bag int64, err error) {
	if qty < 1 || pay < 0 {
		return 0, 0, 0, ErrRange
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, 0, 0, err
	}
	defer func() {
		if err != nil {
			tx.Rollback()
		}
	}()
	var owner int64
	var have, bind, container int
	var version int64
	if err = tx.QueryRow(`SELECT cid, qty, bind, container, rev FROM holding WHERE iid=?`, iid).Scan(&owner, &have, &bind, &container, &version); err != nil {
		if err == sql.ErrNoRows {
			err = ErrMissing
		}
		return 0, 0, 0, err
	}
	if owner != cid {
		err = ErrOwner
		return 0, 0, 0, err
	}
	if bind != 0 {
		err = ErrBound
		return 0, 0, 0, err
	}
	if version != itemRev {
		return 0, 0, 0, ErrRevision
	}
	if container != BoxBag || qty > have {
		err = ErrUnmet
		return 0, 0, 0, err
	}
	if err = tx.QueryRow(`SELECT coin, rev FROM wallet WHERE cid=?`, cid).Scan(&coin, &rev); err != nil {
		return 0, 0, 0, err
	}
	if rev != expectRev {
		err = ErrRevision
		return 0, 0, 0, err
	}
	if qty == have {
		if _, err = tx.Exec(`DELETE FROM holding WHERE iid=?`, iid); err != nil {
			return 0, 0, 0, err
		}
	} else if _, err = tx.Exec(`UPDATE holding SET qty=qty-?, rev=rev+1 WHERE iid=?`, qty, iid); err != nil {
		return 0, 0, 0, err
	}
	next := coin + pay
	if _, err = tx.Exec(`UPDATE wallet SET coin=?, rev=? WHERE cid=? AND coin=?`, next, rev+1, cid, coin); err != nil {
		return 0, 0, 0, err
	}
	bag, err = bumpBag(tx, cid)
	if err != nil {
		return 0, 0, 0, err
	}
	if err = d.commit(tx); err != nil {
		return 0, 0, 0, err
	}
	return next, rev + 1, bag, nil
}

// Consume 从背包里扣一件。expectRev>0 时核对物品修订。
func (d *DB) Consume(cid, iid, expectRev int64) (int64, error) {
	return d.consume(cid, iid, expectRev, nil)
}

// ConsumeAt 同时保存服药后的生命和返回位置。绑定药可用，不可移交。
func (d *DB) ConsumeAt(cid, iid, expectRev int64, place FieldPlace) (int64, error) {
	return d.consume(cid, iid, expectRev, &place)
}

func (d *DB) consume(cid, iid, expectRev int64, place *FieldPlace) (bag int64, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sql == nil {
		return 0, ErrMissing
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, err
	}
	defer func() {
		if err != nil {
			tx.Rollback()
		}
	}()
	var owner int64
	var have, container int
	var rev int64
	if err = tx.QueryRow(`SELECT cid, qty, container, rev FROM holding WHERE iid=?`, iid).Scan(&owner, &have, &container, &rev); err != nil {
		if err == sql.ErrNoRows {
			err = ErrMissing
		}
		return 0, err
	}
	if owner != cid {
		err = ErrOwner
		return 0, err
	}
	if container != BoxBag || have < 1 {
		err = ErrUnmet
		return 0, err
	}
	if expectRev > 0 && rev != expectRev {
		err = ErrRevision
		return 0, err
	}
	if have == 1 {
		if _, err = tx.Exec(`DELETE FROM holding WHERE iid=?`, iid); err != nil {
			return 0, err
		}
	} else if _, err = tx.Exec(`UPDATE holding SET qty=qty-1, rev=rev+1 WHERE iid=?`, iid); err != nil {
		return 0, err
	}
	if place != nil {
		if err = saveLayer(tx, cid, place.MapKey, place.X, place.Y, place.Board, place.HP, place.Layer); err != nil {
			return 0, err
		}
	}
	bag, err = bumpBag(tx, cid)
	if err != nil {
		return 0, err
	}
	if err = d.commit(tx); err != nil {
		return 0, err
	}
	return bag, nil
}

func (d *DB) Mend(cid, expectRev, iid, itemRev, fee int64) (coin, rev int64, err error) {
	if fee < 0 {
		return 0, 0, ErrRange
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, 0, err
	}
	defer func() {
		if err != nil {
			tx.Rollback()
		}
	}()
	var owner int64
	var dur, maxDur int
	var version int64
	if err = tx.QueryRow(`SELECT cid, dur, max_dur, rev FROM holding WHERE iid=? AND container IN (?,?)`, iid, BoxBag, BoxEquip).Scan(&owner, &dur, &maxDur, &version); err != nil {
		if err == sql.ErrNoRows {
			err = ErrMissing
		}
		return 0, 0, err
	}
	if owner != cid {
		err = ErrOwner
		return 0, 0, err
	}
	if version != itemRev {
		return 0, 0, ErrRevision
	}
	if maxDur <= 0 || dur >= maxDur {
		err = ErrUnmet
		return 0, 0, err
	}
	if err = tx.QueryRow(`SELECT coin, rev FROM wallet WHERE cid=?`, cid).Scan(&coin, &rev); err != nil {
		return 0, 0, err
	}
	if rev != expectRev {
		err = ErrRevision
		return 0, 0, err
	}
	if coin < fee {
		err = ErrBalance
		return 0, 0, err
	}
	if _, err = tx.Exec(`UPDATE holding SET dur=?, rev=rev+1 WHERE iid=?`, maxDur, iid); err != nil {
		return 0, 0, err
	}
	if _, err = bumpBag(tx, cid); err != nil {
		return 0, 0, err
	}
	next := coin
	nextRev := rev
	if fee > 0 {
		next = coin - fee
		nextRev = rev + 1
		if _, err = tx.Exec(`UPDATE wallet SET coin=?, rev=? WHERE cid=? AND coin=?`, next, nextRev, cid, coin); err != nil {
			return 0, 0, err
		}
	}
	if err = d.commit(tx); err != nil {
		return 0, 0, err
	}
	return next, nextRev, nil
}

func (d *DB) Relocate(cid int64, verb int, srcBox int64, srcSlot int, dstBox int64, dstSlot int) (bag int64, err error) {
	return d.MoveItem(cid, ItemMove{Verb: verb, From: srcBox, Slot: srcSlot, To: dstBox, Target: dstSlot})
}

type ItemMove struct {
	Verb, Slot, Target        int
	From, To, IID, Revision   int64
	CharRev, BagRev           int64
	TargetIID, TargetRevision int64   // paired only for explicit bag swaps
	Wearer                    *Wearer // required for connected equip actions
}

// BindsOnEquip is also used by the progression replay when it retires a
// field weapon. A worn named bow must not become vendor income.
func BindsOnEquip(tpl, grade int) bool {
	return tpl == goldBoot || tpl == SpineBow || tpl == FeatherCloak || guardPiece(tpl) || FieldGuardPiece(tpl) && grade == GuardGrade
}

// Validate the selected instance in the same transaction that swaps slots.
// Older terminals can send two zeros for the item identity.
func (d *DB) MoveItem(cid int64, move ItemMove) (bag int64, err error) {
	if move.Verb == 21 || move.Verb == 23 {
		return d.convertSatchel(cid, move)
	}
	verb, srcBox, srcSlot, dstBox, dstSlot := move.Verb, move.From, move.Slot, move.To, move.Target
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, err
	}
	defer func() {
		if err != nil {
			tx.Rollback()
		}
	}()
	state, err := d.bagState(tx, cid)
	if err != nil {
		return 0, err
	}
	if state.multi {
		return d.moveSatchel(tx, cid, move, state)
	}
	rows, err := tx.Query(`SELECT iid, tpl, container, slot, bind, rev, grade FROM holding WHERE cid=? AND container IN (?,?)`, cid, BoxBag, BoxEquip)
	if err != nil {
		return 0, err
	}
	type row struct {
		iid, box, rev          int64
		tpl, slot, bind, grade int
	}
	var items []row
	var hands handPair
	for rows.Next() {
		var it row
		if err = rows.Scan(&it.iid, &it.tpl, &it.box, &it.slot, &it.bind, &it.rev, &it.grade); err != nil {
			rows.Close()
			return 0, err
		}
		if it.box == BoxEquip {
			hands.worn(it.slot, it.tpl, it.iid)
		}
		items = append(items, it)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return 0, err
	}
	src := -1
	for i := range items {
		if items[i].box == srcBox && items[i].slot == srcSlot {
			src = i
			break
		}
	}
	if src < 0 {
		err = ErrMissing
		return 0, err
	}
	if (move.IID != 0 || move.Revision != 0) && (move.IID != items[src].iid || move.Revision != items[src].rev) {
		return 0, ErrRevision
	}
	switch verb {
	case 1:
		if srcBox != BoxBag || dstBox != BoxBag || dstSlot < 0 || dstSlot >= 48 {
			err = ErrRange
			return 0, err
		}
	case 2:
		if srcBox != BoxBag || dstBox != BoxEquip || dstSlot < 1 || dstSlot > 11 {
			err = ErrRange
			return 0, err
		}
	case 3:
		if srcBox != BoxEquip || dstBox != BoxBag {
			err = ErrRange
			return 0, err
		}
		if dstSlot == 0 {
			used := map[int]bool{}
			for _, it := range items {
				if it.box == BoxBag {
					used[it.slot] = true
				}
			}
			dstSlot = -1
			for s := 0; s < 48; s++ {
				if !used[s] {
					dstSlot = s
					break
				}
			}
			if dstSlot < 0 {
				err = ErrSpace
				return 0, err
			}
		} else if dstSlot < 0 || dstSlot >= 48 {
			err = ErrRange
			return 0, err
		}
	default:
		err = ErrRange
		return 0, err
	}
	if srcBox == dstBox && srcSlot == dstSlot {
		err = ErrUnmet
		return 0, err
	}
	dst := -1
	for i := range items {
		if items[i].box == dstBox && items[i].slot == dstSlot && items[i].iid != items[src].iid {
			dst = i
			break
		}
	}
	if verb == 3 && dst >= 0 {
		return 0, ErrSpace
	}
	removeOff, err := hands.removeOff(move, items[src].tpl)
	if err != nil {
		return 0, err
	}
	bind := items[src].bind
	if verb == 2 && BindsOnEquip(items[src].tpl, items[src].grade) {
		bind = BindStarter
	}
	if dst < 0 {
		_, err = tx.Exec(`UPDATE holding SET container=?, slot=?, rev=rev+1, bind=? WHERE iid=?`, dstBox, dstSlot, bind, items[src].iid)
	} else {
		_, err = tx.Exec(`UPDATE holding SET container=?, slot=?, rev=rev+1, bind=? WHERE iid=?`, dstBox, dstSlot, bind, items[src].iid)
		if err == nil {
			_, err = tx.Exec(`UPDATE holding SET container=?, slot=?, rev=rev+1 WHERE iid=?`, srcBox, srcSlot, items[dst].iid)
		}
	}
	if err == nil && removeOff {
		slot, spaceErr := freeSingleSlot(tx, cid)
		if spaceErr != nil {
			return 0, spaceErr
		}
		_, err = tx.Exec(`UPDATE holding SET container=?, slot=?, rev=rev+1 WHERE iid=?`, BoxBag, slot, hands.offID)
	}
	if err != nil {
		return 0, err
	}
	bag, err = bumpBag(tx, cid)
	if err != nil {
		return 0, err
	}
	if err = d.commit(tx); err != nil {
		return 0, err
	}
	return bag, nil
}

func freeSingleSlot(tx *sql.Tx, cid int64) (int, error) {
	rows, err := tx.Query(`SELECT slot FROM holding WHERE cid=? AND container=?`, cid, BoxBag)
	if err != nil {
		return 0, err
	}
	used := map[int]bool{}
	for rows.Next() {
		var slot int
		if err := rows.Scan(&slot); err != nil {
			rows.Close()
			return 0, err
		}
		used[slot] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for s := 0; s < 48; s++ {
		if !used[s] {
			return s, nil
		}
	}
	return 0, ErrSpace
}

func bumpBag(tx *sql.Tx, cid int64) (int64, error) {
	var n int64
	err := tx.QueryRow(`UPDATE roster SET bag_rev=bag_rev+1 WHERE cid=? RETURNING bag_rev`, cid).Scan(&n)
	return n, err
}
