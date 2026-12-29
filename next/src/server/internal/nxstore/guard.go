package nxstore

import (
	"database/sql"
	"errors"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/satchel"
)

const (
	GuardFee      = 50000
	GuardGrade    = 6
	GuardRevision = 1
	HarmonyRecipe = 501
	PatternRecipe = 504
	GuardPattern  = 2000011
	HarmonyShard  = 2000003
	RunePowder    = 2000008
	RecipeScrap   = 2000009
	FeatherRecipe = 531
	ForestFeather = 2000010
	FeatherCloak  = 1063080
)

var ErrQuoteExpired = errors.New("nxstore: 报价到期")

// GuardTpl follows I02 §3.1. There are no client-selected stats, discounts
// or substitutions. The recipe revision belongs to the whole price table.
func GuardTpl(recipe int64) int {
	switch {
	case recipe >= 511 && recipe <= 513:
		return 2000021 + int(recipe-511)
	case recipe >= 521 && recipe <= 523:
		return 2000031 + 2*int(recipe-521)
	}
	switch recipe {
	case HarmonyRecipe:
		return GemHarmony
	case PatternRecipe:
		return HarmonyShard
	case FeatherRecipe:
		return FeatherCloak
	case 532:
		return 1076110
	case 533:
		return 1077110
	case 534:
		return 1078110
	}
	return 0
}

func RuneRecipe(recipe int64) bool {
	return recipe >= 511 && recipe <= 513 || recipe >= 521 && recipe <= 523
}

func guardPiece(tpl int) bool {
	return tpl == GuardTpl(532) || tpl == GuardTpl(533) || tpl == GuardTpl(534)
}

// Only these two public elite drops use set quality. Keep the lower
// grades of the same templates valid for items obtained before this fix.
func FieldGuardPiece(tpl int) bool {
	return tpl == 1077155 || tpl == 1078195
}

type GuardCost struct {
	Tpl, Qty, Have, Bind int
}

type forgeInput struct {
	id, revision int64
	slot, take   int
}

// The smith, socketing powder and elven recipes draw from the same plain
// bag stacks. Preserve tradable materials when the player did not choose a
// particular stack. Empty the smaller stacks first within each bind class.
const forgeStack = `(slot BETWEEN 0 AND 47 AND bind BETWEEN 0 AND 1 AND qty BETWEEN 1 AND 999 AND ` + plainVaultStack + `)`
const forgeOrder = ` ORDER BY bind DESC,qty,slot`

// This quote is retained by the connection, never reconstructed from a
// confirmation packet. Ten one-item stacks are the worst possible case.
type GuardQuote struct {
	Recipe, WalletRev int64
	Tpl, Second, Bind int
	Grade             byte
	Fee               int64
	Costs             [2]GuardCost
	cid, bagRev       int64
	balance           int64
	inputs            [10]forgeInput
	// Advice only on ErrSpace. Never authorize a hypothetical layout.
	BlockedSize   satchel.Size
	FitsAfterTidy bool
}

func (d *DB) planGuard(tx *sql.Tx, cid, recipe int64) (GuardQuote, error) {
	q := GuardQuote{cid: cid, Recipe: recipe, Tpl: GuardTpl(recipe)}
	if q.Tpl == 0 {
		return q, ErrUnmet
	}
	var job, track int
	err := tx.QueryRow(`SELECT r.job,r.track,r.bag_rev,w.rev,w.coin FROM roster r
		JOIN wallet w ON w.cid=r.cid WHERE r.cid=?`, cid).
		Scan(&job, &track, &q.bagRev, &q.WalletRev, &q.balance)
	if errors.Is(err, sql.ErrNoRows) {
		return q, ErrMissing
	}
	if err != nil {
		return q, err
	}
	normal := track == contract.TrackNormal && job >= 1 && job <= 5
	minBind := 0
	if !normal && !(track == contract.TrackHero && job == contract.HeroJob) {
		return q, ErrUnmet
	}
	switch {
	case recipe == HarmonyRecipe:
		minBind = BindStarter
		q.Costs[0] = GuardCost{Tpl: HarmonyShard, Qty: 3}
	case recipe == PatternRecipe:
		// Spare bound tower and throne patterns are also usable on a
		// fixed hero outfit. Never spend tradable stock on this exchange.
		minBind = BindStarter
		q.Costs[0] = GuardCost{Tpl: GuardPattern, Qty: 4}
	case RuneRecipe(recipe):
		q.Costs[1] = GuardCost{Tpl: RunePowder, Qty: 2}
		if recipe < 521 {
			q.Fee = 2000
			q.Costs[0] = GuardCost{Tpl: RecipeScrap, Qty: 3}
		} else {
			q.Fee, q.Second = 3000, q.Tpl+1
			q.Costs[0] = GuardCost{Tpl: GuardTpl(recipe - 10), Qty: 1}
		}
	case !normal:
		return q, ErrUnmet // hero outfits cannot use crafted equipment
	case recipe == FeatherRecipe:
		q.Grade, q.Fee = 1, 10000
		q.Costs = [2]GuardCost{{Tpl: ForestFeather, Qty: 3}, {Tpl: RunePowder, Qty: 4}}
	default:
		q.Grade, q.Fee = GuardGrade, GuardFee
		q.Costs = [2]GuardCost{{Tpl: GuardPattern, Qty: 2}, {Tpl: RunePowder, Qty: 8}}
	}
	// Keep tradable units if possible, then use smaller stacks to free a
	// slot. Do not consume items from the vault, locker or another character.
	rows, err := tx.Query(`SELECT iid,rev,slot,tpl,qty,bind FROM holding
		WHERE cid=? AND container=? AND tpl>0 AND tpl IN (?,?) AND bind>=? AND `+forgeStack+forgeOrder,
		cid, BoxBag, q.Costs[0].Tpl, q.Costs[1].Tpl, minBind)
	if err != nil {
		return q, err
	}
	defer rows.Close()
	index := 0
	freed := 0
	for rows.Next() {
		var in forgeInput
		var tpl, qty, bind int
		if err = rows.Scan(&in.id, &in.revision, &in.slot, &tpl, &qty, &bind); err != nil {
			return q, err
		}
		c := &q.Costs[0]
		if tpl != c.Tpl {
			c = &q.Costs[1]
		}
		in.take = min(qty, c.Qty-c.Have)
		c.Have += qty
		if in.take <= 0 {
			continue
		}
		q.inputs[index] = in
		index++
		if bind == BindStarter {
			q.Bind, c.Bind = BindStarter, BindStarter
		}
		if qty == in.take {
			freed++
		}
	}
	if err = rows.Err(); err != nil {
		return q, err
	}
	for _, c := range q.Costs {
		if c.Have < c.Qty {
			return q, ErrUnmet
		}
	}
	if q.balance < q.Fee {
		return q, ErrBalance
	}
	state, err := d.bagState(tx, cid)
	if err != nil {
		return q, err
	}
	if state.multi {
		// A free-cell count or a hypothetical tidy can approve a recipe
		// that will not fit without moving the player's gear.
		items, layout, err := carriedItems(tx, cid)
		if err != nil {
			return q, err
		}
		p := SatchelPreview{cid: cid, BagRev: state.bagRev, Items: items, table: *d.table}
		_, err = p.PlanForge(q)
		if size, ok := d.table.Size(q.Tpl); err == ErrSpace && ok && q.Second == 0 && size.W*size.H > 1 {
			q.BlockedSize = size
			// Simulate verb 18 without the output, then account for consumed
			// materials. All three tidy passes preserve old-anchor order
			// among 1×1 stacks, so forgeOrder selects the same instances.
			if sorted, e := d.table.TidyBag(layout); e == nil {
				for i, it := range sorted {
					items[i].Slot = it.Slot
				}
				_, e = p.PlanForge(q)
				q.FitsAfterTidy = e == nil
			}
		}
		return q, err
	}
	// Outputs are distinct, and no recipe consumes its own output. Account
	// for both rune stacks before charging, including slots freed by inputs.
	needed := 0
	for _, tpl := range []int{q.Tpl, q.Second} {
		if tpl == 0 {
			continue
		}
		if limit := stackCapacity(tpl); limit > 1 {
			var iid int64
			err = tx.QueryRow(openStackSQL, cid, BoxBag, tpl, q.Bind, limit).Scan(&iid)
			if err == nil {
				continue
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return q, err
			}
		}
		needed++
	}
	if needed > freed {
		var occupied int
		if err = tx.QueryRow("SELECT count(*) FROM holding WHERE cid=? AND container=? AND slot BETWEEN 0 AND 47", cid, BoxBag).Scan(&occupied); err != nil {
			return q, err
		}
		if occupied+needed-freed > 48 {
			return q, ErrSpace
		}
	}
	return q, nil
}

func (d *DB) QuoteGuard(cid, recipe int64) (GuardQuote, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.sql.Begin()
	if err != nil {
		return GuardQuote{}, err
	}
	defer tx.Rollback()
	return d.planGuard(tx, cid, recipe)
}

// ForgeGuard recomputes the plan under the same transaction that removes
// inputs, charges the wallet and creates the result. Free recipes leave
// both the wallet balance and its revision intact.
func (d *DB) ForgeGuard(cid int64, quote GuardQuote, untilMS int64) (int64, int64, int64, error) {
	if quote.cid != cid {
		return 0, 0, 0, ErrOwner
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, 0, 0, err
	}
	defer tx.Rollback()
	q, err := d.planGuard(tx, cid, quote.Recipe)
	if time.Now().UnixMilli() >= untilMS {
		return 0, 0, 0, ErrQuoteExpired
	}
	if q.WalletRev != quote.WalletRev || q.bagRev != quote.bagRev {
		return 0, 0, 0, ErrRevision
	}
	if err != nil {
		return 0, 0, 0, err
	}
	if q != quote {
		return 0, 0, 0, ErrRevision
	}
	coin, rev := q.balance, q.WalletRev
	if q.Fee > 0 {
		err = tx.QueryRow(`UPDATE wallet SET coin=coin-?,rev=rev+1 WHERE cid=? AND rev=? AND coin>=?
			RETURNING coin,rev`, q.Fee, cid, q.WalletRev, q.Fee).Scan(&coin, &rev)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, 0, 0, ErrRevision
		}
		if err != nil {
			return 0, 0, 0, err
		}
	}
	for _, in := range q.inputs {
		if in.take == 0 {
			break
		}
		result, err := tx.Exec(`DELETE FROM holding WHERE cid=? AND container=? AND iid=? AND rev=? AND qty=?`,
			cid, BoxBag, in.id, in.revision, in.take)
		if err != nil {
			return 0, 0, 0, err
		}
		if count, err := result.RowsAffected(); err != nil {
			return 0, 0, 0, err
		} else if count == 1 {
			continue
		}
		result, err = tx.Exec(`UPDATE holding SET qty=qty-?,rev=rev+1
			WHERE cid=? AND container=? AND iid=? AND rev=? AND qty>?`, in.take, cid, BoxBag, in.id, in.revision, in.take)
		if err != nil {
			return 0, 0, 0, err
		}
		if count, err := result.RowsAffected(); err != nil {
			return 0, 0, 0, err
		} else if count != 1 {
			return 0, 0, 0, ErrRevision
		}
	}
	for _, tpl := range []int{q.Tpl, q.Second} {
		if tpl != 0 {
			if err = d.placeDropIn(tx, cid, tpl, q.Bind, int(q.Grade), 0, false); err != nil {
				return 0, 0, 0, err
			}
		}
	}
	bag, err := bumpBag(tx, cid)
	if err != nil {
		return 0, 0, 0, err
	}
	if err = d.commit(tx); err != nil {
		return 0, 0, 0, err
	}
	return coin, rev, bag, nil
}
