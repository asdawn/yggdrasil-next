package gate

import (
	"fmt"
	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// 武器类别依次是剑、弓、杖。职业编号依次是战、法、弓。
func weaponInfo(tpl int) (job, lv int, ok bool) {
	if tpl == nxstore.SpineBow {
		return 3, 40, true
	}
	k, lv := (tpl-1000000)/1000, tpl%1000
	if k >= 21 && k <= 23 && lv >= 1 && lv <= 200 {
		return [...]int{1, 3, 3}[k-21], lv, true
	}
	if k < 1 || k > 6 || lv < 1 || lv > 200 {
		return 0, 0, false
	}
	return [...]int{0, 1, 3, 2, 4, 5, 6}[k], lv, true
}

// Only known gear families can occupy equipment slots. The suffix is the
// required level, including for the single-item wing and crest families.
func canEquip(tpl, job, level, slot int) bool {
	if tpl == 1090002 {
		return job == 90 && slot == 4
	}
	family, lv := tpl/1000, tpl%1000
	if lv < 1 || lv > 200 || lv > level {
		return false
	}
	if required, _, weapon := weaponInfo(tpl); weapon {
		return slot == 1 && required == job
	}
	var target int
	switch {
	case family >= 1011 && family <= 1016:
		// The off-hand follows its matching weapon's original school,
		// even when Noa allows a different school in the main hand.
		required, _, ok := weaponInfo(tpl - 10000)
		return ok && job == required && slot == 2
	case family >= 1031 && family <= 1035, family >= 1051 && family <= 1055:
		target = family%10 + 2
	case family >= 1041 && family <= 1045:
		if job != 1 {
			return false
		}
		target = family%10 + 2
	case family == 1061:
		return slot == 8 || slot == 9
	case family == 1062, tpl == 1075135:
		target = 10
	case family == 1063, family == 1064, tpl == 1065140, family == 1076:
		target = 11
	case family == 1077, family == 1078:
		target = family - 1073
	case tpl == 1071001, tpl == 1072001, tpl == 1073022:
		target = 7
	default:
		return false
	}
	return target == slot
}

func equippedBonus(a *actor, holds []nxstore.Holding) int {
	for _, h := range holds {
		if h.Container != nxstore.BoxEquip || h.Slot != 1 {
			continue
		}
		if h.Tpl == 1090001 && a.job == 90 && h.Dur > 0 {
			return gearBoost(h)
		}
		job, lv, ok := weaponInfo(h.Tpl)
		if !ok || job != a.equipJob(h.Tpl) || lv > a.level || h.MaxDur > 0 && h.Dur <= 0 {
			return 0
		}
		bonus := 3 * (lv - 1)
		// A legacy spine bow can have grade zero. Binding or etching it
		// cannot turn a field drop into a starter weapon.
		if h.Bind == 0 || h.Grade > 0 || h.Tpl == nxstore.SpineBow {
			bonus += 3
		}
		return bonus + gearBoost(h)
	}
	return 0
}

func fieldGear(a *actor, level int, items []night.Grant) []night.Grant {
	return fieldWeapon(a.job, a.level, int(a.hunt.Beasts), level, items)
}

func weaponMilestone(job, kills int) bool {
	return job >= 1 && job <= 5 && (kills == 1 || kills > 0 && kills%10 == 0)
}

func fieldWeapon(job, wearer, kills, level int, items []night.Grant) []night.Grant {
	if job < 1 || job > 5 {
		return items
	}
	k := [...]int{0, 1, 3, 2, 4, 5, 6}[job]
	// Rotate only guaranteed later replacements, without adding drops.
	if kills >= 20 && kills%10 == 0 {
		switch job {
		case 1:
			if kills%20 == 0 {
				k = 21
			}
		case 3:
			k = [...]int{22, 23, 2}[(kills/10-2)%3]
		}
	}
	tpl := night.Gear(k, max(1, min(level, wearer+1, 200)))
	for i, it := range items {
		if _, _, ok := weaponInfo(it.Tpl); ok {
			items[i].Tpl = tpl
			return items
		}
	}
	// 首杀和每十杀至少一件本职武器。已掷出的品质保留，药品独立结算。
	if weaponMilestone(job, kills) {
		items = append(items, night.Grant{Tpl: tpl})
	}
	return items
}

// Finish the starter set by kill 13. Give replacements every ten kills
// through 50, then every 40. The first piece fits immediately.
func armourDrop(a *actor, level int) (night.Grant, bool) {
	kills := int(a.hunt.Beasts)
	if a.job < 1 || a.job > 5 || kills < 1 {
		return night.Grant{}, false
	}
	piece := (kills - 1) / 3
	if kills > 13 {
		// After the introductory sets, avoid filling the pack with
		// duplicate, non-vendable pieces on every tenth kill.
		if kills > 50 {
			if kills%40 != 0 {
				return night.Grant{}, false
			}
			piece = (kills/40 + 2) % 5
		} else if kills%10 != 0 {
			return night.Grant{}, false
		} else {
			piece = (kills/10 - 2) % 5
		}
	} else if (kills-1)%3 != 0 {
		return night.Grant{}, false
	}
	// Chest, gloves, legs, boots, helmet. Use the existing item catalogue.
	base := [...]int{0, 41, 31, 51, 31, 51, 31}[a.job]
	return night.Grant{Tpl: night.Gear(base+(piece+1)%5, max(1, min(level, a.level, 200)))}, true
}

func (a *actor) recordBeast() {
	a.hunt.Beast()
	if a.hunt.Beasts%2 == 0 && a.hunt.Fangs < 5 {
		a.hunt.Fang()
	}
}

func bookMask(a *actor) byte {
	var m byte = 1
	if a.hunt.Book2 {
		m |= 2
	}
	if a.hunt.Book3 {
		m |= 4
	}
	if a.hunt.Book4 {
		m |= 8
	}
	return m | byte(a.advances&48)
}
func (a *actor) knows(id int) bool {
	if a.job != 90 {
		if id%100 == 5 && a.advances&16 == 0 {
			return false
		}
		if id%100 == 6 && a.advances&48 != 48 {
			return false
		}
	}
	return night.SkillKnown(a.job, a.level, a.hunt.Book2, a.hunt.Book3, a.hunt.Book4, id)
}

func learnedMask(a *actor) byte {
	var m byte
	for i := 1; i <= 6; i++ {
		id := a.job*100 + i
		if row, ok := night.SkillOf(id); ok && row.Coeff > 0 && a.knows(id) {
			m |= 1 << (i - 1)
		}
	}
	return m
}

// Compare only complete snapshots on this character's current connection.
// The first snapshot on login or reselect supplies the baseline.
type skillReport struct {
	level          int
	books, learned byte
}

func (n *nxConn) notifySkills() {
	if n.offered&contract.BitFieldUI == 0 {
		return
	}
	a := n.act
	prev := a.reportedSkills
	books := bookMask(a)
	if prev.level == a.level && prev.books == books {
		return
	}
	learned := learnedMask(a)
	a.reportedSkills = skillReport{level: a.level, books: books, learned: learned}
	if prev.level == 0 {
		return
	}
	gained := learned &^ prev.learned
	// The client already announces books 2–4 on receipt. Heroes unlock
	// skills by level alone, in a different order from ordinary jobs.
	if a.job != 90 {
		gained &^= (books &^ prev.books) & 14
	}
	if gained == 0 {
		return
	}
	var slots []string
	for i := 2; i <= 6; i++ {
		if gained&(1<<(i-1)) != 0 {
			slots = append(slots, fmt.Sprint(i))
		}
	}
	if len(slots) > 0 {
		msg := fmt.Sprintf("第%s招已解锁。点击技能格可绑定右键。", strings.Join(slots, "、"))
		n.write(wire.MsgText, textBody(a.scene, 0, "技能", msg))
	}
}

func (n *nxConn) groundCoins() bool {
	const required = contract.BitLoot | contract.BitFieldUI | contract.BitItems
	return n.offered&required == required
}

// Coins are already split per player. They never enter the shared loot pool.
func (it *groundItem) available(cid, pid, now int64) bool {
	pri, _ := it.priority(cid, pid, now)
	return pri != 4
}

const groundPageRows = 12

// Cache only the values sent to the client. Distance and binding affect
// page selection but do not appear on the wire. No claims are retained.
type groundRow struct {
	ID, Rev, Coin int64
	Tpl, X, Y     int
	Grade, Plus   int
	priority      byte
}

type groundList struct {
	scene uint32
	key   string
	count int
	rows  [groundPageRows]groundRow
}

type groundChoice struct {
	groundRow
	distance, bind int
}

// The first twelve fit locally. Even the largest rooms need just one
// bounded, pointer-free buffer to select a page.
type groundOverflow [256]groundChoice

var groundBuffers = sync.Pool{New: func() any { return new(groundOverflow) }}

// Sort an owned copy nearest first. Only when the pickup radius itself
// overflows, reserve the nearest row of each kind.
// This keeps stacks of coins from obscuring loot without combining IDs.
func groundPage(visible []groundChoice, near int) []groundChoice {
	// For a short page shift only the rows displaced by a closer drop.
	if len(visible) <= groundPageRows {
		for i := 1; i < len(visible); i++ {
			j := i
			for j > 0 && visible[j-1].distance > visible[i].distance {
				j--
			}
			if j != i {
				row := visible[i]
				copy(visible[j+1:i+1], visible[j:i])
				visible[j] = row
			}
		}
		return visible
	}
	return rankedGroundPage(visible, near > groundPageRows)
}

func rankedGroundPage(visible []groundChoice, crowded bool) []groundChoice {
	// Distance is a Chebyshev radius in [0,10]. When the pickup radius
	// overflows, only ranks within reach can make the page. Break their ties
	// by owner, party and public windows. Keep original order per rank.
	rank := func(row *groundChoice) int {
		if !crowded {
			return row.distance
		}
		if row.distance > pickReach {
			return -1
		}
		return row.distance*4 + int(row.priority)
	}
	var offsets [max(groundViewReach+1, (pickReach+1)*4)]int
	for i := range visible {
		if r := rank(&visible[i]); r >= 0 {
			offsets[r]++
		}
	}
	size := 0
	for i, n := range offsets {
		offsets[i] = size
		size += n
	}
	// Sort indices, then copy only the selected rows. Keep the common
	// case on the stack, bounded by the existing overflow buffer.
	var local [len(groundOverflow{})]int
	order := local[:]
	if size > len(order) {
		order = make([]int, size)
	}
	order = order[:size]
	for i := range visible {
		if r := rank(&visible[i]); r >= 0 {
			order[offsets[r]] = i
			offsets[r]++
		}
	}
	if crowded {
		order = reserveGroundKinds(visible, order)
	}
	var page [groundPageRows]groundChoice
	for i, j := range order[:groundPageRows] {
		page[i] = visible[j]
	}
	copy(visible, page[:])
	return visible[:groundPageRows]
}

// Reuse the ordered indices for the selected page. Keep the first row
// of each kind and use any spare places for the nearest duplicates.
func reserveGroundKinds(visible []groundChoice, order []int) []int {
	var kinds [groundPageRows][4]int
	var first [groundPageRows]int
	n := 0
	for i, j := range order {
		it := &visible[j]
		k := [4]int{it.Tpl, it.Grade, it.Plus, it.bind}
		if !slices.Contains(kinds[:n], k) {
			kinds[n], first[n] = k, i
			n++
			if n == groundPageRows {
				break
			}
		}
	}
	spare, reserved := groundPageRows-n, first[:n]
	page := order[:0]
	for i, j := range order {
		if len(reserved) > 0 && reserved[0] == i {
			reserved = reserved[1:]
		} else if spare > 0 {
			spare--
		} else {
			continue
		}
		page = append(page, j)
		if len(page) == groundPageRows {
			break
		}
	}
	return page
}

// 仅向协商过此功能的客户端发送完整替换列表。拾取时仍由 takeGround 重新验权。
func (n *nxConn) sendGroundLocked() {
	n.refreshGroundLocked(false)
}

func (n *nxConn) refreshGroundLocked(replay bool) {
	a := n.act
	if a.climb != nil && a.lastGround == nil {
		return
	}
	pid, now := n.s.parties.partyOf(a.cid), int64(n.s.cap.Tick())
	n.s.groundMu.Lock()
	if len(n.s.ground) == 0 && a.lastGround == nil {
		n.s.groundMu.Unlock()
		return
	}
	var local [groundPageRows]groundChoice
	var overflow *groundOverflow
	visible := local[:0]
	near := 0
	coins := n.groundCoins()
	reach := groundViewReach
	items := n.s.ground
	if a.climb != nil {
		items = nil
	}
	for i := range items {
		it := &items[i]
		if it.MapKey != a.mapKey || now >= it.Until || it.Coin > 0 && !coins {
			continue
		}
		d := cheb(a.x, a.y, it.X, it.Y)
		if d > reach {
			continue
		}
		p, _ := it.priority(a.cid, pid, now)
		if p == 4 {
			continue
		}
		row := groundRow{
			ID: it.ID, Rev: it.Rev, Coin: it.Coin, Tpl: it.Tpl, X: it.X, Y: it.Y,
			Grade: it.Grade, Plus: it.Plus, priority: p,
		}
		if len(visible) == cap(visible) {
			if overflow == nil {
				overflow = groundBuffers.Get().(*groundOverflow)
				visible = append(overflow[:0], visible...)
			} else {
				// While uncrowded we retain every row in reach. Once
				// crowded, adding rows cannot promote a discarded row
				// or increase the number of spare duplicate slots.
				// Carry the best page forward, keeping the total near count.
				visible = groundPage(visible, near)
			}
		}
		visible = append(visible, groundChoice{row, d, it.Bind})
		if d <= pickReach {
			near++
			if near == groundPageRows+1 {
				reach = pickReach
			}
		}
	}
	n.s.groundMu.Unlock()
	if len(visible) == 0 && a.lastGround == nil {
		return
	}
	visible = groundPage(visible, near)
	page := groundList{scene: a.scene, key: a.wireMap(), count: len(visible)}
	for i, it := range visible {
		page.rows[i] = it.groundRow
	}
	if overflow != nil {
		groundBuffers.Put(overflow)
	}
	if !replay && a.lastGround != nil && *a.lastGround == page {
		return
	}
	body, err := page.encode()
	if err != nil {
		return
	}
	if page.count == 0 {
		a.lastGround = nil
	} else {
		if a.lastGround == nil {
			a.lastGround = new(groundList)
		}
		*a.lastGround = page
	}
	n.write(wire.MsgGroundList, body)
}

func (page *groundList) encode() ([]byte, error) {
	visible := page.rows[:page.count]
	var b wire.Builder
	b.U32(1, page.scene)
	_ = b.Str(2, page.key)
	b.U8(3, byte(len(visible)))
	var buf [128]byte // At most six signed decimal int64s and five commas.
	for i, it := range visible {
		row := strconv.AppendInt(buf[:0], it.ID, 10)
		for _, v := range [...]int64{it.Rev, int64(it.Tpl), int64(it.X), int64(it.Y)} {
			row = strconv.AppendInt(append(row, ','), v, 10)
		}
		if it.Coin > 0 {
			row = strconv.AppendInt(append(row, ','), it.Coin, 10)
		}
		_ = b.Str(byte(4+i), string(row))
	}
	// Keep the existing position/coin CSV intact for older clients.
	// A protection change alone must invalidate the cached list.
	for i, it := range visible {
		b.U8(byte(16+i), it.priority)
	}
	for i, it := range visible {
		if it.Grade > 0 {
			b.U8(byte(32+i), byte(it.Grade))
		}
	}
	for i, it := range visible {
		if it.Plus > 0 {
			b.U8(byte(48+i), byte(it.Plus))
		}
	}
	return b.Bytes()
}
