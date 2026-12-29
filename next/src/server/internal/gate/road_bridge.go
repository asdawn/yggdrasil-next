package gate

import (
	"crypto/rand"
	"fmt"
	"slices"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/sim/road"
	"reliquia/server/internal/wire"
)

// Connection handlers acquire conn.mu before roadMu. The world copies out
// snapshots under roadMu and releases it before touching any connection.
type roadRoom struct {
	held               map[int]uint64
	victory            *settlement
	occ                string
	party              int64
	roster             []int64
	session            road.Session
	members            map[*nxConn]int
	well, ended, vault bool
}

// 剑士沿用战士的成长表和副本武器组，身份和野外技能仍按英灵处理。
func (a *actor) baseJob() int {
	if a.job == contract.HeroJob {
		return 1
	}
	return a.job
}

// The escort scenarios use three combat kits independently of field progression.
func (a *actor) roadKit() int {
	switch a.job {
	case 4, 6:
		return 2
	case 5:
		return 1
	}
	return a.baseJob()
}

// Called by onInteract with n.mu held. Verb chooses only a variant,
// never a profession, actor, location or party.
func (n *nxConn) enterRoad(alternate, well, vault bool) {
	a, s := n.act, n.s
	reject := func(code int) { n.write(wire.MsgReject, rejectBody(a.seq, nil, code, 0, 0)) }
	if n.offered&contract.BitRoad == 0 || well && (!n.hasRoute() || n.offered&contract.BitWell == 0) {
		reject(contract.CodeCaps)
		return
	}
	if vault && (!well || !n.journalEnabled() || n.offered&contract.BitChapter == 0 || (a.road.Flags&road.WellCleared == 0 && a.road.Chapter.Steps&road.Cache == 0)) {
		reject(contract.CodeUnmet)
		return
	}
	allowed := a.mapKey == "royalia" && cheb(a.x, a.y, 48, 55) <= 2
	if well {
		allowed = (a.mapKey == "grassland" || a.mapKey == "cave" && n.journalEnabled()) && campAt(a.mapKey, a.x, a.y)
	}
	if !allowed {
		reject(contract.CodeRange)
		return
	}
	party, roster, code := s.parties.departure(a.cid)
	if code != 0 {
		reject(code)
		return
	}
	if len(roster) > 1 && n.offered&contract.BitFormation == 0 {
		reject(contract.CodeCaps)
		return
	}
	s.roadMu.Lock()
	defer s.roadMu.Unlock()
	var id uint32
	for key, r := range s.roads {
		if party != 0 && party == r.party && !r.ended {
			if r.well != well || r.vault != vault || !slices.Equal(roster, r.roster) {
				reject(contract.CodeBusy)
				return
			}
			id = key
			break
		}
	}
	if s.roads == nil {
		s.roads = make(map[uint32]*roadRoom)
	}
	room := s.roads[id]
	if room == nil {
		s.nextRoad++
		id = s.nextRoad
		room = &roadRoom{vault: vault, well: well, occ: rand.Text(), party: party, roster: roster, members: make(map[*nxConn]int)}
		if vault {
			room.session.EnterVault(a.road.Chapter.Vaults)
		} else if well {
			room.session.EnterWell()
		}
	}
	if !room.session.JoinLoadout(int(a.cid), a.roadKit(), alternate, a.road) {
		reject(contract.CodeBusy)
		return
	}
	if len(room.members) == 0 && len(roster) > 1 {
		room.session.Assemble(len(roster))
	}
	s.roads[id] = room
	room.members[n] = int(a.cid)
	n.cancelEscort()
	n.roadID = id
	a.pin = starPin{}
	a.parryUntil = 0
	a.restReady = 0
	// The client clears the field page on entry. Even unchanged rows
	// must be republished on the first field tick after withdrawal.
	a.lastGround, a.groundCheck = nil, 0
	n.roadOcc, n.roadRecorded = room.occ, false
	a.path, a.acc, a.casting, a.segs = nil, 0, false, nil
	a.embers = nil
	a.stepOffset = 0
	n.noteLocked()
}

// Keep the decision to withdraw and the removal in one world critical
// section. Only a frozen victory may release roadMu for a database write.
func (n *nxConn) leaveRoadLocked(settle bool) (result road.Outcome, ok bool) {
	if n.roadID == 0 {
		return result, true
	}
	s, id := n.s, n.roadID
	s.roadMu.Lock()
	r := s.roads[id]
	if r != nil {
		if settle && r.ended {
			v := r.session.Snapshot()
			result = road.Summarize(v)
			s.roadMu.Unlock()
			retry := !n.roadRecorded
			if !n.settleRoad(v) {
				return result, false
			}
			if retry && n.roadRecorded {
				n.sendRoadProgress(0)
				n.sendJournal(road.SummarizeFor(v, int(n.act.cid)).Credit, true)
			}
			s.roadMu.Lock()
		}
		r.session.Leave(r.members[n])
		delete(r.members, n)
		if len(r.members) == 0 && len(r.held) == 0 {
			delete(s.roads, id)
		}
	}
	s.roadMu.Unlock()
	n.roadID, n.roadOcc, n.roadRecorded = 0, "", false
	if settle {
		n.noteLocked()
	}
	return result, true
}

func (n *nxConn) handleRoadInput(body []byte) {
	exited := false
	defer func() {
		if exited {
			n.s.fan(n)
		}
	}()
	n.mu.Lock()
	defer n.mu.Unlock()
	a := n.act
	if a == nil || n.roadID == 0 || n.offered&contract.BitRoad == 0 {
		return
	}
	fs, err := wire.Parse(body)
	if err != nil || (len(fs) != 5 && len(fs) != 6) {
		return
	}
	m := wire.FieldMap(fs)
	scene, o1 := wire.U32(m[1])
	id, o2 := wire.U32(m[2])
	seq, o3 := wire.U32(m[3])
	seen, o4 := wire.U32(m[4])
	keys, o5 := u8(m[5])
	if !o1 || !o2 || !o3 || !o4 || !o5 || seq == 0 || scene != a.scene || id != n.roadID {
		return
	}
	tech := len(fs) == 6
	if tech {
		action, valid := u8(m[6])
		if !valid || action != 1 || n.offered&contract.BitTechnique == 0 || keys&(128|64|32) != 0 {
			return
		}
	}
	if keys == 128 {
		result, ok := n.leaveRoadLocked(true)
		if !ok {
			n.sendRoadProgress(1)
			return
		}
		var b wire.Builder
		b.U32(1, scene)
		b.U32(2, id)
		b.U32(3, a.seq)
		out, _ := b.Bytes()
		n.write(wire.MsgRoadExit, out)
		exited = true
		if result.Won && result.Well.Open {
			n.travel(gateLink{"royalia", 48, 52})
		} else if result.Won && result.Well.Stage == "" {
			n.travel(gateLink{"grassland", 8, 32})
		} else {
			n.writeSnapshot()
		}
		return
	}
	if keys&128 != 0 || keys&3 == 3 || keys&12 == 12 {
		return
	}
	in := road.Input{Tech: tech, DX: int(keys&1) - int(keys>>1&1), DY: int(keys>>2&1) - int(keys>>3&1),
		Held: keys&16 != 0, Interact: keys&32 != 0, Special: keys&64 != 0}
	s := n.s
	s.roadMu.Lock()
	defer s.roadMu.Unlock()
	if r := s.roads[id]; r != nil {
		r.session.Enqueue(r.members[n], seq, int(seen), in)
	}
}

func (s *NxServer) stepRoads() {
	type publication struct {
		id      uint32
		state   road.State
		events  []road.Event
		viewers []*nxConn
		victory *settlement
	}
	s.roadMu.Lock()
	s.roadClock++
	var pending []publication
	for id, r := range s.roads {
		r.expire(s.roadClock)
		if len(r.members) == 0 {
			if len(r.held) == 0 {
				delete(s.roads, id)
			}
			continue
		}
		if r.ended {
			continue
		}
		events := r.session.Tick()
		v := publication{id: id, state: r.session.Snapshot(), events: events}
		r.ended = v.state.Done
		if r.ended && v.state.Bull == 0 {
			r.victory = &settlement{occ: r.occ, state: v.state}
			v.victory = r.victory
		}
		for n := range r.members {
			v.viewers = append(v.viewers, n)
		}
		pending = append(pending, v)
	}
	s.roadMu.Unlock()
	for _, v := range pending {
		if v.victory != nil {
			v.victory.commit(s)
		}
		for _, n := range v.viewers {
			n.publishRoad(v.id, v.state, v.events)
		}
	}
}

func (n *nxConn) publishRoad(id uint32, state road.State, events []road.Event) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.act == nil || n.roadID != id {
		return
	}
	n.writeRoadLocked(id, state, events)
}
func (n *nxConn) writeRoadLocked(id uint32, state road.State, events []road.Event) {
	body, err := encodeBattle(n.act.scene, id, state, events, n.offered&contract.BitTechnique != 0, n.journalEnabled() && n.offered&contract.BitChapter != 0)
	if err != nil {
		_ = n.c.Close()
		return
	}
	saved := n.settleRoad(state)
	n.write(wire.MsgRoadView, body)
	if state.Done && n.hasRoute() {
		if saved {
			n.sendRoadProgress(0)
			n.sendJournal(road.SummarizeFor(state, int(n.act.cid)).Credit, state.Bull == 0)
		} else {
			n.sendRoadProgress(1)
		}
	}
}

// One atomic full frame. Labels below are server-defined constants, never
// player-provided strings. See doc/08_狮门联机.md for tags and widths.
func roadBody(scene, id uint32, v road.State, events []road.Event) ([]byte, error) {
	return encodeRoad(scene, id, v, events, false)
}

func encodeRoad(scene, id uint32, v road.State, events []road.Event, tech bool) ([]byte, error) {
	return encodeBattle(scene, id, v, events, tech, false)
}

func encodeBattle(scene, id uint32, v road.State, events []road.Event, tech, chapter bool) ([]byte, error) {
	var b wire.Builder
	b.U32(1, scene)
	b.U32(2, id)
	b.U32(3, uint32(v.Tick))
	if err := b.Str(4, fmt.Sprintf("%s,%d,%d,%d,%d,%t,%d,%d,%d,%d,%d,%d,%d", v.Phase, v.Left, v.Bull, v.Cart, v.Breaks, v.Done, v.Origin.X, v.Origin.Y, v.Beast.X, v.Beast.Y, v.End.X, v.End.Y, v.Target)); err != nil {
		return nil, err
	}
	if v.Well.Stage != "" {
		if err := b.Str(8, fmt.Sprintf("%s,%d,%t", v.Well.Stage, v.Well.Rescue, v.Well.Open)); err != nil {
			return nil, err
		}
	}
	if v.Waiting > 0 {
		if err := b.Str(9, fmt.Sprintf("%d,%d", v.Waiting, road.AssemblyTicks-v.Tick)); err != nil {
			return nil, err
		}
	}
	for i, p := range v.Players {
		row := fmt.Sprintf("%d,%d,%d,%s,%d,%d,%d,%d,%d,%d,%d,%d,%d,%d,%d,%d,%d", p.ID, p.Kit.ID, p.Kit.Job, p.Kit.Name, p.Kit.GuardWindow, p.Kit.Cooldown, p.At.X, p.At.Y, p.HP, p.Guard, p.Cooldown, p.Power, p.Charge, p.Recovery, p.Work, p.Shots, p.Dodges)
		if v.Well.Stage != "" {
			row += fmt.Sprintf(",%d", p.Tether)
		}
		if err := b.Str(byte(5+i), row); err != nil {
			return nil, err
		}
	}
	if tech {
		// Ordered like tags 5..7, before the local player is moved to front.
		row := fmt.Sprint(max(0, v.ChillUntil-v.Tick))
		for _, p := range v.Players {
			row += fmt.Sprintf(",%d,%d", p.TechCD, p.Cover)
		}
		if err := b.Str(15, row); err != nil {
			return nil, err
		}
	}
	if v.Vault.Layout != 0 {
		if !chapter {
			return nil, fmt.Errorf("vault projection requires chapter support")
		}
		if err := b.Str(16, fmt.Sprintf("%d,%d,%d", v.Vault.Layout, v.Vault.Plates, v.Vault.Elapsed)); err != nil {
			return nil, err
		}
	}
	if chapter {
		for i, p := range v.Players {
			value := p.Insert
			if p.Grade == 2 {
				value |= 4
			}
			if p.Ember {
				value |= 8
			}
			b.U8(byte(17+i), value)
		}
	}
	for i, o := range v.Objects {
		if err := b.Str(byte(10+i), fmt.Sprintf("%d,%s,%d,%d,%d,%d", o.ID, o.Kind, o.At.X, o.At.Y, o.Radius, o.HP)); err != nil {
			return nil, err
		}
	}
	for i, e := range events {
		if err := b.Str(byte(20+i), fmt.Sprintf("%s,%d,%d", e.Kind, e.ID, e.Value)); err != nil {
			return nil, err
		}
	}
	return b.Bytes()
}
