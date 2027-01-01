package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func towerCaster(t *testing.T, job int) *nxConn {
	t.Helper()
	_, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	tr, err := db.Train(a.cid, progress.Reward{XP: progress.Total(100)})
	if err != nil {
		t.Fatal(err)
	}
	a.setTraining(tr)
	a.job = job
	a.hunt.Book2 = true
	readyTowerClock(t, n, 1)
	checkTowerClock(t, n, 0)
	a.hp, a.mp = a.maxHP, a.maxMP
	n.noteLocked()
	return n
}

func TestTowerEmberProgress(t *testing.T) {
	n := towerCaster(t, 2)
	a, r := n.act, n.act.climb
	// Select a slot that drops a chart at the fixture's stopped tick.
	// The intervening slots stay dead and never count toward the exit.
	eid := uint32(1)
	for night.Basis(a.cid, eid, 0, "field.chart") >= chartDropBP {
		if eid == 5000 {
			t.Fatal("no chart slot")
		}
		eid++
	}
	for len(r.mobs) < int(eid) {
		r.mobs = append(r.mobs, night.MobActor{})
	}
	r.mobs[0], r.mobs[eid-1] = r.mobs[eid-1], r.mobs[0]
	m := &r.mobs[eid-1]
	a.x, a.y = m.X-1, m.Y
	m.HP, m.Max = 100000, 100000
	attackBoss(t, n, eid, 201)
	leapFrame(t, n, wire.MsgHit)
	if len(a.embers) != 2 {
		t.Fatal("no ember")
	}
	remaining, batch, trained, bag := r.remaining(), a.batch, a.training, a.bagRev
	m.HP = 1
	a.embers[0].at = 0
	n.step()
	if m.HP > 0 || r.remaining() != remaining-1 || trained != a.training || a.hp != a.maxHP {
		t.Fatal(m.HP, r.remaining(), trained, a.training, a.hp, a.maxHP)
	}
	if a.batch != batch+1 {
		t.Fatalf("enemies %d -> %d, bag %d -> %d, snapshots %d", remaining, r.remaining(), bag, a.bagRev, a.batch-batch)
	}
	row := leapFrame(t, n, wire.MsgScene)
	count, ok := u8(row[30])
	if !ok || int(count) != r.remaining() {
		t.Fatal("remaining", count, r.remaining())
	}
	self := leapFrame(t, n, wire.MsgSelf)
	rev, ok := qOf(self, 25)
	if !ok || rev != bag+1 || rev != a.bagRev {
		t.Fatal("chart revision", rev, bag, a.bagRev)
	}
	found := false
	for i := 0; i < 2; i++ {
		cell := leapFrame(t, n, wire.MsgCell)
		tpl, _ := wire.U32(cell[15])
		found = found || tpl == nxstore.FieldChart
	}
	if !found {
		t.Fatal("missing chart cell")
	}
	leapFrame(t, n, wire.MsgEnd)
	leapFrame(t, n, wire.MsgHit)
	a.embers[0].at = 0
	n.step()
	checkTowerClock(t, n, -1)
}

func TestTowerArrowTailProgress(t *testing.T) {
	n := towerCaster(t, 3)
	a, r := n.act, n.act.climb
	for i := range r.mobs {
		r.mobs[i].HP = 0
	}
	m := &r.mobs[0]
	m.HP, m.Max = 100000, 100000
	a.x, a.y = m.X-1, m.Y
	attackBoss(t, n, 1, 302)
	checkTowerClock(t, n, 0)
	if !a.castTrained || len(a.segs) != 2 || r.remaining() != 1 {
		t.Fatal(a.castTrained, len(a.segs), r.remaining())
	}
	before := a.training
	m.HP = 1
	a.segs[0].at = 0
	n.step()
	if r.remaining() != 0 || a.training != before {
		t.Fatal(r.remaining(), a.training, before)
	}
	checkTowerClock(t, n, 0)
	a.segs[0].at = 0
	n.step()
	checkTowerClock(t, n, -1)
}

func TestGreyEmberProgress(t *testing.T) {
	n := fireWorld(t)
	a, m := n.act, &n.s.mobs[0]
	a.hunt = night.Hunt{Beasts: 9, Fangs: 4}
	m.Level = 1
	castFire(t, n)
	batch, tr := a.batch, a.training
	m.HP = 1
	a.embers[0].at = 0
	n.step()
	if m.HP != 0 || !a.hunt.Ready() || tr != a.training {
		t.Fatal(m.HP, a.hunt, tr, a.training)
	}
	if a.batch != batch+1 {
		t.Fatalf("hunt=%+v, snapshots=%d", a.hunt, a.batch-batch)
	}
	row := leapFrame(t, n, wire.MsgSelf)
	kills, _ := wire.U32(row[30])
	fangs, _ := wire.U32(row[31])
	if kills != 10 || fangs != 5 {
		t.Fatal(kills, fangs)
	}
	leapFrame(t, n, wire.MsgEnd)
	leapFrame(t, n, wire.MsgHit)
}

func TestLegacyZeroXPKillReceipt(t *testing.T) {
	n := fireWorld(t)
	for len(n.out) > 0 {
		<-n.out
	}
	n.offered &^= contract.BitTraining | contract.BitLoot
	a, m := n.act, &n.s.mobs[0]
	a.hunt = night.Hunt{Beasts: 9, Fangs: 4}
	m.Level, m.HP = 1, 1
	batch, coins := a.batch, a.coins
	sendFieldAction(t, n, 1, 0)
	if !a.hunt.Ready() || a.coins != coins { // tenth kill grants equipment
		t.Fatal(a.hunt, a.coins, coins)
	}
	if a.batch != batch+1 {
		t.Fatalf("coins %d -> %d, snapshots=%d", coins, a.coins, a.batch-batch)
	}
	if total, ok := qOf(leapFrame(t, n, wire.MsgSelf), 21); !ok || total != a.coins {
		t.Fatal(total, a.coins)
	}
}

func TestTwinEmberReceipt(t *testing.T) {
	for _, paid := range []bool{false, true} {
		n := fireWorld(t)
		a, m := n.act, n.s.mobs
		a.hunt = night.Hunt{Beasts: 8, Fangs: 4}
		m[0].Level, m[1].Level = 1, 1
		wantXP := 0
		if paid {
			m[1].Level = a.level
			wantXP = progress.FieldXP(a.level, m[1].Level, false)
		}
		castFire(t, n)
		a.busyUntil, a.castNext = 0, 0
		attackBoss(t, n, 2, 201)
		leapFrame(t, n, wire.MsgHit)
		if len(a.embers) != 4 {
			t.Fatal(len(a.embers))
		}
		// The second pulse of the first fireball and first pulse of the
		// next fireball can land together at tick 40.
		a.embers = a.embers[1:]
		a.embers[0].at, a.embers[1].at = 0, 0
		m[0].HP, m[1].HP = 1, 1
		batch, tr := a.batch, a.training
		n.step()
		tr.XP += wantXP
		if a.batch != batch+1 || !a.hunt.Ready() || a.training != tr || a.killPending {
			t.Fatal("late receipt", paid, a.batch-batch, a.hunt, a.training, tr, a.killPending)
		}
		row := leapFrame(t, n, wire.MsgSelf)
		if total, ok := wire.U32(row[30]); !ok || total != 10 {
			t.Fatal(total)
		}
		leapFrame(t, n, wire.MsgEnd)
		leapFrame(t, n, wire.MsgHit)
		leapFrame(t, n, wire.MsgHit)
	}
}
