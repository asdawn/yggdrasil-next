package m0

import (
	"net"
	"testing"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/wire"
)

func TestTesterWalkAndBoard(t *testing.T) {
	pack := mustPack(t)
	g := pack.Terrain["royalia"]
	if g == nil || g.BlockedAt(48, 28) || g.BlockedAt(48, 29) || g.BlockedAt(46, 33) {
		t.Fatal("出生格、北格或看板旁应可走")
	}
	db, dir := openDB(t)
	srv := listen(t, pack, dir)
	defer srv.Close()
	c := dial(t, srv.Addr())
	defer c.Close()

	helloOffer(t, c, contract.SupportedCaps)
	if writeRead(t, c, wire.MsgReg, authBody("board1", "secret")).ID != wire.MsgAuthOK {
		t.Fatal("注册失败")
	}
	_ = readFrame(t, c)
	rec := writeRead(t, c, wire.MsgCreate, createBody("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "看板甲", 1, 1, 1, 1))
	if rec.ID != wire.MsgReceipt {
		t.Fatalf("create %04x", rec.ID)
	}
	cid := fieldQ(t, rec.Body, 6)
	pres := writeRead(t, c, wire.MsgSelect, selectBody(cid, 0, false))
	if pres.ID != wire.MsgPresence || fieldU8(t, pres.Body, 2) != contract.StateLive {
		t.Fatalf("进场 %04x", pres.ID)
	}
	scene := fieldU32(t, pres.Body, 5)
	if scene == 0 {
		t.Fatal("在场缺少场景号")
	}
	waitCell(t, c, 48, 28)
	waitDuty(t, c, 0)

	var seq uint32 = 1
	writeFrame(t, c, wire.MsgMove, 1, append(moveBody(scene, seq, 48, 29), 8, 1, 1))
	if f := waitID(t, c, wire.MsgScene); fieldU16(t, f.Body, 14) != 29*4+2 || fieldU8(t, f.Body, 23) != 8 {
		t.Fatal("expected an eight-tick walking step")
	}
	seq++
	writeFrame(t, c, wire.MsgMove, 1, moveBody(scene, seq, 0, 0))
	waitCode(t, c, contract.CodeRange)
	seq++
	writeFrame(t, c, wire.MsgMove, 1, moveBody(scene, seq, 46, 34))
	waitCode(t, c, contract.CodeRange)
	seq++
	writeFrame(t, c, wire.MsgMove, 1, moveBody(scene, seq, 46, 33))
	waitCell(t, c, 46, 33)
	seq++
	writeFrame(t, c, wire.MsgInteract, 1, interactBody(scene, seq))
	waitDuty(t, c, 1)
	writeFrame(t, c, wire.MsgQuest, 1, questBody(scene, 1, 2))
	waitCode(t, c, contract.CodeUnmet)
	writeFrame(t, c, wire.MsgQuest, 1, questBody(scene, 2, 1))
	waitCode(t, c, contract.CodeClosed)

	left := writeRead(t, c, wire.MsgLeave, qBody(3, cid))
	if left.ID != wire.MsgPresence || fieldU8(t, left.Body, 2) != contract.StateRoster {
		t.Fatalf("离开 %04x", left.ID)
	}
	p, err := db.Person(cid)
	if err != nil || p.X != 46 || p.Y != 33 || p.Board != 1 || p.MapKey != "royalia" {
		t.Fatalf("落点 %+v %v", p, err)
	}
	pres = writeRead(t, c, wire.MsgSelect, selectBody(cid, 0, false))
	if pres.ID != wire.MsgPresence || fieldU8(t, pres.Body, 2) != contract.StateLive {
		t.Fatal("重进失败")
	}
	waitCell(t, c, 46, 33)
	waitDuty(t, c, 1)
}

func TestTesterSwingAndQuote(t *testing.T) {
	pack := mustPack(t)
	g := pack.Terrain["royalia"]
	if g == nil || g.BlockedAt(48, 28) || g.BlockedAt(57, 28) {
		t.Fatal("出生格或药商旁应可走")
	}
	db, dir := openDB(t)
	srv := listen(t, pack, dir)
	defer srv.Close()
	c := dial(t, srv.Addr())
	defer c.Close()

	helloOffer(t, c, contract.SupportedCaps)
	if writeRead(t, c, wire.MsgReg, authBody("pot1", "secret")).ID != wire.MsgAuthOK {
		t.Fatal("注册失败")
	}
	_ = readFrame(t, c)
	rec := writeRead(t, c, wire.MsgCreate, createBody("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "药甲", 1, 1, 1, 1))
	if rec.ID != wire.MsgReceipt {
		t.Fatalf("create %04x", rec.ID)
	}
	cid := fieldQ(t, rec.Body, 6)
	pres := writeRead(t, c, wire.MsgSelect, selectBody(cid, 0, false))
	if pres.ID != wire.MsgPresence {
		t.Fatal("进场失败")
	}
	scene := fieldU32(t, pres.Body, 5)
	hp, mp := waitSelf(t, c)
	if hp != 240 || mp != 108 {
		t.Fatalf("面板 生命 %d 法力 %d", hp, mp)
	}
	writeFrame(t, c, wire.MsgPrice, 1, priceBody(1, scene, 2100001, 1))
	waitCode(t, c, contract.CodeRange)

	writeFrame(t, c, wire.MsgAction, 1, actionBody(scene, 1))
	hit := waitID(t, c, wire.MsgHit)
	if fieldU16(t, hit.Body, 8) != 1 || fieldQ(t, hit.Body, 9) != 0 || fieldU32(t, hit.Body, 11) != 240 {
		t.Fatal("城里普攻应未中且生命不变")
	}

	writeFrame(t, c, wire.MsgMove, 1, moveBody(scene, 2, 57, 28))
	waitCell(t, c, 57, 28)
	writeFrame(t, c, wire.MsgPrice, 1, priceBody(2, scene, 2100001, 1))
	quote := waitID(t, c, wire.MsgQuote)
	if fieldQ(t, quote.Body, 19) != 100 {
		t.Fatalf("小生命药报价 %d", fieldQ(t, quote.Body, 19))
	}
	writeFrame(t, c, wire.MsgPrice, 1, priceBody(3, scene, 999, 1))
	waitCode(t, c, contract.CodeClosed)
	writeFrame(t, c, wire.MsgConfirm, 1, confirmBody(scene, fieldQ(t, quote.Body, 7), 1, 1))
	waitCode(t, c, contract.CodeBalance)
	coin, err := db.Coin(cid)
	if err != nil || coin != 0 {
		t.Fatalf("AQUA %d %v", coin, err)
	}
}

func actionBody(scene, seq uint32) []byte {
	var b wire.Builder
	b.U32(1, scene)
	b.U32(2, seq)
	b.U32(3, 1)
	b.U8(4, 1)
	b.U8(5, 1)
	b.U8(6, 0)
	b.U32(7, 0)
	b.U8(8, 0)
	b.U32(9, 0)
	b.U16(10, 0)
	b.U16(11, 0)
	out, _ := b.Bytes()
	return out
}

func priceBody(req, scene uint32, tpl int64, qty uint32) []byte {
	var b wire.Builder
	b.U32(1, req)
	b.U32(2, scene)
	b.U8(3, 1)
	b.U32(4, 1)
	b.Q(5, tpl)
	b.Q(7, 0)
	b.U32(9, qty)
	b.U32(10, 0)
	b.Q(11, 0)
	b.Q(13, 0)
	out, _ := b.Bytes()
	return out
}

func confirmBody(scene uint32, quote, quoteRev, walletRev int64) []byte {
	var b wire.Builder
	b.U32(1, scene)
	_ = b.Str(2, "")
	b.Q(3, 1)
	b.Q(5, 1)
	b.Q(7, quote)
	b.Q(9, quoteRev)
	b.Q(11, walletRev)
	out, _ := b.Bytes()
	return out
}

func waitSelf(t *testing.T, c net.Conn) (hp, mp int) {
	t.Helper()
	f := waitID(t, c, wire.MsgSelf)
	return int(fieldU32(t, f.Body, 17)), int(fieldU32(t, f.Body, 19))
}

func waitID(t *testing.T, c net.Conn, id uint16) wire.Frame {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		f := readFrame(t, c)
		if f.ID == id {
			return f
		}
	}
	t.Fatalf("超时，没有 %04x", id)
	return wire.Frame{}
}

func helloOffer(t *testing.T, c net.Conn, offered uint32) []byte {
	t.Helper()
	writeFrame(t, c, wire.MsgHello, 1, u16Body(1, contract.NextWire))
	welcome := readFrame(t, c)
	if welcome.ID != wire.MsgWelcome {
		t.Fatalf("welcome %04x", welcome.ID)
	}
	var b wire.Builder
	_ = b.Str(1, "next")
	b.U16(2, contract.NextWire)
	b.U32(3, offered)
	body, _ := b.Bytes()
	ready := writeRead(t, c, wire.MsgCaps, body)
	if ready.ID != wire.MsgReady {
		t.Fatalf("ready %04x", ready.ID)
	}
	want := offered & contract.SupportedCaps
	if offered&contract.BitItems == 0 {
		want &^= contract.BitSatchel
	}
	if offered&contract.BitMobView == 0 {
		want &^= contract.BitRespawn
	}
	if fieldU32(t, ready.Body, 4) != want {
		t.Fatalf("启用能力 %d", fieldU32(t, ready.Body, 4))
	}
	if _, present := fieldMap(t, ready.Body)[23]; contract.SupportsSatchel(want) {
		if !present || fieldU8(t, ready.Body, 23) != 3 {
			t.Fatal("missing swap and tidy-claim flags")
		}
	} else if present {
		t.Fatal("unexpected satchel flags")
	}
	if _, present := fieldMap(t, ready.Body)[24]; want&contract.BitTraining != 0 {
		if !present || fieldU8(t, ready.Body, 24)&17 != 17 {
			t.Fatal("missing direct job mastery or main-hand range flag")
		}
	} else if present {
		t.Fatal("unexpected training flags")
	}
	return ready.Body
}

func moveBody(scene, seq uint32, x, y int) []byte {
	var b wire.Builder
	b.U32(1, scene)
	b.U32(2, seq)
	b.U8(3, 2)
	b.U8(4, 0)
	b.U16(5, uint16(x*4+2))
	b.U16(6, uint16(y*4+2))
	b.U32(7, 0)
	out, _ := b.Bytes()
	return out
}

func interactBody(scene, seq uint32) []byte {
	var b wire.Builder
	b.U32(1, scene)
	b.U32(2, seq)
	b.U32(3, 0)
	b.U8(4, 1)
	out, _ := b.Bytes()
	return out
}

func questBody(scene, quest uint32, verb byte) []byte {
	var b wire.Builder
	b.U32(1, scene)
	_ = b.Str(2, "")
	b.Q(3, 0)
	b.U32(5, quest)
	b.Q(6, 1)
	b.U8(8, verb)
	b.U32(9, 0)
	b.U32(10, 0)
	out, _ := b.Bytes()
	return out
}

func waitCell(t *testing.T, c net.Conn, x, y int) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		f := readFrame(t, c)
		if f.ID == wire.MsgReject {
			t.Fatalf("走到 (%d,%d) 被拒 %d", x, y, fieldU16(t, f.Body, 3))
		}
		if f.ID == wire.MsgScene && fieldU16(t, f.Body, 13) == x*4+2 && fieldU16(t, f.Body, 14) == y*4+2 {
			return
		}
	}
	t.Fatalf("超时，未到 (%d,%d)", x, y)
}

func waitDuty(t *testing.T, c net.Conn, want int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		f := readFrame(t, c)
		if f.ID == wire.MsgObjective && fieldU32(t, f.Body, 7) == 1 && int(fieldU32(t, f.Body, 9)) == want {
			return
		}
	}
	t.Fatalf("超时，猎证没有到 %d", want)
}

func waitCode(t *testing.T, c net.Conn, code int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		f := readFrame(t, c)
		if f.ID == wire.MsgReject {
			if got := fieldU16(t, f.Body, 3); got != code {
				t.Fatalf("拒绝码 %d，期望 %d", got, code)
			}
			return
		}
	}
	t.Fatalf("超时，没有拒绝 %d", code)
}
