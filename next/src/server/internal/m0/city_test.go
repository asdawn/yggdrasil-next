package m0

import (
	"net"
	"testing"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func TestCityBagShopAndStats(t *testing.T) {
	pack := mustPack(t)
	db, dir := openDB(t)
	srv := listen(t, pack, dir)
	defer srv.Close()
	c := dial(t, srv.Addr())
	defer c.Close()

	helloOffer(t, c, contract.SupportedCaps)
	if writeRead(t, c, wire.MsgReg, authBody("city1", "secret")).ID != wire.MsgAuthOK {
		t.Fatal("注册失败")
	}
	_ = readFrame(t, c)
	rec := writeRead(t, c, wire.MsgCreate, createBody("cccccccccccccccccccccccccccccccc", "城甲", 1, 1, 1, 1))
	cid := fieldQ(t, rec.Body, 6)
	pres := writeRead(t, c, wire.MsgSelect, selectBody(cid, 0, false))
	scene := fieldU32(t, pres.Body, 5)
	cell := waitID(t, c, wire.MsgCell)
	if fieldQ(t, cell.Body, 7) != nxstore.BoxEquip || fieldU32(t, cell.Body, 15) != 1001001 {
		t.Fatalf("起装应在主手 container=%d tpl=%d", fieldQ(t, cell.Body, 7), fieldU32(t, cell.Body, 15))
	}
	cell = waitID(t, c, wire.MsgCell)
	if fieldQ(t, cell.Body, 7) != nxstore.BoxEquip || fieldU32(t, cell.Body, 15) != 1011001 {
		t.Fatal("圣骑士应配盾")
	}
	writeFrame(t, c, wire.MsgItem, 1, itemBody(scene, 3, nxstore.BoxEquip, 1, nxstore.BoxBag, 0))
	cell = waitID(t, c, wire.MsgCell)
	if fieldQ(t, cell.Body, 7) != nxstore.BoxBag {
		t.Fatalf("卸下后应在背包 container=%d", fieldQ(t, cell.Body, 7))
	}
	slot := fieldU32(t, cell.Body, 9)
	if shield := waitID(t, c, wire.MsgCell); fieldU32(t, shield.Body, 15) != 1011001 {
		t.Fatal("卸下主手应保留盾")
	}
	writeFrame(t, c, wire.MsgItem, 1, itemBody(scene, 2, nxstore.BoxBag, slot, nxstore.BoxEquip, 1))
	cell = waitID(t, c, wire.MsgCell)
	if fieldQ(t, cell.Body, 7) != nxstore.BoxEquip || fieldU32(t, cell.Body, 9) != 1 {
		t.Fatal("穿回应回到主手")
	}

	holds, err := db.Holdings(cid)
	if err != nil || len(holds) != 2 || holds[1].Tpl != 1011001 {
		t.Fatalf("持有 %+v %v", holds, err)
	}
	writeFrame(t, c, wire.MsgMove, 1, moveBody(scene, 1, 26, 36))
	waitCell(t, c, 26, 36)
	writeFrame(t, c, wire.MsgPrice, 1, repairBody(1, scene, holds[0].IID))
	waitCode(t, c, contract.CodeUnmet)
	if err := db.SetDur(holds[0].IID, 900); err != nil {
		t.Fatal(err)
	}
	writeFrame(t, c, wire.MsgPrice, 1, repairBody(2, scene, holds[0].IID))
	quote := waitID(t, c, wire.MsgQuote)
	if fieldQ(t, quote.Body, 19) != 0 || fieldU8(t, quote.Body, 11) != 3 {
		t.Fatalf("起装修理应报价 0，实为 %d kind=%d", fieldQ(t, quote.Body, 19), fieldU8(t, quote.Body, 11))
	}
	writeFrame(t, c, wire.MsgConfirm, 1, confirmBody(scene, fieldQ(t, quote.Body, 7), 1, 1))
	waitID(t, c, wire.MsgSelf)
	holds, err = db.Holdings(cid)
	if err != nil || holds[0].Dur != 1000 {
		t.Fatalf("修理后耐久 %+v %v", holds, err)
	}
	coin, err := db.Coin(cid)
	if err != nil || coin != 0 {
		t.Fatalf("修理起装不应扣费 %d %v", coin, err)
	}

	writeFrame(t, c, wire.MsgMove, 1, moveBody(scene, 2, 57, 28))
	waitCell(t, c, 57, 28)
	who, err := db.Person(cid)
	if err != nil {
		t.Fatal(err)
	}
	paid, err := dir.Credit(who.AID, cid, 0, 400)
	if err != nil || !paid.OK {
		t.Fatalf("入账 %+v %v", paid, err)
	}
	writeFrame(t, c, wire.MsgPrice, 1, priceBody(3, scene, 2100002, 1))
	quote = waitID(t, c, wire.MsgQuote)
	// A replay of the earlier free repair must not purchase the next item.
	if fieldQ(t, quote.Body, 7) == 1 {
		t.Fatal("quote id reused")
	}
	writeFrame(t, c, wire.MsgConfirm, 1, confirmBody(scene, 1, 1, 2))
	waitCode(t, c, contract.CodeQuote)
	if fieldQ(t, quote.Body, 19) != 400 {
		t.Fatalf("中生命药报价 %d", fieldQ(t, quote.Body, 19))
	}
	writeFrame(t, c, wire.MsgConfirm, 1, confirmBody(scene, fieldQ(t, quote.Body, 7), 1, 2))
	waitID(t, c, wire.MsgCell)
	coin, err = db.Coin(cid)
	if err != nil || coin != 0 {
		t.Fatalf("买药后 AQUA %d %v", coin, err)
	}
	holds, err = db.Holdings(cid)
	if err != nil || !hasTpl(holds, 2100002, 1) {
		t.Fatalf("背包应有一瓶中生命药 %+v %v", holds, err)
	}

	writeFrame(t, c, wire.MsgStats, 1, statsBody(scene, 2, 1, 0, 0, 0))
	waitCode(t, c, contract.CodeUnmet)
	writeFrame(t, c, wire.MsgStats, 1, statsBody(scene, 1, 0, 0, 0, 0))
	axes := waitID(t, c, wire.MsgAxes)
	if fieldU32(t, axes.Body, 14) != 0 {
		t.Fatalf("一级可投应为 0，实为 %d", fieldU32(t, axes.Body, 14))
	}
	writeFrame(t, c, wire.MsgPing, 1, u32Body(1, 7))
	pong := waitID(t, c, wire.MsgPong)
	if fieldU32(t, pong.Body, 1) != 7 {
		t.Fatalf("pong %d", fieldU32(t, pong.Body, 1))
	}
}

func TestCityPeopleChatParty(t *testing.T) {
	pack := mustPack(t)
	_, dir := openDB(t)
	srv := listen(t, pack, dir)
	defer srv.Close()

	a := dial(t, srv.Addr())
	helloOffer(t, a, contract.SupportedCaps)
	auth := writeRead(t, a, wire.MsgReg, authBody("citya", "secret"))
	token := fieldStr(t, auth.Body, 2)
	if token == "" {
		t.Fatal("注册应发回令牌")
	}
	_ = readFrame(t, a)
	rec := writeRead(t, a, wire.MsgCreate, createBody("dddddddddddddddddddddddddddddddd", "城乙", 1, 1, 1, 1))
	cidA := fieldQ(t, rec.Body, 6)
	pres := writeRead(t, a, wire.MsgSelect, selectBody(cidA, 0, false))
	sceneA := fieldU32(t, pres.Body, 5)
	waitID(t, a, wire.MsgScene)

	b := dial(t, srv.Addr())
	defer b.Close()
	helloOffer(t, b, contract.SupportedCaps)
	if writeRead(t, b, wire.MsgReg, authBody("cityb", "secret")).ID != wire.MsgAuthOK {
		t.Fatal("乙注册失败")
	}
	_ = readFrame(t, b)
	rec = writeRead(t, b, wire.MsgCreate, createBody("eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee", "城丙", 1, 1, 1, 1))
	cidB := fieldQ(t, rec.Body, 6)
	pres = writeRead(t, b, wire.MsgSelect, selectBody(cidB, 0, false))
	sceneB := fieldU32(t, pres.Body, 5)
	waitID(t, b, wire.MsgScene)
	other := waitID(t, a, wire.MsgEntity)
	if fieldStr(t, other.Body, 10) != "城丙" {
		t.Fatalf("甲应看见丙，实为 %q", fieldStr(t, other.Body, 10))
	}

	writeFrame(t, a, wire.MsgChat, 1, chatBody(1, sceneA, "你好"))
	text := waitID(t, b, wire.MsgText)
	if fieldStr(t, text.Body, 6) != "你好" || fieldStr(t, text.Body, 5) != "城乙" {
		t.Fatalf("附近聊天 %q %q", fieldStr(t, text.Body, 5), fieldStr(t, text.Body, 6))
	}

	writeFrame(t, a, wire.MsgParty, 1, partyBody(sceneA, 1, 0))
	made := waitID(t, a, wire.MsgMember)
	if fieldU8(t, made.Body, 16) != 1 || fieldQ(t, made.Body, 7) != cidA {
		t.Fatal("建队后应看到自己")
	}
	writeFrame(t, a, wire.MsgParty, 1, partyBody(sceneA, 2, 9999999))
	waitCode(t, a, contract.CodeRange)
	writeFrame(t, a, wire.MsgParty, 1, partyBody(sceneA, 2, cidB))
	offer := waitMember(t, b, cidB, 2)
	if ms := fieldU16(t, offer.Body, 22); ms == 0 || ms > 30000 {
		t.Fatalf("邀请剩余 %d 毫秒", ms)
	}
	pid, revision := fieldQ(t, offer.Body, 9), fieldQ(t, offer.Body, 11)
	writeFrame(t, b, wire.MsgParty, 1, partyRequestBody(sceneB, 3, 0, pid+1, revision))
	waitCode(t, b, contract.CodeRevision)
	writeFrame(t, b, wire.MsgParty, 1, partyRequestBody(sceneB, 4, 0, pid, revision+1))
	waitCode(t, b, contract.CodeRevision)
	writeFrame(t, b, wire.MsgParty, 1, partyRequestBody(sceneB, 3, 0, pid, revision))
	waitMember(t, b, cidB, 1)
	writeFrame(t, b, wire.MsgParty, 1, partyBody(sceneB, 5, 0))
	waitMember(t, b, cidB, 0)

	// Join again, then disconnect the captain without leaving the party.
	writeFrame(t, a, wire.MsgParty, 1, partyBody(sceneA, 2, cidB))
	waitMember(t, b, cidB, 2)
	writeFrame(t, b, wire.MsgParty, 1, partyBody(sceneB, 3, 0))
	waitMember(t, b, cidB, 1)
	a.Close()
	held := waitMember(t, b, cidA, 3)
	if ms := fieldU16(t, held.Body, 21); ms == 0 || ms > 60000 || fieldQ(t, held.Body, 9) != fieldQ(t, made.Body, 9) {
		t.Fatalf("断线席位剩余 %d 毫秒", ms)
	}
	if dir.LiveCount() != 2 {
		t.Fatalf("甲断线后两人里应还留着甲，live=%d", dir.LiveCount())
	}
	a2 := dial(t, srv.Addr())
	defer a2.Close()
	helloOffer(t, a2, contract.SupportedCaps)
	again := writeRead(t, a2, wire.MsgLogin, authTokenBody("citya", token))
	if again.ID != wire.MsgAuthOK || fieldStr(t, again.Body, 2) != token {
		t.Fatal("令牌应能登录并原样返回")
	}
	_ = readFrame(t, a2)
	busy := writeRead(t, a2, wire.MsgSelect, selectBody(cidA, 0, false))
	if busy.ID != wire.MsgReject || fieldU16(t, busy.Body, 3) != contract.CodeBusy {
		t.Fatalf("保位期间普通进入应忙 %+v", busy.ID)
	}
	back := writeRead(t, a2, wire.MsgSelect, selectBody(cidA, 0, true))
	if back.ID != wire.MsgPresence || fieldU8(t, back.Body, 2) != contract.StateLive || dir.LiveCount() != 2 {
		t.Fatalf("接管 id=%04x live=%d", back.ID, dir.LiveCount())
	}
	resumed := waitMember(t, b, cidA, 1)
	if fieldU8(t, resumed.Body, 14) != 1 || fieldQ(t, resumed.Body, 11) <= fieldQ(t, held.Body, 11) {
		t.Fatal("原队长接管后未同步带队权")
	}
	waitMember(t, a2, cidB, 1)
	// Leave, explicitly decline a new invitation, then verify the pair-specific silence.
	writeFrame(t, b, wire.MsgParty, 1, partyBody(sceneB, 5, 0))
	waitMember(t, b, cidB, 0)
	sceneNew := fieldU32(t, back.Body, 5)
	writeFrame(t, a2, wire.MsgParty, 1, partyBody(sceneNew, 2, cidB))
	againOffer := waitMember(t, b, cidB, 2)
	writeFrame(t, b, wire.MsgParty, 1, partyRequestBody(sceneB, 4, 0, fieldQ(t, againOffer.Body, 9), fieldQ(t, againOffer.Body, 11)))
	waitMember(t, b, cidB, 0)
	writeFrame(t, a2, wire.MsgParty, 1, partyBody(sceneNew, 2, cidB))
	busyInvite := waitID(t, a2, wire.MsgReject)
	if ticks := fieldU16(t, busyInvite.Body, 8); ticks < 1 || ticks > 1200 || fieldU8(t, busyInvite.Body, 4) != 1 || fieldU16(t, busyInvite.Body, 3) != contract.CodeBusy {
		t.Fatal("邀请静默拒绝未返回剩余拍", ticks)
	}
}

func waitMember(t *testing.T, c net.Conn, cid int64, state byte) wire.Frame {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		f := readFrame(t, c)
		if f.ID == wire.MsgMember && fieldQ(t, f.Body, 7) == cid && fieldU8(t, f.Body, 16) == state {
			return f
		}
	}
	t.Fatalf("没有队员 %d 状态 %d", cid, state)
	return wire.Frame{}
}

func hasTpl(rows []nxstore.Holding, tpl, qty int) bool {
	for _, h := range rows {
		if h.Tpl == tpl && h.Qty == qty && h.Container == nxstore.BoxBag {
			return true
		}
	}
	return false
}

func itemBody(scene uint32, verb byte, srcBox int64, srcSlot uint32, dstBox int64, dstSlot uint32) []byte {
	return versionedItemBody(scene, verb, srcBox, srcSlot, dstBox, dstSlot, 0, 0)
}

func versionedItemBody(scene uint32, verb byte, srcBox int64, srcSlot uint32, dstBox int64, dstSlot uint32, iid, rev int64) []byte {
	var b wire.Builder
	b.U32(1, scene)
	_ = b.Str(2, "item")
	b.Q(3, 1)
	b.Q(5, 1)
	b.U8(7, verb)
	b.Q(8, iid)
	b.Q(10, rev)
	b.U32(12, 1)
	b.Q(13, srcBox)
	b.U32(15, srcSlot)
	b.Q(16, 0)
	b.U8(18, 0)
	b.Q(19, dstBox)
	b.U32(21, dstSlot)
	b.Q(22, 0)
	out, _ := b.Bytes()
	return out
}

func repairBody(req, scene uint32, iid int64) []byte {
	var b wire.Builder
	b.U32(1, req)
	b.U32(2, scene)
	b.U8(3, 3)
	b.U32(4, 2)
	b.Q(5, iid)
	b.Q(7, 0)
	b.U32(9, 1)
	b.U32(10, 0)
	b.Q(11, 0)
	b.Q(13, 0)
	out, _ := b.Bytes()
	return out
}

func statsBody(scene uint32, mode byte, strN, agi, vit, spi uint16) []byte {
	var b wire.Builder
	b.U32(1, scene)
	_ = b.Str(2, "")
	b.Q(3, 1)
	b.U8(5, mode)
	b.U16(6, strN)
	b.U16(7, agi)
	b.U16(8, vit)
	b.U16(9, spi)
	b.Q(10, 0)
	b.Q(12, 0)
	out, _ := b.Bytes()
	return out
}

func chatBody(req, scene uint32, text string) []byte {
	var b wire.Builder
	b.U32(1, req)
	b.U32(2, scene)
	b.U8(3, 1)
	b.Q(4, 0)
	_ = b.Str(6, text)
	b.Q(7, 0)
	out, _ := b.Bytes()
	return out
}

func partyBody(scene uint32, verb byte, peer int64) []byte {
	return partyRequestBody(scene, verb, peer, 0, 0)
}

func partyRequestBody(scene uint32, verb byte, peer, party, revision int64) []byte {
	var b wire.Builder
	b.U32(1, scene)
	_ = b.Str(2, "")
	b.Q(3, 1)
	b.Q(5, party)
	b.Q(7, revision)
	b.U8(9, verb)
	b.Q(10, peer)
	b.U32(12, 0)
	b.U8(13, 0)
	out, _ := b.Bytes()
	return out
}

func authTokenBody(name, token string) []byte {
	var b wire.Builder
	_ = b.Str(1, name)
	_ = b.Str(2, "")
	_ = b.Str(3, token)
	out, _ := b.Bytes()
	return out
}

func u32Body(tag byte, v uint32) []byte {
	var b wire.Builder
	b.U32(tag, v)
	out, _ := b.Bytes()
	return out
}
