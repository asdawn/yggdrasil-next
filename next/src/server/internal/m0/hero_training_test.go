package m0

import (
	"testing"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/wire"
)

func TestHeroFieldTraining(t *testing.T) {
	db, dir := openDB(t)
	acc, err := dir.Register("recovery", "secret")
	if err != nil || !acc.OK {
		t.Fatal(err)
	}
	hero, err := dir.CreateHero(acc.Account.AID, make([]byte, 16), 0, 16)
	if err != nil || !hero.OK {
		t.Fatal(err)
	}
	cid := hero.Person.CID
	if err := db.SavePlace(cid, "grassland", 23, 32, 0, 0); err != nil {
		t.Fatal(err)
	}
	srv := listen(t, mustPack(t), dir)
	defer srv.Close()
	c := dial(t, srv.Addr())
	defer c.Close()
	helloOffer(t, c, contract.SupportedCaps)
	if writeRead(t, c, wire.MsgLogin, authBody("recovery", "secret")).ID != wire.MsgAuthOK {
		t.Fatal("login")
	}
	waitID(t, c, wire.MsgPerson)
	writeFrame(t, c, wire.MsgSelect, 1, selectBody(cid, 0, false))
	pres := waitID(t, c, wire.MsgPresence)
	scene := fieldU32(t, pres.Body, 5)
	waitCell(t, c, 23, 32)
	cast := actionSkillBody(scene, 1, 9001)
	writeFrame(t, c, wire.MsgAction, 1, cast)
	for range 2 {
		waitHit(t, c)
	}
	writeFrame(t, c, wire.MsgAction, 1, cast)
	waitCode(t, c, contract.CodeDiffOp)
	got, err := db.Training(cid)
	if err != nil || got.Job != 2 || got.Gear != 2 || got.Skills[0] != 2 {
		t.Fatal("连斩只计一次", got, err)
	}
	// 继续普攻直至击杀农田的一级乳狼，检查实际结算和重选回读。
	for seq := uint32(2); seq <= 7 && got.Level == 1; seq++ {
		time.Sleep(1100 * time.Millisecond)
		writeFrame(t, c, wire.MsgAction, 1, actionBody(scene, seq))
		waitHit(t, c)
		got, err = db.Training(cid)
		if err != nil {
			t.Fatal(err)
		}
	}
	if got.Level != 2 || got.XP != 110 || got.Skills[0] != 2 || got.Job <= 2 || got.Job != got.Gear {
		t.Fatal("一级普通怪应得 220 经验，普攻不累加连斩熟练度", got)
	}
	writeFrame(t, c, wire.MsgLeave, 1, qBody(3, cid))
	waitID(t, c, wire.MsgPresence)
	want := got
	writeFrame(t, c, wire.MsgSelect, 1, selectBody(cid, 0, false))
	scene = fieldU32(t, waitID(t, c, wire.MsgPresence).Body, 5)
	self := waitID(t, c, wire.MsgSelf)
	if int(fieldU16(t, self.Body, 11)) != want.Level || int(fieldQ(t, self.Body, 13)) != want.XP || fieldU32(t, self.Body, 28) != 2 {
		t.Fatal("progress not restored", want)
	}
	writeFrame(t, c, wire.MsgStats, 1, statsBody(scene, 2, 5, 0, 0, 0))
	axes := waitID(t, c, wire.MsgAxes)
	if fieldU32(t, axes.Body, 10) != 5 || int(fieldU32(t, axes.Body, 14)) != progress.Budget(want.Level)-5 {
		t.Fatal("ordinary attribute budget")
	}
}
