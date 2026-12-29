package gate

import (
	"errors"
	"strings"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

// Omit combat but start an actual climb and clear every prior floor in
// order. The exit under test still needs the caller's interaction.
func towerExit(t *testing.T, n *nxConn, floor int) {
	t.Helper()
	a := n.act
	if a.climb == nil {
		a.mapKey = "tower"
		a.changeFloor(0)
		if code := n.towerAction(10); code != 0 {
			t.Fatal("entry", code)
		}
	}
	for {
		r := a.climb
		if r == nil || r.number > floor {
			t.Fatal("missed floor", floor)
		}
		r.ready, r.age, r.seal = true, 100000, len(r.floor().Points)
		p := r.goal()
		a.x, a.y = p[0], p[1]
		if r.number == floor {
			return
		}
		if code := n.towerAction(10); code != 0 {
			t.Fatal("prior exit", r.number, code)
		}
	}
}

func TestTowerRewardOverflow(t *testing.T) {
	s, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	initial, err := db.Train(a.cid, progress.Reward{XP: progress.Total(100)})
	if err != nil {
		t.Fatal(err)
	}
	a.setTraining(initial)
	for i := 0; i < 47; i++ {
		if _, err := db.GiveDrop(a.cid, 1001002, 0, 1, 0); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.GiveDrop(a.cid, 2100001, 1, 0, 0); err != nil {
		t.Fatal(err)
	}
	interact := func(seq uint32) {
		t.Helper()
		var req wire.Builder
		req.U32(1, a.scene)
		req.U32(2, seq)
		req.U32(3, 0)
		req.U8(4, 10)
		b, err := req.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		n.onInteract(b)
	}
	message := func(want string) {
		t.Helper()
		var last wire.Frame
		for len(n.out) > 0 {
			f, _, err := wire.Decode(<-n.out)
			if err != nil {
				t.Fatal(err)
			}
			last = f
		}
		if last.ID != wire.MsgText {
			t.Fatalf("missing final notice, got %x", last.ID)
		}
		fields, err := wire.Parse(last.Body)
		row := wire.FieldMap(fields)
		sender, ok := qOf(row, 3)
		source, _ := wire.Str(row[5])
		text, _ := wire.Str(row[6])
		if err != nil || !ok || sender != 0 || source != "高塔" || !strings.Contains(text, want) {
			t.Fatal("tower notification", source, text, err)
		}
	}
	towerExit(t, n, 3)
	start := a.training.XP
	interact(1)
	if a.climb == nil || a.climb.number != 4 || a.checkpoint() != 4 || a.lockerTotal != 1 {
		t.Fatal("no space in bag should use the locker", a.checkpoint(), a.lockerTotal)
	}
	message("谐音碎片 ×1 已存入背包 → 暂存")
	interact(1)
	if state, err := db.Training(a.cid); err != nil || state != a.training || state.XP != start+12360 {
		t.Fatal("repeated packet changed XP", err, state)
	}
	rows, total, err := db.LockerItems(a.cid)
	if err != nil || total != 1 || rows[0].Tpl != 2000003 || rows[0].Bind != nxstore.BindStarter {
		t.Fatal("repeated packet changed award", err, rows)
	}
	for i := 1; i < 48; i++ {
		if _, stored, err := db.PickDrop(a.cid, nxstore.FieldDrop{Tpl: 1001002}); err != nil || !stored {
			t.Fatal(stored, err)
		}
	}
	towerExit(t, n, 6)
	start = a.training.XP
	interact(2)
	if a.climb == nil || a.climb.number != 6 || a.checkpoint() != 4 || a.training.XP != start {
		t.Fatal("both grids full must preserve the retry")
	}
	if state, err := db.Training(a.cid); err != nil || state != a.training {
		t.Fatal("full grids leaked XP", err, state)
	}
	message("背包和暂存已满")
	holds, err := db.Holdings(a.cid)
	if err != nil {
		t.Fatal(err)
	}
	h := holds[len(holds)-1]
	a.hp = a.maxHP - 1
	drinkHeld(t, n, h, 1, h.Rev)
	if a.hp != a.maxHP || h.Tpl != 2100001 {
		t.Fatal("could not free one slot on the floor", h)
	}
	interact(3)
	if a.climb == nil || a.climb.number != 7 || a.checkpoint() != 7 || a.training.XP != start+16800 {
		t.Fatal("retry after freeing space")
	}
	message("谐音碎片 ×1 已收入背包")
	// Merge the first shard into that same stack to allow one locker grant.
	if _, err := db.ClaimLocker(a.cid, rows[0].Slot, rows[0].IID, rows[0].Rev); err != nil {
		t.Fatal(err)
	}
	towerExit(t, n, 10)
	start = a.training.XP
	db.Hook = func() error { return errors.New("simulated interruption") }
	if n.towerAction(10) == 0 || a.climb == nil || int(a.honours())&towerCrown != 0 || a.training.XP != start {
		t.Fatal("failed transaction advanced the tower")
	}
	db.Hook = nil
	interact(4)
	if a.climb != nil || int(a.honours())&towerCrown == 0 || a.lockerTotal != 48 || a.training.XP != 90076 {
		t.Fatal("missing final reward", a.training, a.lockerTotal)
	}
	message("卫队图样 ×1 已存入背包 → 暂存")
	if code := n.towerAction(12); code != 0 {
		t.Fatal("resume", code)
	}
	towerExit(t, n, 10)
	s.dir.DropConn(n.conn)
	if code := n.towerAction(10); code != contract.CodeOwner || a.checkpoint() != 10 || a.training.XP != 90076 {
		t.Fatal("stale session", code)
	}
}
