package m0

import (
	"strings"
	"testing"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/wire"
)

func TestBookUnlockOnHunt(t *testing.T) {
	db, dir := openDB(t)
	srv := listen(t, mustPack(t), dir)
	defer srv.Close()
	c := dial(t, srv.Addr())
	defer c.Close()
	helloOffer(t, c, contract.SupportedCaps)
	if writeRead(t, c, wire.MsgReg, authBody("unlock10", "secret")).ID != wire.MsgAuthOK {
		t.Fatal("注册失败")
	}
	_ = readFrame(t, c)
	rec := writeRead(t, c, wire.MsgCreate, createBody("bbaabbaaeeffeeffbbaabbaaeeffeeff", "剑青", 1, 1, 1, 1))
	cid := fieldQ(t, rec.Body, 6)
	if _, err := db.Train(cid, progress.Reward{XP: progress.Total(10) - 1}); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveTrail(cid, 10, 5, 0); err != nil {
		t.Fatal(err)
	}
	enter := func(key string, x, y int) uint32 {
		t.Helper()
		if err := db.SavePlace(cid, key, x, y, 0, 0); err != nil {
			t.Fatal(err)
		}
		pres := writeRead(t, c, wire.MsgSelect, selectBody(cid, 0, false))
		waitMapCell(t, c, key, x, y)
		return fieldU32(t, pres.Body, 5)
	}

	level, notices := 0, 0
	var unlocked bool
	// Read through the next action reply, including anything queued after END.
	until := func(id uint16) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
			f := readFrame(t, c)
			switch f.ID {
			case wire.MsgReject:
				t.Fatal("操作被拒", fieldU16(t, f.Body, 3))
			case wire.MsgSelf:
				level = fieldU16(t, f.Body, 11)
				unlocked = fieldU8(t, f.Body, 32)&2 != 0
				if unlocked != (level >= 10) {
					t.Fatal("技能等级不匹配", level, unlocked)
				}
			case wire.MsgText:
				if fieldStr(t, f.Body, 5) == "技能" {
					notices++
					if !unlocked || !strings.Contains(fieldStr(t, f.Body, 6), "第2招") {
						t.Fatal("解锁提示与快照不符", level, unlocked)
					}
				}
			}
			if f.ID == id {
				return
			}
		}
		t.Fatalf("等不到消息 %x", id)
	}
	leave := func() {
		t.Helper()
		writeFrame(t, c, wire.MsgLeave, 1, qBody(3, cid))
		until(wire.MsgPresence)
	}
	scene := enter("royalia", 46, 33)
	writeFrame(t, c, wire.MsgQuest, 1, questBody(scene, 1, 2))
	waitTpl(t, c, 2200012)
	leave()
	scene = enter("grassland", 23, 32)
	until(wire.MsgEnd)
	if level != 9 || unlocked || notices != 0 {
		t.Fatal("提前领书", level, unlocked, notices)
	}
	for seq := uint32(1); !unlocked && seq <= 8; seq++ {
		if seq > 1 {
			time.Sleep(1100 * time.Millisecond)
		}
		writeFrame(t, c, wire.MsgAction, 1, actionBody(scene, seq))
		until(wire.MsgHit)
	}
	leave()
	if level != 10 || !unlocked || notices != 1 {
		t.Fatal("升级解锁", level, unlocked, notices)
	}
	enter("royalia", 46, 33)
	until(wire.MsgEnd)
	leave()
	if level != 10 || !unlocked || notices != 1 {
		t.Fatal("重选重复提示", level, unlocked, notices)
	}
}
