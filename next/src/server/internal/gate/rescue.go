package gate

import (
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

// City IDs are stable save-format keys, not indices into a dynamic map list.
var rescueRoutes = [...]struct{ town, field string }{
	{}, {"royalia", "grassland"}, {"sylvan", "greenmarch"}, {"arcana", "shadowmoor"},
}

const (
	rescuePeriod           = 3600
	rescueStep             = 15
	portalDuration         = 5 * 60
	rescueMinY, rescueMaxY = 3, 60 // leave one row for the leading guard
	guildID                = 1
	guildName              = "冒险者公会"
)

var captives = [...]string{"女骑士", "精灵", "女法师"}
var rescueFields = [...]string{"阿尔戈斯平原", "荆棘林地", "暮影荒原"}

// Reserve a straight lane to the last walkable row. The elite leads,
// two guards flank the cart and the fourth brings up the rear.
var guardOffsets = [...][2]int{{0, 1}, {-1, 0}, {1, 0}, {0, -1}}

type rescueWorld struct {
	first              int // zero-based index in the public mob slice
	current, published nxstore.RescueRound
	revision           uint32
	seconds            [3]uint32
	retryAt            int64
}

type rescueViewer struct {
	subscribed, pending, dialogue bool
	offers                        [3]nxstore.RescueOffer
	round                         int64
	phases                        [3]int
	serial                        uint32
	giftsSeen                     [3]int64
	revision                      uint32
	lastBag, retryAt              int64
}

func (s *NxServer) rescueSpot(key string) (int, int, bool) {
	g := s.terrain(key)
	if g == nil {
		return 0, 0, false
	}
	// Give the treasure stone (y=30..34) and cache (x<=13) five cells
	// of separation, so their two-cell interaction ranges never overlap.
	for _, n := range rand.Perm(18 * 16) {
		x, y := 18+n%18, 18+n/18
		if y > 25 {
			y += 13
		}
		dy := 1
		if y < 32 {
			dy = -1
		}
		open := true
		for row := y; row >= rescueMinY && row <= rescueMaxY; row += dy {
			if !s.rescueAreaOpen(key, x, row) {
				open = false
				break
			}
		}
		if !open {
			continue
		}
		if _, ok := route(g, 8, 32, x, y, key); ok {
			return x, y, true
		}
	}
	return 0, 0, false
}

func (s *NxServer) rescueAreaOpen(key string, x, y int) bool {
	for _, site := range sites {
		if site.toMap == key && cheb(x, y, site.toX, site.toY) <= 4 {
			return false
		}
	}
	for dx := -1; dx <= 1; dx++ {
		for dy := -1; dy <= 1; dy++ {
			if !s.walkable(key, x+dx, y+dy) || campAt(key, x+dx, y+dy) {
				return false
			}
		}
	}
	return true
}

func rescueBoard(a *actor) byte {
	if a.layer != 0 || cheb(a.x, a.y, boardX, boardY) > 2 {
		return 0
	}
	for id, route := range rescueRoutes {
		if id != 0 && a.mapKey == route.town {
			return byte(id)
		}
	}
	return 0
}

func guard(i, j int, c nxstore.Convoy) night.MobActor {
	offset := guardOffsets[j]
	x, y := c.X+offset[0], c.Y+c.Direction*offset[1]
	name, level := "狱卒", 3
	if j == 0 {
		name, level = "押送官", 5
	}
	return night.Encounter(zoneAt(rescueRoutes[i+1].field, x, y), name, 'M', level, j, j == 0, x, y)
}

func (s *NxServer) newRescue(start int64) (nxstore.RescueRound, error) {
	r := nxstore.RescueRound{Started: start}
	for i := range r.Cars {
		field := rescueRoutes[i+1].field
		x, y, ok := s.rescueSpot(field)
		if !ok {
			return r, fmt.Errorf("救援路线不可达 %s", field)
		}
		c := nxstore.Convoy{X: x, Y: y, StartY: y, Direction: 1, Phase: nxstore.RescueMoving}
		if y < 32 {
			c.Direction = -1
		}
		for j := range c.HP {
			c.HP[j] = guard(i, j, c).Max
		}
		r.Cars[i] = c
	}
	return r, nil
}

func (s *NxServer) installRescue(r nxstore.RescueRound) {
	w := &s.rescue
	w.current = r
	for i, c := range r.Cars {
		for j, hp := range c.HP {
			k := w.first + i*len(guardOffsets) + j
			m := guard(i, j, c)
			m.HP = hp
			s.mobs[k] = m
			delete(s.windTarget, k)
			s.clearEncounter(k)
		}
	}
}

func (s *NxServer) initRescue(now int64) error {
	r, err := s.dir.LoadRescue()
	if err != nil {
		return err
	}
	if r.Started == 0 || now >= r.Started+rescuePeriod {
		start := now
		if r.Started > 0 {
			start -= (now - r.Started) % rescuePeriod
		}
		if r, err = s.newRescue(start); err != nil {
			return err
		}
	}
	s.rescue.first = len(s.mobs)
	s.mobs = append(s.mobs, make([]night.MobActor, len(r.Cars)*len(guardOffsets))...)
	s.installRescue(r)
	s.advanceRescue(now, nil)
	if err = s.dir.SaveRescue(s.rescue.current); err != nil {
		return err
	}
	s.rescue.published = s.rescue.current
	s.rescue.seconds = portalSeconds(s.rescue.published, now)
	s.rescue.revision = 1
	s.freezeMobsLocked()
	return nil
}

func (w *rescueWorld) convoy(index int) (*nxstore.Convoy, int) {
	n := index - w.first
	if w.current.Started == 0 || n < 0 || n >= len(w.current.Cars)*len(guardOffsets) {
		return nil, 0
	}
	return &w.current.Cars[n/len(guardOffsets)], n % len(guardOffsets)
}

// Called at impact under fieldMu for both point and area attacks. Record the
// actual killer before another hit or the next world tick can see the death.
func (s *NxServer) rescueHit(a *actor, index, damage int) {
	if a.climb != nil || damage <= 0 {
		return
	}
	c, slot := s.rescue.convoy(index)
	if c == nil {
		return
	}
	if c.Phase == nxstore.RescueMoving {
		c.Phase = nxstore.RescueStopped
	}
	c.HP[slot] = s.mobs[index].HP
	if c.HP[slot] == 0 {
		c.Killers[slot] = a.cid
		if c.HP == [4]int{} {
			c.Phase = nxstore.RescueWaiting
			c.TeleportAt = 0
			c.Gift = nxstore.DigSite{}
		}
	}
}

// The server's wall clock advances empty maps too, including time offline.
// An intercepted convoy never resumes marching or respawns fallen guards.
func (s *NxServer) advanceRescue(now int64, snaps []mobSnap) {
	w := &s.rescue
	r := &w.current
	if r.Started == 0 {
		return
	}
	if now >= r.Started+rescuePeriod && *r == w.published && now >= w.retryAt {
		next, err := s.newRescue(now - (now-r.Started)%rescuePeriod)
		if err != nil {
			log.Print(err)
			w.retryAt = now + 5
			return
		}
		s.installRescue(next)
	}
	for i := range r.Cars {
		c := &r.Cars[i]
		if c.Phase != nxstore.RescueMoving && c.Phase != nxstore.RescuePortal {
			continue
		}
		first := w.first + i*len(guardOffsets)
		if c.Phase == nxstore.RescueMoving {
			s.moveConvoy(c, first, snaps, now, r.Started)
		}
		if c.Phase == nxstore.RescuePortal && now >= c.TeleportAt {
			c.Phase = nxstore.RescueLost
			c.X, c.Y, c.TeleportAt = 0, 0, 0
			c.HP = [4]int{}
			for j := range c.HP {
				s.mobs[first+j].HP = 0
				s.clearEncounter(first + j)
				delete(s.windTarget, first+j)
			}
		}
	}
}

func (s *NxServer) moveConvoy(c *nxstore.Convoy, first int, snaps []mobSnap, now, started int64) {
	for _, sn := range snaps {
		if !sn.safe && sn.zone == s.mobs[first].Zone && cheb(sn.x, sn.y, c.X, c.Y) <= 2 {
			c.Phase = nxstore.RescueStopped
			return
		}
	}
	edge := rescueMaxY
	if c.Direction < 0 {
		edge = rescueMinY
	}
	arrival := started + int64((edge-c.StartY)*c.Direction*rescueStep)
	y := c.StartY + c.Direction*int(max(0, now-started)/rescueStep)
	if now >= arrival {
		// Derive from the scheduled arrival, even when a restart skipped it.
		y = edge
		c.Phase = nxstore.RescuePortal
		c.TeleportAt = arrival + portalDuration
	}
	if y == c.Y {
		return
	}
	c.Y = y
	for j := range c.HP {
		m := &s.mobs[first+j]
		m.Y = c.Y + c.Direction*guardOffsets[j][1]
		m.BornY, m.HomeY = m.Y, m.Y
	}
}

func portalSeconds(r nxstore.RescueRound, now int64) (seconds [3]uint32) {
	for i, c := range r.Cars {
		if c.Phase == nxstore.RescuePortal {
			seconds[i] = uint32(min(portalDuration, max(0, c.TeleportAt-now)))
		}
	}
	return seconds
}

func rescueCall(r nxstore.RescueRound) string {
	var calls []string
	for i, c := range r.Cars {
		if c.Phase == nxstore.RescueMoving || c.Phase == nxstore.RescueStopped || c.Phase == nxstore.RescuePortal {
			name := captives[i]
			if c.Phase == nxstore.RescuePortal {
				name += "(阵)"
			}
			calls = append(calls, fmt.Sprintf("%s(%d,%d)%s", rescueFields[i], c.X, c.Y, name))
		}
	}
	if len(calls) == 0 {
		return ""
	}
	return "速来截车！" + strings.Join(calls, "、") + "。清场后与获救者交谈，领取本职稀有武器。"
}

// Only the world loop publishes. No database access or socket writes under
// fieldMu. Never roll over a round with undelivered save changes.
func (s *NxServer) publishRescue(r nxstore.RescueRound, now int64) {
	w := &s.rescue
	seconds := portalSeconds(r, now)
	if r == w.published {
		// Update all subscribers once per second without a database write.
		if seconds != w.seconds {
			s.fieldMu.Lock()
			w.seconds = seconds
			w.revision++
			s.fieldMu.Unlock()
		}
		return
	}
	if now < w.retryAt {
		return
	}
	if err := s.dir.SaveRescue(r); err != nil {
		log.Printf("保存救援进度失败 %v", err)
		w.retryAt = now + 1
		return
	}
	old := w.published
	s.fieldMu.Lock()
	w.published = r
	w.seconds = seconds
	w.revision++
	s.fieldMu.Unlock()
	if old.Started != r.Started {
		if call := rescueCall(r); call != "" {
			s.say(guildID, guildName, call)
		}
		return
	}
	for i, c := range r.Cars {
		if old.Cars[i].Phase == c.Phase {
			continue
		}
		switch c.Phase {
		case nxstore.RescuePortal:
			s.say(guildID, guildName, fmt.Sprintf("%s(%d,%d)的传送阵已开启！还剩%d秒，快救出%s！", rescueFields[i], c.X, c.Y, seconds[i], captives[i]))
		case nxstore.RescueWaiting:
			s.say(guildID, guildName, fmt.Sprintf("%s已脱险！击杀押送怪的勇士请到%s(%d,%d)与她交谈领取谢礼。", captives[i], rescueFields[i], c.X, c.Y))
		case nxstore.RescueHome:
			s.say(guildID, guildName, captives[i]+"已安全传送回城，感谢各位相救！")
		case nxstore.RescueLost:
			s.say(guildID, guildName, rescueFields[i]+"的囚车已被传送走，营救失败。")
		}
	}
}

// Legacy accept/aid/report packets remain closed. Action 4 opts into personal handoffs.
func (n *nxConn) handleRescue(body []byte) {
	n.mu.Lock()
	defer n.mu.Unlock()
	reject := func(code int) { n.write(wire.MsgReject, rejectBody(0, nil, code, 0, 0)) }
	fs, err := wire.Parse(body)
	fields := wire.FieldMap(fs)
	scene, sok := wire.U32(fields[1])
	action, aok := u8(fields[2])
	stamp, rok := wire.U32(fields[3])
	if err != nil || len(fs) != 3 || !sok || !aok || !rok {
		reject(contract.CodeFormat)
		return
	}
	if n.act == nil || n.roadID != 0 {
		reject(contract.CodePhase)
		return
	}
	if scene != n.act.scene {
		reject(contract.CodeScene)
		return
	}
	if action >= 5 && action <= 7 && n.act.rescue.dialogue {
		n.claimRescue(int(action)-5, int64(stamp))
		return
	}
	if action == 4 && n.offered&contract.BitItems != 0 {
		n.act.rescue.dialogue = true
	} else if action != 0 {
		reject(contract.CodeClosed)
		return
	}
	first := !n.act.rescue.subscribed
	n.act.rescue.subscribed = true
	n.syncRescue(true)
	if first {
		n.s.fieldMu.Lock()
		r := n.s.rescue.published
		n.s.fieldMu.Unlock()
		if call := rescueCall(r); call != "" {
			n.write(wire.MsgText, textBody(scene, guildID, guildName, call))
		}
	}
}

func (n *nxConn) syncRescue(force bool) {
	a := n.act
	viewer := &a.rescue
	n.s.fieldMu.Lock()
	w := &n.s.rescue
	rev := w.revision
	if !force && viewer.revision == rev {
		n.s.fieldMu.Unlock()
		if viewer.pending && (viewer.lastBag != a.bagRev || viewer.retryAt > 0 && time.Now().Unix() >= viewer.retryAt) {
			n.deliverRescue()
		}
		return
	}
	r, first, seconds := w.published, w.first, w.seconds
	n.s.fieldMu.Unlock()
	initial := viewer.revision == 0

	var phases [3]int
	for i, c := range r.Cars {
		phases[i] = c.Phase
	}
	if viewer.dialogue && (force || viewer.round != r.Started || viewer.phases != phases) {
		offers, err := n.s.dir.RescueOffers(a.cid, r.Started)
		if err != nil {
			viewer.revision = 0
			return
		}
		viewer.round, viewer.phases, viewer.offers = r.Started, phases, offers
	}
	viewer.revision = rev
	if viewer.subscribed {
		var b wire.Builder
		b.U32(1, a.scene)
		if viewer.dialogue {
			viewer.serial++
			b.U32(2, viewer.serial)
		} else {
			b.U32(2, rev)
		}
		b.U32(3, uint32(r.Started))
		var mask uint32
		for i, c := range r.Cars {
			offer := viewer.offers[i]
			if viewer.dialogue && offer.X != 0 {
				// One player collecting does not take the NPC away from a teammate.
				c.Phase, c.X, c.Y = nxstore.RescueWaiting, offer.X, offer.Y
				mask |= 1 << i
			} else if c.Phase == nxstore.RescueWaiting && (!viewer.dialogue || slices.Contains(c.Killers[:], a.cid)) {
				c.ReturnHome()
			}
			remaining := 0
			for _, hp := range c.HP {
				if hp > 0 {
					remaining++
				}
			}
			for j, v := range [...]int{c.Phase, c.X, c.Y, remaining, first + i*len(guardOffsets) + 1, (c.Direction + 1) / 2} {
				b.U32(byte(4+i*6+j), uint32(v))
			}
		}
		for i, left := range seconds {
			b.U32(byte(22+i), left)
		}
		if viewer.dialogue {
			b.U32(25, mask)
			for i, o := range viewer.offers {
				b.U32(26+byte(i), uint32(o.Older))
			}
		}
		body, _ := b.Bytes()
		n.write(wire.MsgRescueView, body)
	}
	check := initial
	for i, c := range r.Cars {
		if c.Phase == nxstore.RescueHome && viewer.giftsSeen[i] != r.Started {
			viewer.giftsSeen[i] = r.Started
			for _, cid := range c.Killers {
				if cid == a.cid {
					check = true
				}
			}
		}
	}
	if check && rev > 0 {
		n.deliverRescue()
	}
}

func (n *nxConn) deliverRescue() {
	a := n.act
	v := &a.rescue
	v.retryAt = 0
	for {
		city, rev, err := n.s.dir.DeliverRescue(a.cid)
		if err != nil {
			if errors.Is(err, nxstore.ErrSpace) {
				if !v.pending {
					n.write(wire.MsgText, textBody(a.scene, guildID, guildName, "背包已满，腾出一格后自动补发藏宝图。"))
				}
			} else {
				v.retryAt = time.Now().Unix() + 5
			}
			v.pending = true
			v.lastBag = a.bagRev
			return
		}
		v.pending = false
		if city == 0 {
			return
		}
		a.bagRev = rev
		n.writeSnapshot()
		n.write(wire.MsgText, textBody(a.scene, guildID, guildName, captives[city-1]+"赠送的野外藏宝图已放入背包。"))
	}
}

// No movement, placement or item data comes from the client. Match the round,
// live scene and distance again on the authoritative side before spending a claim.
func (n *nxConn) claimRescue(i int, stamp int64) {
	a := n.act
	v := &a.rescue
	o := v.offers[i]
	say := func(msg string) { n.write(wire.MsgText, textBody(a.scene, guildID, guildName, msg)) }
	if a.hp <= 0 || a.layer != 0 || a.maze.ID != 0 || a.climb != nil || stamp == 0 {
		say("当前无法领取营救谢礼。")
		return
	}
	n.s.fieldMu.Lock()
	round := n.s.rescue.published.Started
	n.s.fieldMu.Unlock()
	if stamp == round {
		if stamp != v.round || o.X == 0 || a.mapKey != rescueRoutes[i+1].field || cheb(a.x, a.y, o.X, o.Y) > 2 {
			say("请靠近获救者本人交谈。")
			n.syncRescue(true)
			return
		}
	} else if stamp >= round || stamp != o.Older || int(rescueBoard(a)) != i+1 {
		say("请在对应主城的委托看板领取往期谢礼。")
		n.syncRescue(true)
		return
	}
	rev, err := n.s.dir.ClaimRescue(n.aid, a.cid, n.conn, stamp, i+1, a.job, a.level)
	if err != nil {
		if errors.Is(err, nxstore.ErrSpace) {
			say("行囊空间不足，请整理出连续空格。谢礼仍保留。")
		} else {
			say("未能领取，请重新查看营救进度。")
		}
		n.syncRescue(true)
		return
	}
	a.bagRev = rev
	if stamp == round {
		n.s.fieldMu.Lock()
		r := &n.s.rescue.current
		if r.Started == stamp && r.Cars[i].Phase == nxstore.RescueWaiting {
			r.Cars[i].ReturnHome()
		}
		n.s.fieldMu.Unlock()
	}
	n.writeSnapshot()
	n.syncRescue(true)
	say(fmt.Sprintf("已领取%s的谢礼 · Lv.%d 稀有本职武器 +3。她已安全回城。", captives[i], a.level))
}
