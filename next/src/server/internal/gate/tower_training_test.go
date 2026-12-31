package gate

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func towerNotice(t *testing.T, n *nxConn, contains string) {
	t.Helper()
	for len(n.out) > 0 {
		msg, _, err := wire.Decode(<-n.out)
		if err != nil {
			t.Fatal(err)
		}
		if msg.ID != wire.MsgText {
			continue
		}
		fields, err := wire.Parse(msg.Body)
		if err != nil {
			t.Fatal(err)
		}
		row := wire.FieldMap(fields)
		name, _ := wire.Str(row[5])
		text, _ := wire.Str(row[6])
		if name == "高塔" && strings.Contains(text, contains) {
			return
		}
	}
	t.Fatal("missing tower notice", contains)
}

func hitTowerWave(t *testing.T, n *nxConn, i int) {
	t.Helper()
	a := n.act
	m := &a.climb.mobs[i]
	m.HP = 1
	a.x, a.y = m.X-1, m.Y
	switch i {
	case 0:
		sendFieldAction(t, n, 1, 0)
	case 1:
		a.busyUntil = 0
		attackBoss(t, n, 2, 101)
	case 2:
		// A separate lingering strike must save its heal, but does not
		// train a second skill or create a second experience reward.
		h := n.s.resolveHit(a, m, i, 1000)
		h.ember = true
		n.settleCast(pendSeg{skill: night.Fireball}, []landHit{h}, nil, &killSide{})
	default:
		t.Fatal("unexpected opening wave size", i)
	}
}

// A floor clear can cross an unlock level. Verify the two private
// receipts follow the complete snapshot and match XP and item delivery.
func TestTowerUnlockReceipts(t *testing.T) {
	for _, tc := range []struct {
		floor, level, tpl int
		item              string
		stored, sized     bool
	}{
		{1, 80, 0, "", false, false},
		{3, 80, nxstore.HarmonyShard, "谐音碎片", false, false},
		{3, 80, nxstore.HarmonyShard, "谐音碎片", false, true},
		{10, 140, 2000011, "卫队图样", false, false},
		{10, 140, 2000011, "卫队图样", true, false},
		{10, 140, 2000011, "卫队图样", true, true},
	} {
		t.Run(fmt.Sprintf("floor%d/stored=%t/sized=%t", tc.floor, tc.stored, tc.sized), func(t *testing.T) {
			n, other := heroFieldBagFixture(t, tc.sized)
			a := n.act
			towerExit(t, n, tc.floor)
			if !n.trainField(progress.Reward{XP: (progress.Total(tc.level) - 2) / 2}, nil, nil) || a.level != tc.level-1 {
				t.Fatal("training", a.training)
			}
			for len(n.out) > 0 {
				<-n.out
			}
			if tc.stored {
				fillTowerBag(t, n)
			}
			before := progress.Total(a.level) + a.training.XP
			gain := 2 * progress.TowerXP(a.level, tc.floor, true)
			if code := n.towerAction(10); code != 0 || a.level != tc.level {
				t.Fatal("level crossing", code, a.training)
			}
			saved, err := n.s.dir.Training(a.cid)
			if err != nil || saved.Training != a.training || progress.Total(saved.Training.Level)+saved.Training.XP != before+gain {
				t.Fatal("tower XP", saved, err)
			}
			reward := fmt.Sprintf("第 %d 层首通，经验 +%d。", tc.floor, gain)
			if tc.tpl != 0 {
				reward += checkTowerDelivery(t, n, tc.tpl, tc.item, tc.stored)
			}
			checkTowerUnlockFrames(t, n, other, reward)
		})
	}
}

// At the final exit only the previous floors' 1x1 material stack is
// already in the bag. Use 1x1 rings to fill every remaining cell.
func fillTowerBag(t *testing.T, n *nxConn) {
	t.Helper()
	a := n.act
	holds, err := n.s.dir.Holdings(a.cid)
	if err != nil {
		t.Fatal(err)
	}
	free := 48
	if a.satchel {
		free = 40
	}
	for _, h := range holds {
		if h.Container == nxstore.BoxBag {
			free--
		}
	}
	for range free {
		if _, stored, err := n.s.dir.PickDrop(n.aid, a.cid, n.conn, nxstore.FieldDrop{Tpl: 1061001, Grade: 1}); err != nil || stored {
			t.Fatal("fill bag", stored, err)
		}
	}
}

func checkTowerDelivery(t *testing.T, n *nxConn, tpl int, item string, stored bool) string {
	t.Helper()
	a := n.act
	holds, err := n.s.dir.Holdings(a.cid)
	if err != nil {
		t.Fatal(err)
	}
	locker, _, err := n.s.dir.LockerItems(a.cid)
	if err != nil {
		t.Fatal(err)
	}
	box, dest := nxstore.BoxBag, "已收入背包"
	if stored {
		box, dest = nxstore.BoxLocker, "已存入背包 → 暂存"
	}
	qty := 0
	for _, h := range append(holds, locker...) {
		if h.Tpl == tpl {
			if h.Container != box || h.Bind != nxstore.BindStarter {
				t.Fatal("delivery", h)
			}
			qty += h.Qty
		}
	}
	if qty != 1 {
		t.Fatal("reward count", qty)
	}
	return item + " ×1 " + dest + "。"
}

func checkTowerUnlockFrames(t *testing.T, n, other *nxConn, reward string) {
	t.Helper()
	slot, mask := 5, byte(31)
	if n.act.level == 140 {
		slot, mask = 6, 63
	}
	want := []string{fmt.Sprintf("技能  第%d招已解锁。点击技能格可绑定右键。", slot), "高塔  " + reward}
	seen, ended, count := false, false, 0
	for len(n.out) > 0 {
		frame, _, err := wire.Decode(<-n.out)
		if err != nil {
			t.Fatal(err)
		}
		fields, err := wire.Parse(frame.Body)
		if err != nil {
			t.Fatal(err)
		}
		f := wire.FieldMap(fields)
		switch frame.ID {
		case wire.MsgSelf:
			slots, ok := u8(f[32])
			seen = ok && slots == mask
		case wire.MsgEnd:
			ended = true
		case wire.MsgText:
			cid, ok := qOf(f, 3)
			sender, _ := wire.Str(f[5])
			msg, _ := wire.Str(f[6])
			full := sender + "  " + msg
			if !seen || !ended || !ok || cid != 0 || count >= len(want) || full != want[count] {
				t.Fatal(seen, ended, count, full, want)
			}
			t.Log(full)
			count++
		}
	}
	if count != len(want) || len(other.out) != 0 {
		t.Fatal("private notices", count, len(other.out))
	}
	n.writeSnapshot()
	checkSkillNotice(t, n, mask, "")
}

func TestTowerKillsWaitForExit(t *testing.T) {
	_, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	tr, err := db.Train(a.cid, progress.Reward{XP: progress.Total(101) - 1})
	if err != nil {
		t.Fatal(err)
	}
	a.setTraining(tr)
	a.mapKey = "tower"
	a.changeFloor(0)
	if code := n.towerAction(10); code != 0 {
		t.Fatal(code)
	}
	towerNotice(t, n, "首通更多")
	r := a.climb
	interact := func(want int) {
		t.Helper()
		g := r.goal()
		a.x, a.y = g[0], g[1]
		if code := n.towerAction(10); code != want {
			t.Fatal("goal", g, code, want)
		}
	}
	interact(0)
	if len(r.mobs) != 3 {
		t.Fatal("opening wave", len(r.mobs))
	}
	for r.seal < len(r.floor().Points) {
		interact(0)
	}
	interact(contract.CodeUnmet)
	a.hp = a.maxHP / 4
	n.noteLocked()
	for i := range r.mobs {
		m := &r.mobs[i]
		before := a.hp
		hitTowerWave(t, n, i)
		if m.HP != 0 || a.hp <= before || a.training.XP != tr.XP || a.level != 100 {
			t.Fatal("wave", i, m.HP, a.hp, before, a.training)
		}
		if hp, _, _, _, err := db.Trail(a.cid); err != nil || hp != a.hp {
			t.Fatal("lost heal", i, hp, a.hp, err)
		}
	}
	if a.training.Job != 2 || a.training.Gear != 2 || a.training.Skills[0] != 1 {
		t.Fatal("lost hit practice", a.training)
	}
	before, err := db.TrainingState(a.cid)
	if err != nil || before.Training != a.training {
		t.Fatal(before, err)
	}
	db.Hook = func() error { return errors.New("interrupt non-material exit") }
	interact(contract.CodeClosed)
	db.Hook = nil
	if a.climb != r || a.training != before.Training {
		t.Fatal("failed exit advanced")
	}
	interact(0)
	if a.climb == nil || a.climb.number != 2 || a.level != 101 || a.training.XP != 2909 || a.hp != a.maxHP || a.mp != a.maxMP || a.charRev != before.CharRev+1 || a.training.Job != 2 {
		t.Fatal("level crossing", a.training, a.hp, a.mp, a.charRev)
	}
	towerNotice(t, n, "第 1 层首通，经验 +2910")
	n.hurt(a.maxHP * 10)
	if a.climb != nil || a.zoneKey != "tower.ruins" || a.training.XP != 2909 {
		t.Fatal("defeat rewound clear", a.training)
	}
	towerExit(t, n, 1)
	if code := n.towerAction(10); code != 0 || a.training.XP != 2909+1940 {
		t.Fatal("repeat after defeat", a.training, code)
	}
	towerNotice(t, n, "第 1 层通关，经验 +1940")
}

func TestTowerKeepsWildMilestone(t *testing.T) {
	// Floor kills grant recovery and practice, but never run the field
	// equipment or starter rune tables. The next real field kill must.
	for _, tc := range []struct {
		name   string
		kills  int
		expect []int
	}{
		{"first", 0, []int{1001100, 1042100, nxstore.GemLife}},
		{"first rune", 3, []int{2000033, 2000008}},
		{"second rune", 8, []int{2000034, 2000008}},
		{"hunt", 9, []int{1001100, 1045100}},
		{"greatsword", 39, []int{1021100, 1044100}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db, players := mazeFixture(t)
			n := players[0]
			a := n.act
			tr, err := db.Train(a.cid, progress.Reward{XP: progress.Total(100)})
			if err != nil {
				t.Fatal(err)
			}
			a.setTraining(tr)
			startFangs := min(5, tc.kills/2)
			if err := db.SaveTrail(a.cid, tc.kills, startFangs, 0); err != nil {
				t.Fatal(err)
			}
			n.loadTrail()
			a.mapKey = "tower"
			a.changeFloor(0)
			if code := n.towerAction(10); code != 0 {
				t.Fatal("enter", code)
			}
			r := a.climb
			g := r.goal()
			a.x, a.y = g[0], g[1]
			if code := n.towerAction(10); code != 0 || len(r.mobs) != 3 {
				t.Fatal("wave", code)
			}
			for i := range r.mobs {
				hitTowerWave(t, n, i)
				if r.mobs[i].HP != 0 {
					t.Fatal("missed tower kill", i)
				}
			}
			if code := n.towerAction(11); code != 0 || a.climb != nil {
				t.Fatal("leave", code)
			}
			check := func(kills int) {
				t.Helper()
				_, beasts, fangs, _, err := db.Trail(a.cid)
				if err != nil || beasts != kills || fangs != min(5, kills/2) || beasts != a.hunt.Beasts || fangs != a.hunt.Fangs {
					t.Errorf("want %d field kills, have %d and %d fangs, memory %+v, err %v", kills, beasts, fangs, a.hunt, err)
				}
			}
			check(tc.kills)
			n.relocate(gateLink{"grassland", 24, 32})
			s.mobs = []night.MobActor{leapMob(25, 32)}
			s.mobs[0].HP, s.mobs[0].Level = 1, 100
			a.swing, a.busyUntil = night.Swing{}, 0
			sendFieldAction(t, n, 1, 0)
			if s.mobs[0].HP != 0 {
				t.Fatal("missed field kill")
			}
			check(tc.kills + 1)
			count := map[int]int{}
			for _, d := range s.ground {
				if d.Owner == a.cid && d.MapKey == a.mapKey {
					count[d.Tpl]++
				}
			}
			for _, tpl := range tc.expect {
				if count[tpl] != 1 {
					t.Errorf("field kill %d: want one %d in %v", tc.kills+1, tpl, count)
				}
			}
		})
	}
}

func TestTowerDisconnectReturnsToCamp(t *testing.T) {
	s, db, players := mazeFixture(t)
	n := players[0]
	cid := n.act.cid
	tr, err := db.Train(cid, progress.Reward{XP: progress.Total(100)})
	if err != nil {
		t.Fatal(err)
	}
	n.act.setTraining(tr)
	towerExit(t, n, 5)
	saved := n.act.training
	entry := nxstore.TowerEntry{Occurrence: n.act.climb.occurrence, Floor: 5}
	if saved.XP != 30718 || n.act.checkpoint() != 4 {
		t.Fatal("saved", saved)
	}
	s.dir.DropConn(n.conn)
	n.endPlay(true)
	next := &nxConn{s: s, conn: 42, aid: n.aid, out: make(chan []byte, 2000), offered: contract.SupportedCaps}
	selected, err := s.dir.Select(next.aid, cid, 0, false, next.conn)
	if err != nil || selected.Code != contract.CodeBusy {
		t.Fatal("expected the existing reconnect reservation", selected, err)
	}
	selected, err = s.dir.Select(next.aid, cid, 0, true, next.conn)
	if err != nil || !selected.OK {
		t.Fatal(selected, err)
	}
	next.beginPlay(selected)
	next.mu.Lock()
	next.stopTickLocked()
	next.mu.Unlock()
	a := next.act
	if a == nil || a.climb != nil || a.zoneKey != "tower.ruins" || a.x != 48 || a.y != 32 || a.training != saved || a.checkpoint() != 4 {
		t.Fatal("did not return to camp")
	}
	if code := next.towerAction(12); code != 0 || a.climb.number != 4 || a.training != saved {
		t.Fatal("resume", code, a.training)
	}
	if _, err := s.dir.ClearTower(n.aid, cid, n.conn, entry); err != nxstore.ErrOwner {
		t.Fatal("old connection", err)
	}
	if _, err := s.dir.ClearTower(next.aid, cid, next.conn, entry); err != nxstore.ErrRevision {
		t.Fatal("old occurrence", err)
	}
	towerExit(t, next, 5)
	if a.training.XP != saved.XP+4240 {
		t.Fatal("replayed first clear", a.training)
	}
	if code := next.towerAction(10); code != 0 || a.training.XP != saved.XP+4240+8720 {
		t.Fatal("new clear", code, a.training)
	}
	rows, err := db.Holdings(cid)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, h := range rows {
		if h.Tpl == nxstore.HarmonyShard {
			count += h.Qty
		}
	}
	if count != 1 {
		t.Fatal("replayed shard", count)
	}
}
