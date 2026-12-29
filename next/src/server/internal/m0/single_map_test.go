package m0

import (
	"net"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/wire"
)

func fieldStr(t *testing.T, body []byte, tag byte) string {
	t.Helper()
	s, ok := wire.Str(fieldMap(t, body)[tag])
	if !ok {
		t.Fatalf("tag %d 不是字符串", tag)
	}
	return s
}

// B05/04：M0 没有换图消息。未登记的消息号（这里用 0x5009 冒充「换图请求」）
// 必须被明确拒绝（1016 CodeClosed），连接不被踢，在场实体仍只属于王都。
func TestM0NoMapChangeMessageRejected(t *testing.T) {
	pack := mustPack(t)
	db, dir := openDB(t)
	srv := listen(t, pack, dir)
	defer srv.Close()

	c := dial(t, srv.Addr())
	defer c.Close()
	hello(t, c)
	if writeRead(t, c, wire.MsgReg, authBody("Solo", "secret")).ID != wire.MsgAuthOK {
		t.Fatal("注册失败")
	}
	_ = readFrame(t, c)
	rec := writeRead(t, c, wire.MsgCreate, createBody("cccccccccccccccccccccccccccccccc", "单图者", 1, 1, 1, 1))
	if rec.ID != wire.MsgReceipt {
		t.Fatalf("create %04x", rec.ID)
	}
	cid := fieldQ(t, rec.Body, 6)

	pres := writeRead(t, c, wire.MsgSelect, selectBody(cid, 0, false))
	if pres.ID != wire.MsgPresence || fieldU8(t, pres.Body, 2) != contract.StateLive {
		t.Fatalf("进场 %04x", pres.ID)
	}
	if key := fieldStr(t, pres.Body, 7); key != "royalia" {
		t.Fatalf("在场地图键应只有王都，实得 %q", key)
	}
	if dir.LiveCount() != 1 {
		t.Fatal("进场后应有一个实体")
	}

	// 冒充换图请求：协议没有这个消息号，必须回明确拒绝。
	const msgMapChange = 0x5009
	deny := writeRead(t, c, msgMapChange, qBody(2, 999))
	if deny.ID != wire.MsgReject || fieldU16(t, deny.Body, 3) != contract.CodeClosed {
		t.Fatalf("换图请求应拒 1016，实得 id=%04x code=%d", deny.ID, fieldU16(t, deny.Body, 3))
	}
	if dir.LiveCount() != 1 {
		t.Fatal("被拒的换图不得动在场")
	}
	p, err := db.Person(cid)
	if err != nil || p.MapKey != "royalia" {
		t.Fatalf("被拒后档案地图键应仍是王都 %+v %v", p, err)
	}

	// 连接不被踢：随后状态查询与离开都照常。
	if st := writeRead(t, c, wire.MsgStatus, nil); st.ID != wire.MsgPresence {
		t.Fatalf("拒绝后连接应还能用 %04x", st.ID)
	}
	left := writeRead(t, c, wire.MsgLeave, qBody(3, cid))
	if left.ID != wire.MsgPresence || fieldU8(t, left.Body, 2) != contract.StateRoster || dir.LiveCount() != 0 {
		t.Fatalf("离开 %04x live=%d", left.ID, dir.LiveCount())
	}
}

// B05/04：M0 进场不设排队、没有入场容量限制。
// 三条连接先后选角都立即进入 StateLive，不出现任何等待态；离场各自归零。
// 名册侧的容量上限（RosterCap=8 → 1006）由 TestM0NameFullRevisionAndTwoWorlds 覆盖，
// 那是创建容量，不是入场队列。
func TestM0EntryImmediateNoQueue(t *testing.T) {
	pack := mustPack(t)
	_, dir := openDB(t)
	srv := listen(t, pack, dir)
	defer srv.Close()

	names := [3]string{"队列甲", "队列乙", "队列丙"}
	logins := [3]string{"QueueA", "QueueB", "QueueC"}
	conns := make([]net.Conn, 3)
	cids := make([]int64, 3)
	for i := range conns {
		c := dial(t, srv.Addr())
		defer c.Close()
		conns[i] = c
		hello(t, c)
		if writeRead(t, c, wire.MsgReg, authBody(logins[i], "secret")).ID != wire.MsgAuthOK {
			t.Fatalf("第 %d 人注册失败", i)
		}
		_ = readFrame(t, c)
		rec := writeRead(t, c, wire.MsgCreate, createBody("ddddddddddddddddddddddddddddddd"+itoa(i), names[i], 1, 1, 1, 1))
		if rec.ID != wire.MsgReceipt {
			t.Fatalf("第 %d 人创建 %04x", i, rec.ID)
		}
		cids[i] = fieldQ(t, rec.Body, 6)
		// 前一人仍在场时选角：立即 StateLive，不排队、不因在场人数被拒。
		pres := writeRead(t, c, wire.MsgSelect, selectBody(cids[i], 0, false))
		if pres.ID != wire.MsgPresence || fieldU8(t, pres.Body, 2) != contract.StateLive {
			t.Fatalf("第 %d 人应直接进入，实得 id=%04x", i, pres.ID)
		}
		if key := fieldStr(t, pres.Body, 7); key != "royalia" {
			t.Fatalf("第 %d 人地图键 %q", i, key)
		}
		if dir.LiveCount() != i+1 {
			t.Fatalf("第 %d 人进场后 live=%d，应无等待队列", i, dir.LiveCount())
		}
	}
	for i, c := range conns {
		left := writeRead(t, c, wire.MsgLeave, qBody(3, cids[i]))
		if left.ID != wire.MsgPresence || fieldU8(t, left.Body, 2) != contract.StateRoster {
			t.Fatalf("第 %d 人离开 %04x", i, left.ID)
		}
		if dir.LiveCount() != 2-i {
			t.Fatalf("第 %d 人离开后 live=%d", i, dir.LiveCount())
		}
	}
}
