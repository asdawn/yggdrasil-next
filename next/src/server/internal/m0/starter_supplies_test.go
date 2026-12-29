package m0

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func TestStarterSuppliesOverWire(t *testing.T) {
	db, dir := openDB(t)
	srv := listen(t, mustPack(t), dir)
	defer srv.Close()
	const op = "9f043144027441afb72438521089ae5f"
	for _, user := range []string{"supplyplain", "supplyhero"} {
		t.Run(user, func(t *testing.T) {
			hero := user == "supplyhero"
			c := dial(t, srv.Addr())
			defer c.Close()
			helloOffer(t, c, contract.SupportedCaps)
			if writeRead(t, c, wire.MsgReg, authBody(user, "secret")).ID != wire.MsgAuthOK {
				t.Fatal("register")
			}
			readFrame(t, c)
			create := createBody(op, "药师甲", 1, 1, 1, 1)
			if hero {
				var b wire.Builder
				_ = b.Str(1, op)
				b.Q(2, 0)
				_ = b.Str(4, "")
				b.U8(5, 2)
				b.U8(6, 16)
				b.U32(7, 0)
				b.U8(8, 0)
				b.U32(9, 0)
				b.U8(10, 1)
				create, _ = b.Bytes()
			}
			rec := writeRead(t, c, wire.MsgCreate, create)
			if rec.ID != wire.MsgReceipt {
				t.Fatal("create", rec.ID)
			}
			cid := fieldQ(t, rec.Body, 6)
			if retry := writeRead(t, c, wire.MsgCreate, create); retry.ID != wire.MsgReceipt || fieldQ(t, retry.Body, 6) != cid {
				t.Fatal("creation receipt")
			}
			selectRole := func() uint32 {
				t.Helper()
				writeFrame(t, c, wire.MsgSelect, 1, selectBody(cid, 0, false))
				return fieldU32(t, waitID(t, c, wire.MsgPresence).Body, 5)
			}
			snapshot := func(pending bool, rev int64) {
				t.Helper()
				view := waitID(t, c, wire.MsgScene)
				if (fieldU8(t, view.Body, 45)&32 != 0) != pending {
					t.Fatal("starter button", pending)
				}
				self := waitID(t, c, wire.MsgSelf)
				if fieldQ(t, self.Body, 25) != rev || fieldU16(t, self.Body, 11) != 1 || fieldU8(t, self.Body, 12) != 0 {
					t.Fatal("revision, level or rank")
				}
				qty := map[uint32]uint32{}
				for {
					f := readFrame(t, c)
					if f.ID == wire.MsgEnd {
						break
					}
					if f.ID != wire.MsgCell || fieldQ(t, f.Body, 7) != nxstore.BoxBag {
						continue
					}
					id := fieldU32(t, f.Body, 15)
					if fieldU8(t, f.Body, 22) != nxstore.BindStarter || qty[id] != 0 {
						t.Fatal("unbound or repeated cell", id)
					}
					qty[id] = fieldU32(t, f.Body, 17)
				}
				if pending && len(qty) != 0 || !pending && (len(qty) != 2 || qty[2100001] != 5 || qty[2100011] != 3) {
					t.Fatal("starter stacks", pending, qty)
				}
			}
			scene := selectRole()
			snapshot(true, 1)
			reconnect := func() {
				t.Helper()
				c.Close()
				next := dial(t, srv.Addr())
				t.Cleanup(func() { next.Close() })
				c = next
				helloOffer(t, c, contract.SupportedCaps)
				if writeRead(t, c, wire.MsgLogin, authBody(user, "secret")).ID != wire.MsgAuthOK {
					t.Fatal("login")
				}
				waitID(t, c, wire.MsgPerson)
				writeFrame(t, c, wire.MsgSelect, 1, selectBody(cid, 0, true))
				scene = fieldU32(t, waitID(t, c, wire.MsgPresence).Body, 5)
			}
			if hero {
				reconnect()
				snapshot(true, 1)
			}
			claim := func(seq uint32) {
				t.Helper()
				var b wire.Builder
				b.U32(1, scene)
				b.U32(2, seq)
				b.U32(3, 0)
				b.U8(4, 16)
				body, _ := b.Bytes()
				writeFrame(t, c, wire.MsgInteract, 1, body)
			}
			claim(1)
			snapshot(false, 2)
			claim(1)
			waitCode(t, c, contract.CodeDiffOp)
			claim(2)
			waitCode(t, c, contract.CodeClaimed)
			selectRole()
			snapshot(false, 2)
			reconnect()
			snapshot(false, 2)
			claim(1)
			waitCode(t, c, contract.CodeClaimed)
			if balance, rev, err := db.Wallet(cid); err != nil || balance != 0 || rev != 1 {
				t.Fatal("unexpected charge", balance, rev, err)
			}
		})
	}
}
