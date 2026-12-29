package gate

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/directory"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/sim"
	"reliquia/server/internal/wire"
)

func TestMazeCalendarAndLoot(t *testing.T) {
	mon := time.Date(2026, 12, 21, 0, 0, 0, 0, worldTime)
	if deadline(mon.Add(-time.Second).UTC(), true) != mon.Unix() || deadline(mon.UTC(), true) != mon.AddDate(0, 0, 7).Unix() || deadline(mon.UTC(), false) != mon.AddDate(0, 0, 1).Unix() {
		t.Fatal("calendar boundary")
	}
	for _, test := range []struct{ n, second, depth, tpl int }{{0, 0, 0, 0}, {1999, 6999, 0, 0}, {0, 7000, 1, 0}, {0, 9999, 10, 0}, {2000, 0, 0, 1001005}, {4000, 0, 0, nxstore.GemLife}, {6000, 0, 0, 2000031}, {8000, 0, 0, nxstore.GoldCoin}} {
		vals := []int{test.n, test.second, max(0, test.depth-1)}
		a := actor{job: 1, level: 5}
		r := a.rollDig(nxstore.Holding{IID: 123}, 5, mon, func(limit int) int {
			if len(vals) == 0 {
				return 0
			}
			v := vals[0]
			vals = vals[1:]
			return v % limit
		})
		if r.Tpl != test.tpl || len(r.Event.Plan) != test.depth || r.Tpl == 0 && (r.Event.ID != 123 || r.Event.Expires != deadline(mon, test.depth > 0)) {
			t.Fatal(test, r)
		}
	}
}

func TestMazeLayoutsAndCharts(t *testing.T) {
	s := &NxServer{pack: atlasPack(t)}
	for _, z := range s.pack.Zones {
		p, ok := s.digSite(z.Key)
		if ok != night.OpenHunt(z.Key) {
			t.Fatalf("%s -> %+v", z.Key, p)
		}
		if !ok {
			continue
		}
		if z.Key != zoneAt(p.Map, p.X, p.Y) || campAt(p.Map, p.X, p.Y) {
			t.Fatal(z, p)
		}
		for dx := -1; dx <= 1; dx++ {
			for dy := -1; dy <= 1; dy++ {
				if !s.walkable(p.Map, p.X+dx, p.Y+dy) {
					t.Fatal("blocked", p)
				}
			}
		}
	}
	e := &mazeEvent{MazeEvent: nxstore.MazeEvent{ID: 17, Plan: "0123456789"}}
	for f := 1; f <= 10; f++ {
		key := e.key(f)
		start := len(s.mobs)
		s.spawnFloor(e, f)
		s.spawnFloor(e, f)
		if len(s.mobs) != start+10 {
			t.Fatal("duplicate spawns", f, len(s.mobs))
		}
		for _, m := range s.mobs[start:] {
			if _, ok := route(s.terrain(key), 6, 6, m.X, m.Y, key); !ok || m.Level != mazeLevel(f) || m.Zone != zoneAt(key, m.X, m.Y) {
				t.Fatal(f, m)
			}
		}
		if s.walkable(key, 0, 0) || !s.walkable(key, 58, 42) {
			t.Fatal(f)
		}
	}
}

func mazeFixture(t *testing.T) (*NxServer, *nxstore.DB, []*nxConn) {
	t.Helper()
	return mazePartyFixture(t, 2)
}

func mazePartyFixture(t *testing.T, count int) (*NxServer, *nxstore.DB, []*nxConn) {
	t.Helper()
	root := t.TempDir()
	if err := nxstore.Init(root, "next"); err != nil {
		t.Fatal(err)
	}
	db, err := nxstore.Open(root, "next")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s := &NxServer{pack: atlasPack(t), cap: new(sim.Capital), dir: directory.New(db), parties: newCityParties(), conns: map[uint64]*nxConn{}}
	s.primeMobs()
	if err = s.restoreEvents(time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	var players []*nxConn
	for i := 1; i <= count; i++ {
		name := fmt.Sprintf("hunter%d", i)
		acc, err := db.Register(name, nxstore.HashPass("local"))
		if err != nil {
			t.Fatal(err)
		}
		op := make([]byte, 16)
		op[0] = byte(i)
		who, err := db.CreatePerson(acc.AID, op, op, nxstore.Person{MapKey: "grassland", Name: name, Level: 1, Track: 1, Job: 1, Sex: 1, Look: 1}, 1001001, 1)
		if err != nil {
			t.Fatal(err)
		}
		out, err := s.dir.Select(acc.AID, who.CID, 0, false, uint64(i))
		if err != nil || !out.OK {
			t.Fatal(out, err)
		}
		a := &actor{scene: out.Scene, cid: who.CID, job: 1, sex: 1, name: name, mapKey: "grassland", zoneKey: "grassland.farm", x: 30, y: 32, hp: 500, maxHP: 500, level: 10}
		n := &nxConn{s: s, act: a, aid: acc.AID, conn: uint64(i), offered: contract.SupportedCaps, out: make(chan []byte, 2000)}
		s.conns[n.conn] = n
		players = append(players, n)
	}
	return s, db, players
}

func TestMazeWebMovement(t *testing.T) {
	s, _, players := mazeFixture(t)
	n := players[0]
	a := n.act
	site := nxstore.DigSite{Map: a.mapKey, X: a.x, Y: a.y}
	s.installEvent(nxstore.MazeEvent{ID: 101, Site: site, Plan: "11", Expires: deadline(time.Now(), true)})
	if code := n.mazeAction(13); code != 0 {
		t.Fatal("entry", code)
	}
	e := s.mazes[a.maze.ID]
	var spider *night.MobActor
	for _, i := range e.slots {
		if s.mobs[i].Tactic == night.Web {
			spider = &s.mobs[i]
			break
		}
	}
	if spider == nil {
		t.Fatal("missing swamp spider")
	}
	a.x, a.y = spider.X-2, spider.Y
	s.stepMobs()
	if spider.Wind == 0 || s.moveRate(a) != stepMilli {
		t.Fatal("should be free to dodge during the tell")
	}
	for remaining := spider.Wind; remaining > 0; remaining-- {
		s.stepMobs()
	}
	if !spider.Webbed(a.x, a.y) {
		t.Fatal("missing web")
	}
	if got := s.moveRate(a); got != stepMilli/2 {
		t.Fatalf("running in a maze web got %d want %d", got, stepMilli/2)
	}
	a.walking = true
	if got := s.moveRate(a); got != walkMilli/2 {
		t.Fatalf("walking in a maze web got %d want %d", got, walkMilli/2)
	}
	a.walking = false
	dest := a.x + 1
	a.path = []moveStep{{x: dest, y: a.y, cost: cellMilli}}
	for i := 1; i < 2*cellMilli/stepMilli; i++ {
		n.step()
		if a.x != dest-1 {
			t.Fatal("moved too soon", i)
		}
	}
	n.step()
	if a.x != dest || a.stepTicks != 2*cellMilli/stepMilli {
		t.Fatal("wrong web step", a.x, a.stepTicks)
	}
	// A different floor or event can have the same layout and coordinates.
	other := &mazeEvent{MazeEvent: nxstore.MazeEvent{ID: 102, Plan: "1"}}
	for _, test := range []struct {
		event *mazeEvent
		floor int
	}{{e, 2}, {other, 1}} {
		key := test.event.key(test.floor)
		visitor := actor{maze: mazeVisit{ID: test.event.ID, Floor: test.floor}, mapKey: key, zoneKey: zoneAt(key, a.x, a.y), x: a.x, y: a.y}
		if s.moveRate(&visitor) != stepMilli {
			t.Fatal("web crossed a floor or event")
		}
	}
	spider.AimX, spider.AimY = mazeStartX+3, mazeStartY
	a.x, a.y = mazeStartX+2, mazeStartY
	if !spider.Webbed(a.x, a.y) || s.moveRate(a) != stepMilli {
		t.Fatal("safe tile slowed")
	}
	a.x++
	if s.moveRate(a) != stepMilli/2 {
		t.Fatal("unprotected tile not slowed")
	}
	spider.Hurt(0, spider.HP)
	if s.moveRate(a) != stepMilli {
		t.Fatal("web survived its caster")
	}
}

func TestMazeSharedProgressAndReturn(t *testing.T) {
	s, db, players := mazeFixture(t)
	a, b := players[0], players[1]
	p := nxstore.DigSite{Map: "grassland", X: 30, Y: 32}
	if _, err := db.GiveChart(a.act.cid, p); err != nil {
		t.Fatal(err)
	}
	holds, _ := db.Holdings(a.act.cid)
	h := holds[len(holds)-1]
	e := nxstore.MazeEvent{ID: h.IID, Plan: "07", Site: p, Expires: deadline(time.Now(), true)}
	if _, _, err := db.Dig(a.act.cid, h, nxstore.DigReward{Event: e}); err != nil {
		t.Fatal(err)
	}
	if err := s.restoreEvents(time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	for _, n := range players {
		if n.mazeAction(13) != 0 || n.act.maze.Floor != 1 {
			t.Fatal("entry")
		}
		n.act.x, n.act.y = 58, 42
		if n.mazeAction(13) != contract.CodeUnmet {
			t.Fatal("skipped boss")
		}
	}
	kill := func(n *nxConn) {
		t.Helper()
		i := len(s.mobs) - 1
		m := &s.mobs[i]
		if m.Zone != n.act.zoneKey || !m.Elite || m.HP == 0 {
			t.Fatal(m)
		}
		m.HP = 1
		_, _, killed, _, _, _, _ := s.strike(n.act, night.B, 5000, false, uint32(i+1))
		if !killed {
			t.Fatal("not killed", m)
		}
	}
	kill(a)
	s.stepMobs()
	if s.mobs[len(s.mobs)-1].HP != 0 {
		t.Fatal("floor boss respawned")
	}
	b.syncMaze()
	fs, _ := wire.Parse(sceneBody(b, b.act, 0))
	fields := wire.FieldMap(fs)
	mask, _ := wire.Str(fields[38])
	if state, _ := u8(fields[39]); state != 1 || len(mask) != 192 {
		t.Fatal(state, len(mask))
	}
	// A fresh server sees the same floor cleared.
	restored := &NxServer{dir: s.dir, pack: s.pack}
	if err := restored.restoreEvents(time.Now().Unix()); err != nil || restored.mazes[e.ID].Cleared != 1 {
		t.Fatal(err)
	}
	if b.mazeAction(13) != 0 || b.act.maze.Floor != 2 {
		t.Fatal("party gate")
	}
	b.act.x, b.act.y = 58, 42
	if b.mazeAction(13) != contract.CodeUnmet {
		t.Fatal("early lord")
	}
	kill(b)
	if b.mazeAction(13) != 0 || b.mazeAction(13) != contract.CodeClaimed {
		t.Fatal("lord challenge")
	}
	// The other visitor is still looting floor one when the lord falls.
	coin := s.spawnGround(groundItem{Coin: 75, Owner: a.act.cid, MapKey: a.act.mapKey, X: 58, Y: 42}, 0)
	chart := s.spawnGround(groundItem{Tpl: nxstore.FieldChart, Site: p, Bind: 1, Party: 7,
		Owner: b.act.cid, MapKey: b.act.mapKey, X: 58, Y: 42}, 0)
	lord, firstRoom := uint32(len(s.mobs)), uint32(s.mazes[e.ID].slots[0]+1)
	kill(b)
	b.payKill(landHit{elite: true, level: mazeLevel(2) + 10, eid: lord, mx: 58, my: 42})
	// Damage and reward delivery are separate. A pending kill in another
	// room may resolve its payout after the lord has already closed it.
	a.payKill(landHit{elite: false, level: mazeLevel(1), eid: firstRoom, mx: 58, my: 42})
	for _, it := range s.ground {
		if it.MapKey != p.Map || it.X != p.X || it.Y != p.Y {
			t.Fatalf("loot stranded on closed floor %+v", it)
		}
	}
	for _, n := range players {
		n.writeSnapshot()
		if !n.syncMaze() || n.act.mapKey != p.Map || n.act.x != p.X || n.act.y != p.Y || n.mazeAction(13) == 0 {
			t.Fatal("lost visitor or lingering portal")
		}
		person, err := db.Person(n.act.cid)
		if err != nil || person.MapKey != p.Map || person.X != p.X || person.Y != p.Y {
			t.Fatal(person, err)
		}
	}
	if events, err := db.MazeEvents(time.Now().Unix()); err != nil || len(events) != 0 || len(s.mazes) != 0 {
		t.Fatal(events, err)
	}
	if _, code := s.takeGround(coin.ID, coin.Rev, a.act.cid, 0, p.Map, p.X, p.Y, 1); code != contract.CodeRevision {
		t.Fatal("stale pickup succeeded", code)
	}
	coin.Rev++
	chart.Rev++
	for _, item := range []groundItem{coin, chart} {
		item.MapKey, item.X, item.Y = p.Map, p.X, p.Y
		got, code := s.takeGround(item.ID, item.Rev, item.Owner, 0, p.Map, p.X, p.Y, groundLifeTick-1)
		if code != 0 || got != item {
			t.Fatal("closed floor changed item contents, ownership or timers", got, code)
		}
	}
}

func TestMazeCollapseAndExpiry(t *testing.T) {
	// Use one future week so entry passes the live clock check. On Sunday
	// the roaming boss and the maze are retired in the very same tick.
	monday := time.Unix(deadline(time.Now(), true), 0).In(worldTime)
	t.Run("separate", func(t *testing.T) { checkMazeExpiry(t, monday, false) })
	t.Run("sunday", func(t *testing.T) { checkMazeExpiry(t, monday.AddDate(0, 0, 6), true) })
}

func checkMazeExpiry(t *testing.T, start time.Time, simultaneous bool) {
	daily, weekly := deadline(start, false), deadline(start, true)
	if daily > weekly || (daily == weekly) != simultaneous {
		t.Fatalf("unexpected reset boundary: daily=%d weekly=%d", daily, weekly)
	}
	s, db, players := mazeFixture(t)
	n := players[0]
	for _, plan := range []string{"", "4"} {
		site := nxstore.DigSite{Map: "grassland", X: 30, Y: 32}
		if _, err := db.GiveChart(n.act.cid, site); err != nil {
			t.Fatal(err)
		}
		rows, _ := db.Holdings(n.act.cid)
		h := rows[len(rows)-1]
		e := nxstore.MazeEvent{ID: h.IID, Plan: plan, Site: site, Expires: deadline(start, plan != "")}
		if _, _, err := db.Dig(n.act.cid, h, nxstore.DigReward{Event: e}); err != nil {
			t.Fatal(err)
		}
		s.installEvent(e)
	}
	boss := len(s.mobs) - 1
	m := s.mobs[boss]
	if !m.Elite || m.Level != 10 || m.Zone != "grassland.farm" || !strings.HasPrefix(m.Name, "愤怒的") {
		t.Fatal(m)
	}
	if n.mazeAction(13) != 0 {
		t.Fatal("enter")
	}
	item := s.spawnGround(groundItem{Tpl: 2000004, Owner: n.act.cid, MapKey: n.act.mapKey}, 0)
	s.expireEvents(daily - 1)
	if s.mobs[boss].HP <= 0 || len(s.mazes) != 2 {
		t.Fatal("event retired before daily reset")
	}
	s.expireEvents(daily)
	if s.mobs[boss].HP > 0 {
		t.Fatal("late roaming boss")
	}
	if !simultaneous {
		s.expireEvents(weekly - 1)
		if len(s.mazes) != 1 || len(s.ground) != 1 || s.ground[0] != item {
			t.Fatal("daily reset moved loot or retired the weekly maze early")
		}
		s.expireEvents(weekly)
	}
	if !n.syncMaze() || len(s.mazes) > 0 {
		t.Fatal("weekly cleanup")
	}
	if len(s.ground) != 1 || s.ground[0].MapKey != n.act.mapKey || s.ground[0].Until != item.Until {
		t.Fatal("unclaimed items lost or refreshed on expiry", s.ground)
	}
}

func TestMazeCloseWhileLootLands(t *testing.T) {
	site := nxstore.DigSite{Map: "grassland", X: 30, Y: 32}
	for i := 0; i < 64; i++ {
		e := &mazeEvent{MazeEvent: nxstore.MazeEvent{ID: 1, Plan: "1", Site: site}}
		s := &NxServer{mazes: map[int64]*mazeEvent{1: e}}
		n := &nxConn{s: s, act: &actor{maze: mazeVisit{1, site, 1}}}
		start, done := make(chan struct{}), make(chan struct{})
		go func() {
			<-start
			s.fieldMu.Lock()
			s.retire(e, 0)
			s.fieldMu.Unlock()
			close(done)
		}()
		close(start)
		n.placeLoot(groundItem{MapKey: e.key(1), Coin: 10}, 11)
		<-done
		if len(s.ground) != 1 || s.ground[0].MapKey != site.Map || s.ground[0].Land != 11 || s.ground[0].Until != 11+groundLifeTick {
			t.Fatal("maze closure lost or duplicated payout", s.ground)
		}
	}
}

func TestMazeCloseDuringPickup(t *testing.T) {
	s, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	p := nxstore.DigSite{Map: a.mapKey, X: a.x, Y: a.y}
	s.installEvent(nxstore.MazeEvent{ID: 1, Site: p, Plan: "1", Expires: deadline(time.Now(), true)})
	s.installEvent(nxstore.MazeEvent{ID: 2, Site: p, Plan: "1", Expires: deadline(time.Now(), true)})
	if n.mazeAction(13) != 0 {
		t.Fatal("entry")
	}
	e := s.mazes[a.maze.ID]
	other := s.mazes[3-e.ID]
	unrelated := s.spawnGround(groundItem{Tpl: 2000004, Owner: a.cid, MapKey: other.key(1)}, 0)
	drop := s.spawnGround(groundItem{Tpl: 1001001, Grade: 5, Plus: 7, Owner: a.cid, MapKey: a.mapKey, X: a.x, Y: a.y}, 0)
	db.Hook = func() error {
		// The drop is no longer on the ground; close between removal and rollback.
		s.retire(e, 0)
		return errors.New("interrupted pickup")
	}
	n.onPick(pickRequest(t, a, drop))
	db.Hook = nil
	if !n.syncMaze() || len(s.ground) != 2 || s.ground[0] != unrelated {
		t.Fatal("unrelated maze affected", s.ground)
	}
	drop.MapKey, drop.X, drop.Y, drop.Rev = p.Map, p.X, p.Y, drop.Rev+1
	if s.ground[1] != drop {
		t.Fatal("rollback returned to missing floor", s.ground[1])
	}
	body := pickRequest(t, a, drop)
	n.onPick(body)
	n.onPick(body)
	rows, err := db.Holdings(a.cid)
	if err != nil || len(rows) != 2 || len(s.ground) != 1 || s.ground[0] != unrelated {
		t.Fatal("rescue pickup missing or duplicated", rows, s.ground, err)
	}
}

func TestMazeDropPickupAndUse(t *testing.T) {
	s, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	var side killSide
	for eid := uint32(1); eid <= 5000 && len(side.drops) == 0; eid++ {
		n.dropChart(eid, 0, a.x, a.y, &side)
	}
	if len(side.drops) != 1 || side.drops[0].Tpl != nxstore.FieldChart {
		t.Fatal(side)
	}
	drop := side.drops[0]
	var p wire.Builder
	p.U32(1, a.scene)
	_ = p.Str(2, "pick")
	p.Q(3, 1)
	p.Q(5, 1)
	p.U32(7, 0)
	p.Q(8, drop.ID)
	p.Q(10, drop.Rev)
	body, _ := p.Bytes()
	n.onPick(body)
	rows, err := db.Holdings(a.cid)
	if err != nil || len(s.ground) != 0 {
		t.Fatal(rows, err)
	}
	h := rows[len(rows)-1]
	if h.Site.Map != "grassland" || h.Site != drop.Site || h.Tpl != nxstore.FieldChart {
		t.Fatal(h)
	}
	var use wire.Builder
	use.U32(1, a.scene)
	_ = use.Str(2, "item")
	use.Q(3, 1)
	use.Q(5, 1)
	use.U8(7, 16)
	use.Q(8, h.IID)
	use.Q(10, h.Rev)
	use.U32(12, 1)
	use.Q(13, nxstore.BoxBag)
	use.U32(15, uint32(h.Slot))
	use.Q(16, 0)
	use.U8(18, 0)
	use.Q(19, 0)
	use.U32(21, 0)
	use.Q(22, 0)
	body, _ = use.Bytes()
	a.x, a.y = h.Site.X+1, h.Site.Y
	n.onItem(body)
	if _, ok := n.holding(h.IID); !ok {
		t.Fatal("adjacent tile consumed map")
	}
	a.x = h.Site.X
	n.onItem(body)
	if _, ok := n.holding(h.IID); ok {
		t.Fatal("dig did not consume map")
	}
	rev := a.bagRev
	n.onItem(body)
	if rev != a.bagRev {
		t.Fatal("replayed dig")
	}
}

func TestMazeCrowdedBossView(t *testing.T) {
	s := &NxServer{pack: atlasPack(t), mazes: map[int64]*mazeEvent{}}
	s.primeMobs()
	for i := 0; i < 18; i++ {
		s.installEvent(nxstore.MazeEvent{ID: int64(i + 1), Site: nxstore.DigSite{Map: "wasteland", X: 794 + i, Y: 32}})
	}
	s.freezeMobsLocked()
	const zone = "wasteland.throne"
	v := s.views[zone]
	if v.fits() {
		t.Fatal("expected crowded zone")
	}
	page := v.nearby(811, 32)
	last := fmt.Sprintf("%d,", len(s.mobs))
	if len(page.rows) == 0 || len(page.rows) > 16 || !strings.HasPrefix(page.rows[len(page.rows)-1], last) {
		t.Fatal(page.rows)
	}
	if _, err := page.project(1, zone, true, true); err != nil {
		t.Fatal(err)
	}
}

func TestMazeFullBagKeepsCoordinates(t *testing.T) {
	s, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	site := nxstore.DigSite{Map: "grassland", X: 30, Y: 32}
	for i := 0; i < 2; i++ {
		if _, err := db.GiveChart(a.cid, site); err != nil {
			t.Fatal(err)
		}
	}
	for i := 2; i < 48; i++ {
		if _, err := db.Give(a.cid, 1001001); err != nil {
			t.Fatal(err)
		}
	}
	a.climb = &towerRun{number: 1}
	var side killSide
	for eid := uint32(1); eid <= 5000; eid++ {
		if night.Basis(a.cid, eid, 0, "field.chart") < chartDropBP {
			n.dropChart(eid, 0, a.x, a.y, &side)
			break
		}
	}
	a.climb = nil
	list := func() []nxstore.Holding {
		t.Helper()
		items, _, err := s.dir.LockerItems(a.cid)
		if err != nil {
			t.Fatal(err)
		}
		return items
	}
	locker := list()
	if len(locker) != 1 || locker[0].Site.Map != "elfwood" {
		t.Fatal(locker)
	}
	holds, _ := db.Holdings(a.cid)
	var charts []nxstore.Holding
	for _, it := range holds {
		if it.Tpl == nxstore.FieldChart {
			charts = append(charts, it)
		}
	}
	// A full bag can still exchange its map for a non-stackable reward.
	if _, _, err := db.Dig(a.cid, charts[0], nxstore.DigReward{Tpl: 1001001, Grade: 3}); err != nil {
		t.Fatal(err)
	}
	n.claimLocker(nxstore.BoxLocker, locker[0].Slot, locker[0].IID, locker[0].Rev)
	if len(list()) != 1 {
		t.Fatal("failed claim lost chart")
	}
	h := charts[1]
	e := nxstore.MazeEvent{ID: h.IID, Site: h.Site, Plan: "4", Expires: deadline(time.Now(), true)}
	if _, _, err := db.Dig(a.cid, h, nxstore.DigReward{Event: e}); err != nil {
		t.Fatal(err)
	}
	n.claimLocker(nxstore.BoxLocker, locker[0].Slot, locker[0].IID, locker[0].Rev)
	chart, ok := n.holding(locker[0].IID)
	if !ok || len(list()) != 0 || chart.Container != nxstore.BoxBag || chart.Site != locker[0].Site || chart.Rev != locker[0].Rev+1 {
		t.Fatal("chart not restored from locker", chart)
	}
}
