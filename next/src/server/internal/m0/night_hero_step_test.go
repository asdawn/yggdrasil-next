package m0

import (
	"testing"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/wire"
)

// Exercise a (3,2) step within 3.8 cells. The empty landing still consumes
// mana and publishes the authoritative position before its zero-damage hit.
func TestNightHeroStep(t *testing.T) {
	runHeroStep(t, 20)
}

func TestNightHeroPin(t *testing.T) {
	runHeroStep(t, 80)
}

func runHeroStep(t *testing.T, level int) {
	db, dir := openDB(t)
	acc, err := dir.Register("hero_move", "secret")
	if err != nil || !acc.OK {
		t.Fatal(err)
	}
	hero, err := dir.CreateHero(acc.Account.AID, make([]byte, 16), 0, 16)
	if err != nil || !hero.OK {
		t.Fatal(err)
	}
	cid := hero.Person.CID
	tr, err := db.Train(cid, progress.Reward{XP: (progress.Total(level) + 1) / 2})
	if err != nil || tr.Level != level {
		t.Fatal(tr, err)
	}
	if err = db.SavePlace(cid, "grassland", 17, 32, 0, 0); err != nil {
		t.Fatal(err)
	}
	srv := listen(t, mustPack(t), dir)
	defer srv.Close()
	c := dial(t, srv.Addr())
	defer c.Close()
	helloOffer(t, c, contract.SupportedCaps)
	if writeRead(t, c, wire.MsgLogin, authBody("hero_move", "secret")).ID != wire.MsgAuthOK {
		t.Fatal("login")
	}
	waitID(t, c, wire.MsgPerson)
	writeFrame(t, c, wire.MsgSelect, 1, selectBody(cid, 0, false))
	scene := fieldU32(t, waitID(t, c, wire.MsgPresence).Body, 5)
	before := waitID(t, c, wire.MsgScene).Body
	origin := fieldU32(t, before, 43)
	self := waitID(t, c, wire.MsgSelf).Body
	if fieldU8(t, self, 32)&2 == 0 || origin == 0 {
		t.Fatal("missing skill or origin")
	}
	var b wire.Builder
	b.U32(1, scene)
	b.U32(2, 1)
	b.U32(3, 1)
	b.U8(4, 1)
	b.U8(5, 1)
	b.U8(6, 0)
	b.U32(7, 9002)
	b.U8(8, 4)
	b.U32(9, 0)
	b.U16(10, 58)
	b.U16(11, 138)
	b.U32(12, origin)
	body, err := b.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	writeFrame(t, c, wire.MsgAction, 1, body)
	var commit int64
	var moved, charged bool
	stop := time.Now().Add(6 * time.Second)
	for time.Now().Before(stop) {
		f := readFrame(t, c)
		switch f.ID {
		case wire.MsgReject:
			t.Fatal("rejected", fieldU16(t, f.Body, 3))
		case wire.MsgCast:
			commit = fieldQ(t, f.Body, 9)
			if fieldU32(t, f.Body, 5) != 9002 || fieldU32(t, f.Body, 4) != 0 || fieldU16(t, f.Body, 18) != 58 || fieldU16(t, f.Body, 19) != 138 || fieldU8(t, f.Body, 23) != 1 || commit-fieldQ(t, f.Body, 7) != 4 {
				t.Fatal("wrong step")
			}
		case wire.MsgScene:
			if fieldU32(t, f.Body, 43) == origin+1 {
				moved = fieldU16(t, f.Body, 13) == 58 && fieldU16(t, f.Body, 14) == 138
				fields, err := wire.Parse(f.Body)
				if err != nil {
					t.Fatal(err)
				}
				m := wire.FieldMap(fields)
				if level == 80 {
					left := fieldU16(t, f.Body, 49)
					if fieldU16(t, f.Body, 47) != 70 || fieldU16(t, f.Body, 48) != 130 || left == 0 || left > 100 {
						t.Fatal("missing return origin or duration", left)
					}
				} else if m[47].Val != nil || m[48].Val != nil || m[49].Val != nil {
					t.Fatal("early return pin")
				}
			}
		case wire.MsgSelf:
			if moved {
				charged = fieldU32(t, f.Body, 19) < fieldU32(t, self, 19)
			}
		case wire.MsgHit:
			if !moved || !charged || commit == 0 || fieldU32(t, f.Body, 5) != 9002 || fieldU32(t, f.Body, 3) != fieldU32(t, f.Body, 4) || fieldQ(t, f.Body, 6) != commit || fieldQ(t, f.Body, 9) != 0 || fieldU16(t, f.Body, 8) != 0 {
				t.Fatal("step feedback", moved, charged, commit)
			}
			if after, err := db.Training(cid); err != nil || after != tr {
				t.Fatal("empty lane granted progress", after, err)
			}
			return
		}
	}
	t.Fatal("hero step timeout")
}
