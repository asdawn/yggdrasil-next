package gate

import (
	"strings"
	"testing"

	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func TestCellSnapshotQueue(t *testing.T) {
	a := &actor{scene: 13, cid: 1<<40 + 5, batch: 63}
	n := &nxConn{act: a, out: make(chan []byte, 6)}
	const start = 7
	if next := n.writeCells(a, start, nil, nil); next != start || n.seq != 0 {
		t.Fatal("empty cells consumed sequence or page", next, n.seq)
	}
	rows := []nxstore.Holding{
		{Container: nxstore.BoxEquip, Slot: 1, Tpl: 1001002, Grade: 3, Rune1: 2000033, Rune2: 2000034},
		{Container: nxstore.BoxBag, Slot: 0, Tpl: 2100001, Qty: 43},
		{Container: nxstore.BoxPersonal, Slot: 41, Tpl: 1061001, Grade: 1},
		{Container: nxstore.BoxShared, Slot: 17, Tpl: 2100002, Qty: 9},
		{Container: nxstore.BoxLocker, Slot: 0, Tpl: nxstore.FieldChart, Site: nxstore.DigSite{Map: strings.Repeat("x", 255), X: 572, Y: 32}},
		{Container: nxstore.BoxLocker, Slot: 1, Tpl: 1061001},
	}
	for i := range rows {
		rows[i].IID = 1<<44 + int64(i+1)
	}
	next := n.writeCells(a, start, rows[:4], rows[4:])
	if next != start+len(rows) || len(n.out) != len(rows) {
		t.Fatal("missing pages", next, len(n.out))
	}
	// Only read after every page was enqueued. The oversized chart forces
	// growth before the last plain item reuses the same storage.
	for i, h := range rows {
		frame, _, err := wire.Decode(<-n.out)
		if err != nil || frame.ID != wire.MsgCell || frame.Seq != uint16(i+1) {
			t.Fatal("cell sequence", i, frame, err)
		}
		fields, err := wire.Parse(frame.Body)
		if err != nil {
			t.Fatal(err)
		}
		m := wire.FieldMap(fields)
		page, _ := wire.U16(m[6])
		container, _ := qOf(m, 7)
		iid, _ := qOf(m, 11)
		qty, _ := wire.U32(m[17])
		if int(page) != start+i || int(container) != h.Container || iid != h.IID || int(qty) != max(1, h.Qty) {
			t.Fatal("overwritten page", i, m)
		}
		grade, hasGrade := u8(m[23])
		rune1, hasRune1 := wire.U32(m[24])
		rune2, hasRune2 := wire.U32(m[25])
		if hasGrade != (h.Grade > 0) || int(grade) != h.Grade || hasRune1 != (h.Rune1 != 0) ||
			hasRune2 != hasRune1 || int(rune1) != h.Rune1 || int(rune2) != h.Rune2 {
			t.Fatal("stale gear fields", i, m)
		}
		_, hasSite := m[26]
		site, _ := wire.Str(m[26])
		x, hasX := wire.U16(m[27])
		y, hasY := wire.U16(m[28])
		if hasSite != (h.Tpl == nxstore.FieldChart) || hasX != hasSite || hasY != hasSite ||
			site != h.Site.Map || int(x) != h.Site.X || int(y) != h.Site.Y {
			t.Fatal("stale chart fields", i, m)
		}
	}
}
