package m0

import (
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/satchel"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func satchelCreate(body []byte, layout byte) []byte {
	var b wire.Builder
	b.U8(10, layout)
	extra, _ := b.Bytes()
	return append(body[:len(body):len(body)], extra...)
}

func satchelMove(scene uint32, char, bag int64, verb byte, from int64, slot uint32, to int64, target uint32, iid, rev int64, qty uint32) []byte {
	return satchelMoveTarget(scene, char, bag, verb, from, slot, to, target, iid, rev, qty, 0, 0)
}

func satchelMoveTarget(scene uint32, char, bag int64, verb byte, from int64, slot uint32, to int64, target uint32, iid, rev int64, qty uint32, other, otherRev int64) []byte {
	var b wire.Builder
	b.U32(1, scene)
	_ = b.Str(2, "bag")
	b.Q(3, char)
	b.Q(5, bag)
	b.U8(7, verb)
	b.Q(8, iid)
	b.Q(10, rev)
	b.U32(12, qty)
	b.Q(13, from)
	b.U32(15, slot)
	b.Q(16, other)
	b.U8(18, 0)
	b.Q(19, to)
	b.U32(21, target)
	b.Q(22, otherRev)
	body, _ := b.Bytes()
	return body
}

func TestSatchelHandshakeMovesAndTakeover(t *testing.T) {
	db, dir := openDB(t)
	srv := listen(t, mustPack(t), dir)
	defer srv.Close()
	open := func(caps uint32, msg uint16) net.Conn {
		t.Helper()
		c := dial(t, srv.Addr())
		t.Cleanup(func() { c.Close() })
		helloOffer(t, c, caps)
		if writeRead(t, c, msg, authBody("satchel", "secret")).ID != wire.MsgAuthOK {
			t.Fatal("auth")
		}
		return c
	}
	c := open(contract.SupportedCaps, wire.MsgReg)
	readFrame(t, c)
	base := createBody("aabbccddeeff11223344556677889900", "行囊甲", 1, 1, 1, 1)
	body := satchelCreate(base, 1)
	bad := append(append([]byte{}, base...), u16Body(10, 1)...)
	for _, invalid := range [][]byte{bad, satchelCreate(base, 2)} {
		writeFrame(t, c, wire.MsgCreate, 1, invalid)
		waitCode(t, c, contract.CodeFormat)
	}
	rec := writeRead(t, c, wire.MsgCreate, body)
	if rec.ID != wire.MsgReceipt {
		t.Fatal("create", rec.ID)
	}
	cid := fieldQ(t, rec.Body, 6)
	if r := writeRead(t, c, wire.MsgCreate, body); r.ID != wire.MsgReceipt || fieldQ(t, r.Body, 6) != cid {
		t.Fatal("retry")
	}
	writeFrame(t, c, wire.MsgCreate, 1, base)
	waitCode(t, c, contract.CodeDiffOp)
	pres := writeRead(t, c, wire.MsgSelect, selectBody(cid, 0, false))
	scene := fieldU32(t, pres.Body, 5)
	var char, bag, iid, rev, shieldID, shieldRev int64
	snapshot := func(conn net.Conn, box int64, at uint32, offBox int64, offAt uint32) {
		t.Helper()
		self := waitID(t, conn, wire.MsgSelf)
		if fieldU8(t, self.Body, 64) != 1 {
			t.Fatal("layout")
		}
		char, bag = fieldQ(t, self.Body, 9), fieldQ(t, self.Body, 25)
		cell := waitID(t, conn, wire.MsgCell)
		if fieldQ(t, cell.Body, 7) != box || fieldU32(t, cell.Body, 9) != at || fieldU32(t, cell.Body, 15) != 1001001 {
			t.Fatal("main hand location", fieldQ(t, cell.Body, 7), fieldU32(t, cell.Body, 9))
		}
		if iid != 0 && iid != fieldQ(t, cell.Body, 11) {
			t.Fatal("identity")
		}
		iid, rev = fieldQ(t, cell.Body, 11), fieldQ(t, cell.Body, 13)
		shield := waitID(t, conn, wire.MsgCell)
		if fieldU32(t, shield.Body, 15) != 1011001 || fieldQ(t, shield.Body, 7) != offBox || fieldU32(t, shield.Body, 9) != offAt {
			t.Fatal("off hand location", fieldQ(t, shield.Body, 7), fieldU32(t, shield.Body, 9))
		}
		if shieldID != 0 && shieldID != fieldQ(t, shield.Body, 11) {
			t.Fatal("shield identity")
		}
		shieldID, shieldRev = fieldQ(t, shield.Body, 11), fieldQ(t, shield.Body, 13)
		waitID(t, conn, wire.MsgEnd)
	}
	const bagBox, equip = nxstore.BoxBag, nxstore.BoxEquip
	snapshot(c, equip, 1, equip, 2)
	for _, caps := range []uint32{contract.SupportedCaps &^ contract.BitItems, contract.SupportedCaps &^ contract.BitSatchel} {
		old := open(caps, wire.MsgLogin)
		person := waitID(t, old, wire.MsgPerson)
		if _, present := fieldMap(t, person.Body)[24]; present {
			t.Fatal("legacy roster")
		}
		writeFrame(t, old, wire.MsgCreate, 1, body)
		waitCode(t, old, contract.CodeCaps)
		writeFrame(t, old, wire.MsgSelect, 1, selectBody(cid, 0, true))
		waitCode(t, old, contract.CodeCaps)
	}
	move := func(verb byte, from int64, slot uint32, to int64, target uint32) []byte {
		return satchelMove(scene, char, bag, verb, from, slot, to, target, iid, rev, 1)
	}
	tidy := func(qty uint32) []byte { return satchelMove(scene, char, bag, 18, bagBox, 0, bagBox, 0, 0, 0, qty) }
	start, initialShield := bag, shieldRev
	writeFrame(t, c, wire.MsgItem, 1, move(3, equip, 1, bagBox, ^uint32(0)))
	snapshot(c, bagBox, 0, bagBox, 1)
	if bag != start+1 || shieldRev != initialShield+1 {
		t.Fatal("paired unequip", bag, shieldRev)
	}
	writeFrame(t, c, wire.MsgItem, 1, satchelMove(scene, char, bag, 2, bagBox, 1, equip, 2, shieldID, shieldRev, 1))
	waitCode(t, c, contract.CodeUnmet)
	for _, bad := range [][]byte{
		satchelMove(scene, char-1, bag, 1, bagBox, 0, bagBox, 6, iid, rev, 1),
		satchelMove(scene, char, bag-1, 1, bagBox, 0, bagBox, 6, iid, rev, 1),
		satchelMove(scene, char, bag, 1, bagBox, 0, bagBox, 6, iid, rev-1, 1),
	} {
		writeFrame(t, c, wire.MsgItem, 1, bad)
		waitCode(t, c, contract.CodeRevision)
	}
	writeFrame(t, c, wire.MsgItem, 1, tidy(1))
	waitCode(t, c, contract.CodeFormat)
	for _, pair := range [][2]uint32{{0, 6}, {6, 0}, {0, 6}} {
		writeFrame(t, c, wire.MsgItem, 1, move(1, bagBox, pair[0], bagBox, pair[1]))
		snapshot(c, bagBox, pair[1], bagBox, 1)
	}
	// The 2x3 shield sorts ahead of the 1x3 sword.
	writeFrame(t, c, wire.MsgItem, 1, tidy(0))
	snapshot(c, bagBox, 2, bagBox, 0)
	writeFrame(t, c, wire.MsgItem, 1, tidy(0))
	snapshot(c, bagBox, 2, bagBox, 0)
	if bag != start+5 || shieldRev != initialShield+2 {
		t.Fatal("no-op tidy bumped revision", bag, start)
	}
	again := open(contract.RequiredCaps|contract.BitCombat|contract.BitSatchel|contract.BitItems, wire.MsgLogin)
	person := waitID(t, again, wire.MsgPerson)
	if fieldU8(t, person.Body, 24) != 1 || fieldQ(t, person.Body, 7) != cid {
		t.Fatal("roster layout")
	}
	pres = writeRead(t, again, wire.MsgSelect, selectBody(cid, 0, true))
	scene = fieldU32(t, pres.Body, 5)
	snapshot(again, bagBox, 2, bagBox, 0)
	writeFrame(t, again, wire.MsgItem, 1, move(2, bagBox, 2, equip, 1))
	snapshot(again, equip, 1, bagBox, 0)
	writeFrame(t, again, wire.MsgItem, 1, satchelMove(scene, char, bag, 2, bagBox, 0, equip, 2, shieldID, shieldRev, 1))
	snapshot(again, equip, 1, equip, 2)
	p, err := db.Person(cid)
	if err != nil || !p.Satchel || bag != start+7 || shieldRev != initialShield+3 {
		t.Fatal(p, bag, start, err)
	}
	t.Logf("new role bag %d to %d, auto unequip, anchor zero, tidy, resume, equip", start, bag)
}

func TestSatchelSwapOverWire(t *testing.T) {
	_, dir := openDB(t)
	srv := listen(t, mustPack(t), dir)
	defer srv.Close()
	c := dial(t, srv.Addr())
	defer c.Close()
	helloOffer(t, c, contract.SupportedCaps)
	if writeRead(t, c, wire.MsgReg, authBody("swap40", "secret")).ID != wire.MsgAuthOK {
		t.Fatal("register")
	}
	readFrame(t, c)
	rec := writeRead(t, c, wire.MsgCreate, satchelCreate(createBody("aabbccddeeff112233445566778899cc", "行囊丁", 1, 1, 1, 1), 1))
	cid := fieldQ(t, rec.Body, 6)
	pres := writeRead(t, c, wire.MsgSelect, selectBody(cid, 0, false))
	scene := fieldU32(t, pres.Body, 5)
	var char, bag int64
	type item struct {
		box, iid, rev int64
		at            uint32
	}
	var sword, shield item
	read := func() {
		t.Helper()
		self := waitID(t, c, wire.MsgSelf)
		char, bag = fieldQ(t, self.Body, 9), fieldQ(t, self.Body, 25)
		seen := map[uint32]bool{}
		for range 2 {
			f := waitID(t, c, wire.MsgCell)
			h := item{fieldQ(t, f.Body, 7), fieldQ(t, f.Body, 11), fieldQ(t, f.Body, 13), fieldU32(t, f.Body, 9)}
			tpl := fieldU32(t, f.Body, 15)
			if seen[tpl] {
				t.Fatal("duplicate", tpl)
			}
			seen[tpl] = true
			switch tpl {
			case 1001001:
				sword = h
			case 1011001:
				shield = h
			default:
				t.Fatal("unknown gear", tpl)
			}
		}
		waitID(t, c, wire.MsgEnd)
	}
	read()
	send := func(verb byte, h item, at uint32, other item) {
		t.Helper()
		writeFrame(t, c, wire.MsgItem, 1, satchelMoveTarget(scene, char, bag, verb, h.box, h.at, nxstore.BoxBag, at, h.iid, h.rev, 1, other.iid, other.rev))
	}
	startSword, startShield, startBag := sword, shield, bag
	send(3, sword, 0, item{})
	read()
	if sword.box != nxstore.BoxBag || sword.at != 0 || sword.iid != startSword.iid || sword.rev != startSword.rev+1 ||
		shield.box != nxstore.BoxBag || shield.at != 1 || shield.iid != startShield.iid || shield.rev != startShield.rev+1 || bag != startBag+1 {
		t.Fatal("paired unequip", sword, shield, bag)
	}
	send(3, startShield, 1, item{})
	waitCode(t, c, contract.CodeRevision)
	// The shield at 0 would overlap the sword at 1. At 3 they fit.
	send(1, sword, 1, shield)
	waitCode(t, c, contract.CodeSpace)
	send(1, shield, 3, item{})
	read()
	oldSword, oldShield, oldBag := sword, shield, bag
	stale := shield
	stale.rev--
	send(1, sword, 3, stale)
	waitCode(t, c, contract.CodeRevision)
	send(1, sword, 4, shield)
	waitCode(t, c, contract.CodeRevision)
	send(1, sword, 3, item{})
	waitCode(t, c, contract.CodeSpace)
	send(1, sword, 3, shield)
	read()
	oldSword.at, oldShield.at = 3, 0
	oldSword.rev++
	oldShield.rev++
	if sword != oldSword || shield != oldShield || bag != oldBag+1 {
		t.Fatal("swap snapshot", sword, shield, bag)
	}
}

func TestSatchelTidyClaimOverWire(t *testing.T) {
	t.Run("chest", func(t *testing.T) {
		checkSatchelClaim(t, []int{1002001, 1002001, 1022006, 1053001, 2100011, 2000001, 2000008, 2000031, 2100001, 2000032}, 1052006, 6)
	})
	t.Run("greatsword", func(t *testing.T) {
		checkSatchelClaim(t, []int{1011108, 1001110, 1043101, 1043102, 1043103, 1043104}, 1021110, 0)
	})
}

func checkSatchelClaim(t *testing.T, items []int, claim int, anchor uint32) {
	db, dir := openDB(t)
	srv := listen(t, mustPack(t), dir)
	defer srv.Close()
	c := dial(t, srv.Addr())
	defer c.Close()
	helloOffer(t, c, contract.SupportedCaps)
	if writeRead(t, c, wire.MsgReg, authBody("take40", "secret")).ID != wire.MsgAuthOK {
		t.Fatal("register")
	}
	readFrame(t, c)
	rec := writeRead(t, c, wire.MsgCreate, satchelCreate(createBody("12341234123412341234123412341234", "行囊戊", 1, 1, 1, 1), 1))
	cid := fieldQ(t, rec.Body, 6)
	for _, tpl := range items {
		if _, stored, err := db.PickDrop(cid, nxstore.FieldDrop{Tpl: tpl}); err != nil || stored {
			t.Fatal("bag", tpl, err)
		}
	}
	for _, tpl := range []int{claim, claim + 1} {
		if _, stored, err := db.PickDrop(cid, nxstore.FieldDrop{Tpl: tpl, Grade: 4, Plus: 2}); err != nil || !stored {
			t.Fatal("locker", tpl, err)
		}
	}
	pres := writeRead(t, c, wire.MsgSelect, selectBody(cid, 0, false))
	scene := fieldU32(t, pres.Body, 5)
	self := waitID(t, c, wire.MsgSelf)
	char, bag := fieldQ(t, self.Body, 9), fieldQ(t, self.Body, 25)
	if fieldU32(t, self.Body, 60) != 2 {
		t.Fatal("locker counter")
	}
	var slot uint32
	var iid, rev int64
	for f := readFrame(t, c); f.ID != wire.MsgEnd; f = readFrame(t, c) {
		if f.ID == wire.MsgCell && fieldQ(t, f.Body, 7) == nxstore.BoxLocker && fieldU32(t, f.Body, 15) == uint32(claim) {
			slot, iid, rev = fieldU32(t, f.Body, 9), fieldQ(t, f.Body, 11), fieldQ(t, f.Body, 13)
		}
	}
	if iid == 0 {
		t.Fatal("missing item")
	}
	send := func(verb byte, qty uint32, itemRev int64) {
		t.Helper()
		writeFrame(t, c, wire.MsgItem, 1, satchelMove(scene, char, bag, verb, nxstore.BoxLocker, slot, nxstore.BoxBag, 0, iid, itemRev, qty))
	}
	send(10, 1, rev)
	waitCode(t, c, contract.CodeSpace)
	hint := waitID(t, c, wire.MsgText)
	size := "2×3"
	if claim == 1021110 {
		size = "2×4"
	}
	if fieldU32(t, hint.Body, 1) != scene || fieldQ(t, hint.Body, 3) != 0 || fieldStr(t, hint.Body, 5) != "暂存" ||
		fieldStr(t, hint.Body, 6) != "这件占"+size+"。选中后点「整理并领取」能放下，会重排行囊。" {
		t.Fatal("wrong combined claim hint", fieldStr(t, hint.Body, 6))
	}
	send(19, 0, rev)
	waitCode(t, c, contract.CodeFormat)
	send(19, 1, rev+1)
	waitCode(t, c, contract.CodeRevision)
	send(19, 1, rev)
	self = waitID(t, c, wire.MsgSelf)
	if fieldQ(t, self.Body, 25) != bag+1 || fieldU32(t, self.Body, 60) != 1 {
		t.Fatal("expected one claim and one revision")
	}
	var placed, pending bool
	for f := readFrame(t, c); f.ID != wire.MsgEnd; f = readFrame(t, c) {
		if f.ID != wire.MsgCell {
			continue
		}
		switch fieldU32(t, f.Body, 15) {
		case uint32(claim):
			placed = fieldQ(t, f.Body, 7) == nxstore.BoxBag && fieldU32(t, f.Body, 9) == anchor && fieldQ(t, f.Body, 11) == iid && fieldQ(t, f.Body, 13) == rev+1 && fieldU8(t, f.Body, 18) == 2 && fieldU8(t, f.Body, 23) == 4
		case uint32(claim + 1):
			pending = fieldQ(t, f.Body, 7) == nxstore.BoxLocker
		}
	}
	if !placed || !pending {
		t.Fatal("selected item only", placed, pending)
	}
	send(19, 1, rev)
	waitCode(t, c, contract.CodeRevision)
	writeFrame(t, c, wire.MsgItem, 1, satchelMove(scene, char, bag+1, 18, nxstore.BoxBag, 0, nxstore.BoxBag, 0, 0, 0, 0))
	for f := readFrame(t, c); ; f = readFrame(t, c) {
		if f.ID == wire.MsgReject {
			t.Fatal("tidy after claim", fieldU16(t, f.Body, 3))
		}
		if f.ID == wire.MsgSelf {
			if fieldQ(t, f.Body, 25) != bag+1 || fieldU32(t, f.Body, 60) != 1 {
				t.Fatal("tidy changed bag revision or claimed the next item")
			}
			break
		}
	}
}

func TestSatchelFieldPickupAndLocker(t *testing.T) {
	db, dir := openDB(t)
	pack := mustPack(t)
	srv := listen(t, pack, dir)
	defer srv.Close()
	c := dial(t, srv.Addr())
	defer c.Close()
	helloOffer(t, c, contract.SupportedCaps)
	if writeRead(t, c, wire.MsgReg, authBody("hunter40", "secret")).ID != wire.MsgAuthOK {
		t.Fatal("register")
	}
	readFrame(t, c)
	rec := writeRead(t, c, wire.MsgCreate, satchelCreate(createBody("12345678123456781234567812345678", "行囊丙", 1, 1, 1, 1), 1))
	cid := fieldQ(t, rec.Body, 6)
	if err := db.SavePlace(cid, "grassland", 23, 32, 0, 0); err != nil {
		t.Fatal(err)
	}
	pres := writeRead(t, c, wire.MsgSelect, selectBody(cid, 0, false))
	scene := fieldU32(t, pres.Body, 5)
	waitCell(t, c, 23, 32)
	info := newHunter(t, c, db, cid, scene, 23, 32).hunt()
	// Fill the rest with separate unbound potions, so an actual field drop
	// cannot merge into them even when its template is the same.
	for range 41 {
		if _, err := db.GiveBound(cid, 2100001, 0); err == nxstore.ErrSpace {
			break
		} else if err != nil {
			t.Fatal(err)
		}
	}
	rows, err := db.Holdings(cid)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, h := range rows {
		if h.Container == nxstore.BoxBag {
			count++
		}
	}
	if count != 40 {
		t.Fatalf("satchel filled at %d", count)
	}
	// Tower charts may extend the queue beyond its 48 visible entries.
	// Make room for this exact ground drop by claiming three rings.
	for i := range 50 {
		drop := nxstore.FieldDrop{Tpl: 1061001, Grade: 1}
		if i >= 48 {
			drop = nxstore.FieldDrop{Tpl: nxstore.FieldChart, Bind: nxstore.BindStarter, TowerReward: true,
				Site: nxstore.DigSite{Map: "elfwood", X: 87, Y: 51}}
		}
		if _, stored, err := db.PickDrop(cid, drop); err != nil || !stored {
			t.Fatal("fill locker", i, stored, err)
		}
	}
	table, err := satchel.NewCatalog(pack.Items)
	if err != nil {
		t.Fatal(err)
	}
	size, ok := table.Size(int(info.tpl))
	if !ok {
		t.Fatal("unknown drop", info.tpl)
	}
	want := fmt.Sprintf("暂存已满。行囊留出%d×%d空位，或先领回3件再拾取。", size.W, size.H)
	for range 2 {
		writeFrame(t, c, wire.MsgPick, 1, pickBody(scene, info.id, info.rev))
	}
	waitCode(t, c, contract.CodeSpace)
	notices := 0
	for {
		f := readFrame(t, c)
		if f.ID == wire.MsgReject {
			if fieldU16(t, f.Body, 3) != contract.CodeSpace || notices != 1 {
				t.Fatal("repeat pickup", notices)
			}
			break
		}
		if f.ID == wire.MsgText {
			if fieldQ(t, f.Body, 3) != 0 || fieldStr(t, f.Body, 6) != want {
				t.Fatal("wrong hint", fieldStr(t, f.Body, 6))
			}
			notices++
		}
	}
	waiting, total, err := db.LockerItems(cid)
	if err != nil || total != 50 || len(waiting) != 48 {
		t.Fatal("lost item", total, len(waiting), err)
	}
	for _, h := range rows {
		if h.Container == nxstore.BoxBag && h.Slot >= 37 {
			if _, err := db.Consume(cid, h.IID, h.Rev); err != nil {
				t.Fatal(err)
			}
			ring := waiting[h.Slot-37]
			if _, err := db.ClaimLocker(cid, ring.Slot, ring.IID, ring.Rev); err != nil {
				t.Fatal("release locker slot", err)
			}
		}
	}
	t.Log(want)
	writeFrame(t, c, wire.MsgPick, 1, pickBody(scene, info.id, info.rev))
	var slot uint32
	var iid, rev int64
	deadline := time.Now().Add(5 * time.Second)
	for {
		if time.Now().After(deadline) {
			t.Fatal("missing field pickup receipt")
		}
		f := readFrame(t, c)
		if f.ID == wire.MsgCell && fieldQ(t, f.Body, 7) == nxstore.BoxLocker && fieldU32(t, f.Body, 15) == info.tpl {
			slot, iid, rev = fieldU32(t, f.Body, 9), fieldQ(t, f.Body, 11), fieldQ(t, f.Body, 13)
		}
		if f.ID == wire.MsgPicked {
			if fieldQ(t, f.Body, 2) != info.id || fieldU8(t, f.Body, 6) != nxstore.BoxLocker || iid == 0 {
				t.Fatal("locker receipt")
			}
			break
		}
		if f.ID == wire.MsgReject {
			t.Fatal("pickup", fieldU16(t, f.Body, 3))
		}
	}
	writeFrame(t, c, wire.MsgPick, 1, pickBody(scene, info.id, info.rev))
	waitCode(t, c, contract.CodeMissing)
	claim := versionedItemBody(scene, 10, nxstore.BoxLocker, slot, 0, 0, iid, rev)
	writeFrame(t, c, wire.MsgItem, 1, claim)
	waitCode(t, c, contract.CodeSpace)
	for _, h := range rows {
		if h.Container == nxstore.BoxBag && h.Slot%8 < 2 && h.Slot/8 < 4 {
			if _, err := db.Consume(cid, h.IID, 0); err != nil {
				t.Fatal(err)
			}
		}
	}
	writeFrame(t, c, wire.MsgItem, 1, claim)
	deadline = time.Now().Add(5 * time.Second)
	for {
		if time.Now().After(deadline) {
			t.Fatal("missing claimed item")
		}
		f := readFrame(t, c)
		if f.ID == wire.MsgCell && fieldQ(t, f.Body, 7) == nxstore.BoxBag && fieldQ(t, f.Body, 11) == iid {
			if fieldU32(t, f.Body, 9) != 0 || fieldU32(t, f.Body, 15) != info.tpl {
				t.Fatal("claim location")
			}
			break
		}
		if f.ID == wire.MsgReject {
			t.Fatal("claim", fieldU16(t, f.Body, 3))
		}
	}
	writeFrame(t, c, wire.MsgItem, 1, claim)
	waitCode(t, c, contract.CodeMissing)
	t.Logf("field tpl %d with 40/40 cells filled, locker %d then anchor 0", info.tpl, slot)
}

// A skill book is 1x2 on an actual satchel. Two neighbouring cells on the
// same row are not enough. Turn that gap upright with one normal bag move.
func TestSatchelBookRetryOverWire(t *testing.T) {
	db, dir := openDB(t)
	srv := listen(t, mustPack(t), dir)
	defer srv.Close()
	c := dial(t, srv.Addr())
	defer c.Close()
	helloOffer(t, c, contract.SupportedCaps)
	if writeRead(t, c, wire.MsgReg, authBody("book40", "secret")).ID != wire.MsgAuthOK {
		t.Fatal("register")
	}
	readFrame(t, c)
	rec := writeRead(t, c, wire.MsgCreate, satchelCreate(createBody("12341234123412341234123412340202", "行囊己", 1, 1, 1, 1), 1))
	cid := fieldQ(t, rec.Body, 6)
	if err := db.SaveTrail(cid, 10, 5, 0); err != nil {
		t.Fatal(err)
	}
	if err := db.SavePlace(cid, "royalia", 46, 33, 0, 0); err != nil {
		t.Fatal(err)
	}
	for i := range 88 {
		drop := nxstore.FieldDrop{Tpl: 1061001, Grade: 1}
		if i < 2 {
			drop = nxstore.FieldDrop{Tpl: 2100001 + 10*i, Bind: nxstore.BindStarter}
		}
		if _, stored, err := db.PickDrop(cid, drop); err != nil || stored != (i >= 40) {
			t.Fatal("fill", i, stored, err)
		}
	}
	rows, err := db.Holdings(cid)
	if err != nil {
		t.Fatal(err)
	}
	var ring nxstore.Holding
	for _, h := range rows {
		if h.Container != nxstore.BoxBag {
			continue
		}
		if h.Slot == 8 {
			ring = h
		}
		if h.Slot < 2 {
			if _, err := db.Consume(cid, h.IID, h.Rev); err != nil {
				t.Fatal(err)
			}
		}
	}
	if ring.IID == 0 {
		t.Fatal("missing ring")
	}
	pres := writeRead(t, c, wire.MsgSelect, selectBody(cid, 0, false))
	scene := fieldU32(t, pres.Body, 5)
	self := waitID(t, c, wire.MsgSelf)
	char, bag := fieldQ(t, self.Body, 9), fieldQ(t, self.Body, 25)
	if fieldU32(t, self.Body, 60) != 48 || fieldU8(t, self.Body, 33) != 1 {
		t.Fatal("initial skill or locker")
	}
	waitID(t, c, wire.MsgEnd)
	claim := func() { writeFrame(t, c, wire.MsgQuest, 1, questBody(scene, 1, 2)) }
	claim()
	waitCode(t, c, contract.CodeSpace)
	notice := waitID(t, c, wire.MsgText)
	msg := fieldStr(t, notice.Body, 6)
	if fieldStr(t, notice.Body, 5) != "技能书" || !strings.Contains(msg, "竖向两格") || !strings.Contains(msg, "第二技能书") {
		t.Fatal("bad guidance for 1x2 book", msg)
	}
	if _, _, _, kit, err := db.Trail(cid); err != nil || kit != 0 {
		t.Fatal("consumed claim", err, kit)
	}
	writeFrame(t, c, wire.MsgItem, 1, satchelMove(scene, char, bag, 1, nxstore.BoxBag, 8, nxstore.BoxBag, 1, ring.IID, ring.Rev, 1))
	moved := waitID(t, c, wire.MsgSelf)
	if fieldQ(t, moved.Body, 25) != bag+1 {
		t.Fatal("failed bag move")
	}
	waitID(t, c, wire.MsgEnd)
	claim()
	self = waitID(t, c, wire.MsgSelf)
	if fieldQ(t, self.Body, 25) != bag+2 || fieldU32(t, self.Body, 60) != 48 || fieldU8(t, self.Body, 33) != 3 {
		t.Fatal("book or revision")
	}
	waitID(t, c, wire.MsgEnd)
	claim()
	waitCode(t, c, contract.CodeClaimed)
	rows, err = db.Holdings(cid)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, h := range rows {
		if h.Tpl == 2200012 {
			if h.Container != nxstore.BoxBag || h.Slot != 0 || h.Qty != 1 || h.Bind != nxstore.BindStarter {
				t.Fatal(h)
			}
			count++
		}
	}
	if count != 1 {
		t.Fatal("book count", count)
	}
	t.Logf("locker=48, gap 0+1 -> 0+8, %s", msg)
}

func TestSatchelNewHeroAndLegacy(t *testing.T) {
	_, dir := openDB(t)
	srv := listen(t, mustPack(t), dir)
	defer srv.Close()
	for _, multi := range []bool{false, true} {
		c := dial(t, srv.Addr())
		defer c.Close()
		helloOffer(t, c, contract.SupportedCaps)
		body := satchelCreate(createBody("aabbccddeeff11223344556677889911", "行囊乙", 1, 1, 1, 1), 0)
		user := "plain"
		if multi {
			user = "champion"
			var b wire.Builder
			_ = b.Str(1, "aabbccddeeff11223344556677889922")
			b.Q(2, 0)
			_ = b.Str(4, "")
			b.U8(5, 2)
			b.U8(6, 16)
			b.U32(7, 0)
			b.U8(8, 0)
			b.U32(9, 0)
			b.U8(10, 1)
			body, _ = b.Bytes()
		}
		if writeRead(t, c, wire.MsgReg, authBody(user, "secret")).ID != wire.MsgAuthOK {
			t.Fatal("register")
		}
		readFrame(t, c)
		rec := writeRead(t, c, wire.MsgCreate, body)
		if rec.ID != wire.MsgReceipt {
			t.Fatal("create", rec.ID)
		}
		cid := fieldQ(t, rec.Body, 6)
		pres := writeRead(t, c, wire.MsgSelect, selectBody(cid, 0, false))
		scene := fieldU32(t, pres.Body, 5)
		self := waitID(t, c, wire.MsgSelf)
		char, bag := fieldQ(t, self.Body, 9), fieldQ(t, self.Body, 25)
		if _, ok := fieldMap(t, self.Body)[64]; ok != multi || fieldU16(t, self.Body, 11) != 1 || fieldU8(t, self.Body, 12) != 0 {
			t.Fatal("layout or starting level/rank")
		}
		cell := waitID(t, c, wire.MsgCell)
		if multi {
			if fieldU32(t, cell.Body, 15) != 1090001 {
				t.Fatal("hero")
			}
			writeFrame(t, c, wire.MsgItem, 1, satchelMove(scene, char, bag, 3, nxstore.BoxEquip, 1, nxstore.BoxBag, ^uint32(0), fieldQ(t, cell.Body, 11), fieldQ(t, cell.Body, 13), 1))
			updated := waitID(t, c, wire.MsgSelf)
			if fieldQ(t, updated.Body, 25) != bag+1 {
				t.Fatal("hero bag revision on unequip")
			}
		} else {
			writeFrame(t, c, wire.MsgItem, 1, satchelMove(scene, char, bag, 18, nxstore.BoxBag, 0, nxstore.BoxBag, 0, 0, 0, 0))
			waitCode(t, c, contract.CodeClosed)
			writeFrame(t, c, wire.MsgItem, 1, satchelMove(scene, char, bag, 19, nxstore.BoxLocker, 1, nxstore.BoxBag, 0, 1, 1, 1))
			waitCode(t, c, contract.CodeClosed)
		}
	}
}
