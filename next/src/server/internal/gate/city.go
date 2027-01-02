package gate

import (
	"maps"
	"slices"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/directory"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

type memberNote struct {
	CID            int64
	Name           string
	Party          int64
	Rev            int64
	HoldUntilMS    int64
	InviteUntilMS  int64
	Cancelled      bool // 只通知尚未入队的邀请对象
	Leader         bool
	State          byte
	MapKey         string
	Job, HP, MaxHP int
}

type partySlot struct {
	rev int64
	p   *night.Party
}

type partyInvite struct {
	party, rev, untilMS int64
	leader              string
}

type invitePair struct {
	leader string
	peer   int64
}

type cityParties struct {
	mu       sync.Mutex
	nowMS    func() int64
	next     int64
	parties  map[int64]*partySlot
	who      map[int64]int64
	invite   map[int64]partyInvite
	declined map[invitePair]int64
	name     map[int64]string
}

func newCityParties() *cityParties {
	return &cityParties{
		nowMS:    func() int64 { return time.Now().UnixMilli() },
		parties:  map[int64]*partySlot{},
		who:      map[int64]int64{},
		invite:   map[int64]partyInvite{},
		declined: map[invitePair]int64{},
		name:     map[int64]string{},
	}
}

func (c *cityParties) expireLocked(pid, nowMS int64) *partySlot {
	slot := c.parties[pid]
	if slot != nil && slot.p.Expire(nowMS) {
		slot.rev++
		if slot.p.Empty() {
			delete(c.parties, pid)
			return nil
		}
	}
	return slot
}

// partyOf 返回角色当前队号；没有队返回 0。
func (c *cityParties) partyOf(cid int64) int64 {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.who[cid]
}

// mates 返回同队成员的 cid，含本人；没有队返回空。
func (c *cityParties) mates(cid int64) []int64 {
	_, mates := c.partyMembers(cid)
	return mates
}

func (c *cityParties) partyMembers(cid int64) (int64, []int64) {
	if c == nil {
		return 0, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	pid, ok := c.who[cid]
	if !ok {
		return 0, nil
	}
	slot := c.parties[pid]
	if slot == nil {
		return 0, nil
	}
	out := make([]int64, 0, len(slot.p.Members))
	for _, id := range slot.p.Members {
		m, err := strconv.ParseInt(id, 10, 64)
		if err == nil {
			out = append(out, m)
		}
	}
	return pid, out
}

func (c *cityParties) stillTogether(pid, source, target int64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return pid != 0 && c.who[source] == pid && c.who[target] == pid
}

// A change of captain invalidates every outstanding invitation from that captain,
// even if the previous captain subsequently returns within the reservation window.
func (c *cityParties) revokeLocked(pid int64) []memberNote {
	var out []memberNote
	slot := c.parties[pid]
	now := c.nowMS()
	for peer, req := range c.invite {
		if now >= req.untilMS {
			delete(c.invite, peer)
			continue
		}
		if req.party == pid && (slot == nil || slot.p.Leader != req.leader) {
			delete(c.invite, peer)
			out = append(out, memberNote{CID: peer, Party: pid, Rev: req.rev, Cancelled: true})
		}
	}
	return out
}

func (c *cityParties) rejoin(cid int64, name string) []memberNote {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.name[cid] = name
	if _, ok := c.who[cid]; ok {
		return nil
	}
	id := strconv.FormatInt(cid, 10)
	nowMS := c.nowMS()
	for pid := range c.parties {
		slot := c.expireLocked(pid, nowMS)
		if slot != nil && slot.p.RejoinAt(id, nowMS) {
			c.who[cid] = pid
			slot.rev++
			return c.revokeLocked(pid)
		}
	}
	return nil
}

func (c *cityParties) notesFor(cid int64) []memberNote {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	pid, ok := c.who[cid]
	if !ok {
		return nil
	}
	c.expireLocked(pid, c.nowMS())
	return c.memberNotes(pid, 0, 0)
}

func (c *cityParties) leave(cid int64) []memberNote {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.leaveLocked(cid)
}

func (c *cityParties) leaveLocked(cid int64) []memberNote {
	pid, ok := c.who[cid]
	if !ok {
		delete(c.invite, cid)
		return nil
	}
	slot := c.expireLocked(pid, c.nowMS())
	id := strconv.FormatInt(cid, 10)
	slot.p.Leave(id)
	delete(c.who, cid)
	slot.rev++
	var notes []memberNote
	if slot.p.Empty() {
		delete(c.parties, pid)
	} else {
		notes = c.memberNotes(pid, 0, 0)
	}
	notes = append(notes, memberNote{CID: cid, Name: c.name[cid], Party: pid, Rev: slot.rev, State: 0})
	return append(notes, c.revokeLocked(pid)...)
}

func (c *cityParties) disconnect(cid int64) []memberNote {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.invite, cid)
	pid, ok := c.who[cid]
	if !ok {
		return nil
	}
	slot := c.parties[pid]
	slot.p.DisconnectAt(strconv.FormatInt(cid, 10), c.nowMS())
	delete(c.who, cid)
	slot.rev++
	return append(c.memberNotes(pid, 0, 0), c.revokeLocked(pid)...)
}

func (c *cityParties) act(cid int64, name string, verb byte, peer int64) ([]memberNote, int) {
	return c.actRequest(cid, name, verb, peer, 0, 0)
}

func (c *cityParties) inviteBackoff(cid, peer int64) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	ms := c.declined[invitePair{strconv.FormatInt(cid, 10), peer}] - c.nowMS()
	return int(min(int64(1200), max(int64(0), (ms+49)/50)))
}

func (c *cityParties) actRequest(cid int64, name string, verb byte, peer, party, rev int64) ([]memberNote, int) {
	if c == nil {
		return nil, contract.CodeClosed
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.name[cid] = name
	id := strconv.FormatInt(cid, 10)
	switch verb {
	case 1:
		if _, ok := c.who[cid]; ok {
			return nil, contract.CodeClaimed
		}
		c.next++
		slot := &partySlot{rev: 1, p: &night.Party{}}
		if !slot.p.Join(id) {
			return nil, contract.CodeFull
		}
		c.parties[c.next] = slot
		c.who[cid] = c.next
		delete(c.invite, cid)
		return c.memberNotes(c.next, 0, 0), 0
	case 2:
		pid, ok := c.who[cid]
		if !ok {
			return nil, contract.CodeUnmet
		}
		now := c.nowMS()
		slot := c.expireLocked(pid, now)
		if slot.p.Leader != id {
			return nil, contract.CodeOwner
		}
		if peer == 0 || peer == cid {
			return nil, contract.CodeRange
		}
		if _, ok := c.who[peer]; ok || now < c.invite[peer].untilMS || now < c.declined[invitePair{id, peer}] {
			return nil, contract.CodeBusy
		}
		if slot.p.Full() {
			return nil, contract.CodeFull
		}
		slot.rev++
		c.invite[peer] = partyInvite{party: pid, rev: slot.rev, leader: id, untilMS: now + 30000}
		notes := c.memberNotes(pid, peer, 2)
		return notes, 0
	case 3, 4:
		if _, ok := c.who[cid]; ok {
			return nil, contract.CodeClaimed
		}
		req, ok := c.invite[cid]
		now := c.nowMS()
		if !ok || now >= req.untilMS {
			delete(c.invite, cid)
			return nil, contract.CodeUnmet
		}
		// Both fields are zero on clients predating invitation checks.
		if (party != 0 || rev != 0) && (party != req.party || rev != req.rev) {
			return nil, contract.CodeRevision
		}
		pid := req.party
		slot := c.expireLocked(pid, now)
		if slot == nil || slot.p.Leader != req.leader {
			delete(c.invite, cid)
			return nil, contract.CodeUnmet
		}
		if verb == 4 {
			delete(c.invite, cid)
			maps.DeleteFunc(c.declined, func(_ invitePair, until int64) bool { return now >= until })
			c.declined[invitePair{req.leader, cid}] = now + 60000
			return []memberNote{{CID: cid, Party: pid, Rev: req.rev, State: 0}}, 0
		}
		if !slot.p.Join(id) {
			return nil, contract.CodeFull
		}
		delete(c.invite, cid)
		c.who[cid] = pid
		slot.rev++
		return c.memberNotes(pid, 0, 0), 0
	case 5:
		return c.leaveLocked(cid), 0
	default:
		return nil, contract.CodeClosed
	}
}

func (c *cityParties) memberNotes(pid, extra int64, extraState byte) []memberNote {
	slot := c.parties[pid]
	if slot == nil {
		return nil
	}
	var notes []memberNote
	for _, id := range slot.p.Members {
		cid, _ := strconv.ParseInt(id, 10, 64)
		notes = append(notes, memberNote{
			CID: cid, Name: c.name[cid], Party: pid, Rev: slot.rev,
			Leader: id == slot.p.Leader, State: 1,
		})
	}
	slot.p.VisitHeld(func(id string, untilMS int64) {
		cid, _ := strconv.ParseInt(id, 10, 64)
		notes = append(notes, memberNote{
			CID: cid, Name: c.name[cid], Party: pid, Rev: slot.rev,
			State: 3, HoldUntilMS: untilMS,
		})
	})
	if extra != 0 {
		notes = append(notes, memberNote{
			CID: extra, Name: c.name[extra], Party: pid, Rev: slot.rev, State: extraState,
			InviteUntilMS: c.invite[extra].untilMS,
		})
	}
	return notes
}

// Only send vitals to active members, not to a pending invitee. When a
// member is in a private instance, leave the public health fields unknown.
func (s *NxServer) fillVitals(notes []memberNote) {
	var local [6]directory.PartyVital // Five seats plus one invite or leave.
	rows := local[:0]
	for _, note := range notes {
		var row directory.PartyVital
		if note.State == 1 {
			row.CID = note.CID
		}
		rows = append(rows, row)
	}
	s.dir.FillVitals(rows)
	for i, row := range rows {
		notes[i].MapKey, notes[i].Job, notes[i].HP, notes[i].MaxHP = row.MapKey, row.Job, row.HP, row.MaxHP
	}
}

func (n *nxConn) syncPartyVitals() {
	a := n.act
	if n.offered&contract.BitFormation == 0 || n.s.parties == nil {
		return
	}
	now := n.s.cap.Tick()
	if now < a.partyNext {
		return
	}
	a.partyNext = now + 10
	notes := n.s.parties.notesFor(a.cid)
	if len(notes) == 0 {
		a.partyView = nil
		return
	}
	n.s.fillVitals(notes)
	if slices.Equal(a.partyView, notes) {
		return
	}
	n.writeParty(notes, true)
}

// Cache absolute deadlines. Encode remaining time only on roster/vitals changes.
func (n *nxConn) writeParty(notes []memberNote, joined bool) {
	nowMS := n.s.parties.nowMS()
	n.act.partyView = n.act.partyView[:0]
	for _, note := range notes {
		if note.Cancelled || (note.State == 2 && nowMS >= note.InviteUntilMS) {
			continue
		}
		if note.State == 3 && (!joined || nowMS >= note.HoldUntilMS) {
			continue
		}
		if !joined {
			note.MapKey, note.HP, note.MaxHP, note.Job = "", 0, 0, 0
		}
		if joined && (note.State == 1 || note.State == 3) {
			n.act.partyView = append(n.act.partyView, note)
		}
		n.write(wire.MsgMember, memberBody(n.act, note, nowMS))
	}
}

func (s *NxServer) pushParty(cid int64, cancelled ...memberNote) {
	if s.parties == nil {
		return
	}
	s.pushNotes(append(s.parties.notesFor(cid), cancelled...))
}

// Look up only the intended recipient. Selection or teardown can win
// between the two lookups, so recheck the character under the socket lock.
// Callers must not hold another player's lock.
func (s *NxServer) withPlayer(cid int64, f func(*nxConn, *actor)) {
	id := s.dir.SelectedConn(cid)
	if id == 0 {
		return
	}
	s.mu.Lock()
	c := s.conns[id]
	s.mu.Unlock()
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if a := c.act; a != nil && a.cid == cid && c.conn == id && s.dir.SelectedConn(cid) == id {
		f(c, a)
	}
}

func (s *NxServer) pushNotes(notes []memberNote) {
	if len(notes) == 0 {
		return
	}
	s.fillVitals(notes)
	audience := map[int64]memberNote{}
	for _, note := range notes {
		if note.State != 3 {
			audience[note.CID] = note
		}
	}
	for cid, note := range audience {
		s.withPlayer(cid, func(c *nxConn, a *actor) {
			if note.Cancelled {
				c.write(wire.MsgMember, memberBody(a, note, s.parties.nowMS()))
			} else {
				c.writeParty(notes, note.State == 1)
			}
		})
	}
}

// Publish only on map transitions. The normal movement path does not need
// a new allocation. Called under n.mu or before tracking a new connection.
func (n *nxConn) publishMap() string {
	key := ""
	if a := n.act; a != nil && n.roadID == 0 && a.climb == nil {
		key = a.mapKey
	}
	if p := n.deliveryMap.Load(); p == nil || *p != key {
		value := key
		n.deliveryMap.Store(&value)
	}
	return key
}

// This is a coarse filter. Unannounced connections are checked in full.
// Recheck actor, map and visibility under the recipient lock before writing.
func (s *NxServer) mapAudience(out []*nxConn, except *nxConn, keys ...string) []*nxConn {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.conns {
		if c == except {
			continue
		}
		if p := c.deliveryMap.Load(); p != nil && (*p == "" || !slices.Contains(keys, *p)) {
			continue
		}
		out = append(out, c)
	}
	return out
}

func (s *NxServer) fan(from *nxConn) {
	from.mu.Lock()
	if from.act == nil {
		from.mu.Unlock()
		return
	}
	seat := directory.Seat{
		Outfit: from.act.outfit,
		MapKey: from.publishMap(), CID: from.act.cid, Name: from.act.name, X: from.act.x, Y: from.act.y,
		Job: from.act.job, Sex: from.act.sex, HP: from.act.hp, MaxHP: from.act.maxHP, StepTicks: from.act.stepTicks, StepOffset: from.act.stepOffset, Layer: from.act.layer,
		EID: directory.PeerEID(from.act.scene),
	}
	previous := from.lastPublicMap
	from.lastPublicMap = seat.MapKey
	from.act.peerRefresh = false
	from.mu.Unlock()
	s.fanSeat(from, seat, previous)
}

func (s *NxServer) fanSeat(from *nxConn, seat directory.Seat, previous string) {
	var local [32]*nxConn
	for _, c := range s.mapAudience(local[:0], from, seat.MapKey, previous) {
		c.mu.Lock()
		if c.act != nil && c.roadID == 0 {
			formation := c.offered&contract.BitFormation != 0
			if c.act.climb == nil && c.act.mapKey == seat.MapKey {
				c.write(wire.MsgEntity, entityBody(c.act, 0, seat, formation))
			} else if formation && c.act.mapKey == previous {
				// A tombstone contains no location or private actor state.
				c.write(wire.MsgEntity, entityBody(c.act, 0, directory.Seat{CID: seat.CID, EID: seat.EID}, true))
			}
		}
		c.mu.Unlock()
	}
}

func (s *NxServer) say(cid int64, name, text string) {
	s.mu.Lock()
	list := make([]*nxConn, 0, len(s.conns))
	for _, c := range s.conns {
		list = append(list, c)
	}
	s.mu.Unlock()
	for _, c := range list {
		c.mu.Lock()
		if c.act != nil {
			c.write(wire.MsgText, textBody(c.act.scene, cid, name, text))
		}
		c.mu.Unlock()
	}
}

func (n *nxConn) onPing(body []byte) {
	fs, err := wire.Parse(body)
	if err != nil {
		n.send(wire.MsgReject, rejectBody(0, nil, contract.CodeFormat, 0, 0))
		return
	}
	t, ok := wire.U32(wire.FieldMap(fs)[1])
	if !ok {
		n.send(wire.MsgReject, rejectBody(0, nil, contract.CodeFormat, 0, 0))
		return
	}
	var b wire.Builder
	b.U32(1, t)
	b.U32(2, uint32(n.s.cap.Tick()))
	out, _ := b.Bytes()
	n.send(wire.MsgPong, out)
}

func (n *nxConn) onChat(body []byte) {
	if n.offered&contract.BitSocial == 0 {
		n.send(wire.MsgReject, rejectBody(0, nil, contract.CodeClosed, 0, 0))
		return
	}
	n.mu.Lock()
	if n.act == nil {
		n.mu.Unlock()
		n.send(wire.MsgReject, rejectBody(0, nil, contract.CodePhase, 0, 0))
		return
	}
	scene, channel, text, ok := chatFields(body)
	cid := n.act.cid
	name := n.act.name
	live := n.act.scene
	n.mu.Unlock()
	if !ok {
		n.send(wire.MsgReject, rejectBody(0, nil, contract.CodeFormat, 0, 0))
		return
	}
	if scene != live {
		n.send(wire.MsgReject, rejectBody(0, nil, contract.CodeScene, 0, 0))
		return
	}
	if channel != 1 {
		n.send(wire.MsgReject, rejectBody(0, nil, contract.CodeClosed, 0, 0))
		return
	}
	if text == "" {
		n.send(wire.MsgReject, rejectBody(0, nil, contract.CodeFormat, 0, 0))
		return
	}
	if utf8.RuneCountInString(text) > 40 {
		n.send(wire.MsgReject, rejectBody(0, nil, contract.CodeRange, 0, 0))
		return
	}
	n.s.say(cid, name, text)
}

func (n *nxConn) onParty(body []byte) {
	if n.offered&contract.BitParty == 0 {
		n.send(wire.MsgReject, rejectBody(0, nil, contract.CodeClosed, 0, 0))
		return
	}
	// Serialize owner/recipient selection and disconnect with request and delivery.
	n.s.presenceMu.Lock()
	defer n.s.presenceMu.Unlock()
	n.mu.Lock()
	if n.act == nil {
		n.mu.Unlock()
		n.send(wire.MsgReject, rejectBody(0, nil, contract.CodePhase, 0, 0))
		return
	}
	scene, verb, peer, party, rev, ok := partyFields(body)
	cid := n.act.cid
	name := n.act.name
	live := n.act.scene
	n.mu.Unlock()
	if !ok {
		n.send(wire.MsgReject, rejectBody(0, nil, contract.CodeFormat, 0, 0))
		return
	}
	if scene != live {
		n.send(wire.MsgReject, rejectBody(0, nil, contract.CodeScene, 0, 0))
		return
	}
	if verb == 2 {
		if _, online := n.s.dir.PlaceOf(peer); !online {
			n.send(wire.MsgReject, rejectBody(0, nil, contract.CodeRange, 0, 0))
			return
		}
	}
	notes, code := n.s.parties.actRequest(cid, name, verb, peer, party, rev)
	if verb == 2 && code == contract.CodeBusy {
		if ticks := n.s.parties.inviteBackoff(cid, peer); ticks > 0 {
			n.send(wire.MsgReject, rejectWithDelay(0, nil, code, 1, 0, ticks))
			return
		}
	}
	if code != 0 {
		n.send(wire.MsgReject, rejectBody(0, nil, code, 0, 0))
		return
	}
	n.s.pushNotes(notes)
}

func (a *actor) atVault() bool {
	return a != nil && a.hp > 0 && a.layer == 0 && dataspec.Town(a.mapKey) && cheb(a.x, a.y, 69, 40) <= 2
}

func (n *nxConn) onItem(body []byte) {
	n.mu.Lock()
	var announcement string
	outfitChanged := false
	defer func() {
		n.mu.Unlock()
		if announcement != "" {
			n.s.say(0, "世界公告", announcement)
		}
		if outfitChanged {
			n.s.fan(n)
		}
	}()
	if n.offered&contract.BitItems == 0 {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeClosed, 0, 0))
		return
	}
	if n.act == nil {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodePhase, 0, 0))
		return
	}
	request, ok := itemFields(body)
	if !ok {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeFormat, 0, 0))
		return
	}
	if request.scene != n.act.scene {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeScene, 0, 0))
		return
	}
	verb, iid, revision := request.verb, request.iid, request.revision
	srcBox, srcSlot := request.srcBox, request.srcSlot
	dstBox, dstSlot := request.dstBox, request.dstSlot
	if verb == 24 || verb == 25 {
		outfitChanged = n.market(request)
		return
	}
	if verb == 22 {
		n.rideCoach(request)
		return
	}
	if verb == 20 {
		n.useTownScroll(request)
		return
	}
	if verb == 16 || verb == 17 {
		announcement = n.useTreasure(verb, srcBox, int(srcSlot), iid, revision)
		return
	}
	if verb == 14 {
		outfitChanged = n.applyGem(request)
		return
	}
	if verb == 15 {
		n.elvenCraft(request)
		return
	}
	if verb == 13 {
		if n.roadID != 0 || n.act.hp <= 0 || n.act.layer != 0 || srcBox != nxstore.BoxBag || !dataspec.Town(n.act.mapKey) {
			n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeRange, 0, 0))
			return
		}
		// No destination: these two fields acknowledge the powder preview.
		quote := nxstore.SalvageQuote{IID: iid, Revision: revision, Slot: int(srcSlot), Bind: int(dstBox), Powder: int(dstSlot),
			AllowGuard: n.offered&contract.BitTraining != 0}
		bag, err := n.s.dir.Salvage(n.aid, n.act.cid, n.conn, quote)
		if err != nil {
			n.write(wire.MsgReject, rejectBody(0, nil, shopCode(err), 0, 0))
			return
		}
		n.act.bagRev = bag
		n.writeSnapshot()
		return
	}
	if verb == 11 || verb == 12 {
		n.engrave(request)
		return
	}
	if verb == 8 || verb == 9 {
		if !n.act.atVault() || n.roadID != 0 || (verb == 8) != (srcBox == nxstore.BoxBag) {
			n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeRange, 0, 0))
			return
		}
		move := nxstore.VaultMove{From: srcBox, To: dstBox, Slot: int(srcSlot), IID: iid, Revision: revision}
		bag, err := n.s.dir.MoveVault(n.aid, n.act.cid, n.conn, move)
		if err != nil {
			n.write(wire.MsgReject, rejectBody(0, nil, shopCode(err), 0, 0))
			n.vaultSpaceHint(err)
			return
		}
		n.act.bagRev = bag
		n.writeSnapshot()
		return
	}
	satchelAction := contract.SupportsSatchel(n.offered) && (verb == 21 || verb == 23) && !n.act.satchel
	if verb < 1 || verb > 3 && verb != 10 && !satchelAction {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeClosed, 0, 0))
		return
	}
	if verb == 10 {
		n.claimLocker(srcBox, int(srcSlot), iid, revision)
		return
	}
	target := int(dstSlot)
	if n.act.satchel && verb == 3 && dstSlot == ^uint32(0) {
		target = -1 // auto, distinct from an explicit anchor at zero
	}
	move := nxstore.ItemMove{
		Verb: int(verb), From: srcBox, Slot: int(srcSlot), To: dstBox, Target: target, IID: iid, Revision: revision,
		CharRev: request.charRev, BagRev: request.bagRev,
	}
	if verb == 2 {
		wearer := n.act.wearer()
		move.Wearer = &wearer
	}
	if n.act.satchel && verb == 1 {
		move.TargetIID, move.TargetRevision = request.q16, request.q22
	}
	bag, err := n.s.dir.MoveItem(n.aid, n.act.cid, n.conn, move)
	if err != nil {
		n.write(wire.MsgReject, rejectBody(0, nil, shopCode(err), 0, 0))
		if verb == 19 {
			n.lockerSpaceHint(err)
		}
		return
	}
	n.act.bagRev = bag
	if verb == 21 || verb == 23 {
		n.act.satchel = true
	}
	n.writeSnapshot()
	outfitChanged = verb == 2 || verb == 3
}

// Field overflow uses verb 10. Expedition supplies have their own receipt.
func (n *nxConn) claimLocker(box int64, slot int, iid, rev int64) {
	if box != nxstore.BoxLocker {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeRange, 0, 0))
		return
	}
	bag, err := n.s.dir.ClaimLocker(n.aid, n.act.cid, n.conn, slot, iid, rev)
	if err != nil {
		n.write(wire.MsgReject, rejectBody(0, nil, shopCode(err), 0, 0))
		n.lockerSpaceHint(err)
		return
	}
	n.act.bagRev = bag
	n.writeSnapshot()
}

func (n *nxConn) onStats(body []byte) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.offered&contract.BitCombat == 0 {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeClosed, 0, 0))
		return
	}
	if n.act == nil {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodePhase, 0, 0))
		return
	}
	scene, mode, target, token, ok := statsFields(body)
	if !ok {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeFormat, 0, 0))
		return
	}
	if scene != n.act.scene {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeScene, 0, 0))
		return
	}
	switch mode {
	case 1:
		n.writeAxes()
	case 2:
		next, ok := progress.Allocate(n.act.invested, n.act.level, target)
		if !ok {
			n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeUnmet, 0, 0))
			return
		}
		if err := n.s.dir.SaveAxes(n.aid, n.act.cid, n.conn, n.act.charRev, n.act.invested, next); err != nil {
			n.write(wire.MsgReject, rejectBody(0, nil, shopCode(err), 0, 0))
			return
		}
		n.act.invested = next
		// Allocation raises limits. Empty mana is valid during play.
		previousLimit := n.act.maxHP
		updateLimits(n.act)
		n.saveLifeAfterLimitChange(previousLimit)
		n.noteLocked()
		n.writeSnapshot()
		n.writeAxes()
	case previewAxes, confirmAxes:
		if code := n.reassign(mode, target, token); code != 0 {
			n.write(wire.MsgReject, rejectBody(0, nil, code, 0, 0))
		}
	default:
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeClosed, 0, 0))
	}
}

func (n *nxConn) writeAxes() {
	naked, ok := n.act.naked(n.act.level)
	if !ok {
		return
	}
	base, _ := n.act.naked(1)
	eff, pending, free := progress.Effective(n.act.invested, n.act.level)
	for i := 0; i < 4; i++ {
		var b wire.Builder
		putP(&b, n.act, i)
		b.U8(7, byte(i))
		b.U32(8, uint32(base[i]))
		b.U32(9, uint32(naked[i]-base[i]))
		b.U32(10, uint32(n.act.invested[i]))
		b.U32(11, uint32(eff[i]))
		b.U32(12, uint32(pending[i]))
		b.U32(13, uint32(naked[i]+eff[i]))
		b.U32(14, uint32(free))
		if i == 0 {
			power, _ := n.act.attack()
			b.U32(15, uint32(power))
			b.U32(16, uint32(n.act.arm))
			b.U16(17, uint16(fieldLuck(n.act)))
			b.U16(18, uint16(min(10000, 1000+n.act.strikePower().critBonus)))
			main, _ := progress.MainAxis(n.act.baseJob())
			before, _ := progress.MainAttack(n.act.baseJob(), naked, eff, n.act.weaponBonus)
			b.U32(19, uint32(before))
			b.U8(20, byte(main))
			b.U8(21, byte(n.act.attackPercent()))
			o := n.act.gearStats
			for j, v := range []int{n.act.luckScale(o.luck), o.suit.Bonus(), o.steal, o.life, o.mana, o.reduce, o.reflect, o.stun} {
				b.U8(byte(22+j), byte(v))
			}
		}
		out, _ := b.Bytes()
		n.write(wire.MsgAxes, out)
	}
}

func entityBody(a *actor, page int, seat directory.Seat, formation bool) []byte {
	var b wire.Builder
	putP(&b, a, page)
	b.U32(7, seat.EID)
	if formation && seat.MapKey == "" {
		b.U8(8, 0)
		b.Q(16, seat.CID)
		out, _ := b.Bytes()
		return out
	}
	b.U8(8, 1)
	b.U32(9, uint32(seat.Job))
	if seat.Outfit.Legend != 0 {
		b.U8(34, seat.Outfit.Legend)
	}
	_ = b.Str(10, seat.Name)
	b.U16(11, uint16(seat.X*4+2))
	b.U16(12, uint16(seat.Y*4+2))
	b.U8(13, 8)
	hp := seat.HP
	b.U32(14, uint32(hp))
	maxHP := seat.MaxHP
	if maxHP == 0 {
		maxHP = hp
	}
	b.U32(15, uint32(maxHP))
	if formation {
		b.Q(16, seat.CID)
		if seat.Sex == 1 || seat.Sex == 2 {
			b.U8(35, byte(seat.Sex))
		}
		for i, tpl := range seat.Outfit.Templates {
			b.U32(byte(21+i), tpl)
		}
		// An explicit zero distinguishes an empty slot from older gates.
		b.U32(36, seat.Outfit.Offhand)
		if seat.Outfit.Broken != 0 {
			b.U8(38, seat.Outfit.Broken)
		}
		if seat.Outfit.Cloak != 0 {
			b.U32(39, seat.Outfit.Cloak)
		}
		if seat.Outfit.Grade > 0 {
			b.U8(27, seat.Outfit.Grade)
			b.U8(28, seat.Outfit.Plus)
		}
		for i, plus := range seat.Outfit.Armour {
			if plus != 0 {
				// Legacy tag 34 also carries the hero ID. Never duplicate it.
				if i == 5 && seat.Outfit.Legend != 0 {
					b.U8(37, plus)
				} else {
					b.U8(byte(29+i), plus)
				}
			}
		}
	}
	if seat.StepTicks > 0 {
		// Q(16) also occupies tag 17 for the high half of the character ID.
		b.U8(19, seat.StepTicks)
	}
	if seat.Layer != 0 {
		b.U8(20, seat.Layer)
	}
	if seat.StepOffset != 0 {
		b.U16(18, seat.StepOffset)
	}
	out, _ := b.Bytes()
	return out
}

func (n *nxConn) writeCells(a *actor, page int, holds, lockers []nxstore.Holding) int {
	if len(holds)+len(lockers) == 0 {
		return page
	}
	// Ordinary cells are 116 bytes plus optional grade, runes or chart.
	// n.write copies each body into its own frame before the next reset.
	b := wire.NewBuilder(144)
	for _, group := range [][]nxstore.Holding{holds, lockers} {
		for _, h := range group {
			b.Reset()
			n.write(wire.MsgCell, cellBody(&b, a, page, h))
			page++
		}
	}
	return page
}

func cellBody(b *wire.Builder, a *actor, page int, h nxstore.Holding) []byte {
	putP(b, a, page)
	b.Q(7, int64(h.Container))
	b.U32(9, uint32(h.Slot))
	b.U8(10, 1)
	b.Q(11, h.IID)
	b.Q(13, h.Rev)
	b.U32(15, uint32(h.Tpl))
	b.U32(16, 1)
	qty := h.Qty
	if qty < 1 {
		qty = 1
	}
	b.U32(17, uint32(qty))
	b.U8(18, byte(h.Plus))
	b.U32(19, uint32(h.Dur))
	b.U32(20, uint32(h.MaxDur))
	b.U16(21, 0)
	b.U8(22, byte(h.Bind))
	if h.Grade > 0 {
		b.U8(23, byte(h.Grade))
	}
	if h.Tpl == nxstore.FieldChart {
		_ = b.Str(26, h.Site.Map)
		b.U16(27, uint16(h.Site.X))
		b.U16(28, uint16(h.Site.Y))
	}
	if h.Jewel1 != 0 {
		b.U32(29, uint32(h.Jewel1))
		b.U32(30, uint32(h.Jewel2))
	}
	if h.Addition > 0 {
		b.U8(31, byte(h.Addition))
	}
	if traits := traitsFor(h).packed(); traits != 0 {
		b.U32(34, traits)
	}
	if unit := resaleUnit(h); unit > 0 {
		b.U32(33, uint32(unit))
	}
	if h.Rune1 != 0 {
		b.U32(24, uint32(h.Rune1))
		b.U32(25, uint32(h.Rune2))
	}
	out, _ := b.Bytes()
	return out
}

func memberBody(a *actor, note memberNote, nowMS int64) []byte {
	var b wire.Builder
	putP(&b, a, 0)
	b.Q(7, note.CID)
	b.Q(9, note.Party)
	b.Q(11, note.Rev)
	_ = b.Str(13, note.Name)
	role := byte(0)
	if note.Leader {
		role = 1
	}
	b.U8(14, role)
	b.U8(15, 0)
	b.U8(16, note.State)
	// Clients compare this field with their own SCENE map. Keep the
	// internal event and floor keys distinct until we know both players
	// share a room. A solo tower run also uses the camp's public map.
	area := note.MapKey
	switch {
	case a.climb != nil && area == a.mapKey:
		area = ""
	case a.maze.ID != 0 && area == a.mapKey:
		area = a.wireMap()
	}
	_ = b.Str(17, area)
	b.U32(18, uint32(note.HP))
	b.U32(19, uint32(note.MaxHP))
	b.U32(20, uint32(note.Job))
	if note.State == 3 && note.HoldUntilMS > nowMS {
		b.U16(21, uint16(min(int64(60000), note.HoldUntilMS-nowMS)))
	}
	if note.State == 2 && note.InviteUntilMS > nowMS {
		b.U16(22, uint16(min(int64(30000), note.InviteUntilMS-nowMS)))
	}
	out, _ := b.Bytes()
	return out
}

func textBody(scene uint32, cid int64, name, text string) []byte {
	var b wire.Builder
	b.U32(1, scene)
	b.U8(2, 1)
	b.Q(3, cid)
	_ = b.Str(5, name)
	_ = b.Str(6, text)
	b.Q(7, 0)
	out, _ := b.Bytes()
	return out
}

func chatFields(body []byte) (scene uint32, channel byte, text string, ok bool) {
	fs, err := wire.Parse(body)
	if err != nil {
		return
	}
	m := wire.FieldMap(fs)
	if _, okReq := wire.U32(m[1]); !okReq {
		return
	}
	scene, ok1 := wire.U32(m[2])
	channel, ok2 := u8(m[3])
	if _, okDst := wire.U32(m[4]); !okDst {
		return
	}
	if _, okDst := wire.U32(m[5]); !okDst {
		return
	}
	text, ok3 := wire.Str(m[6])
	if _, okLink := wire.U32(m[7]); !okLink {
		return
	}
	if _, okLink := wire.U32(m[8]); !okLink {
		return
	}
	return scene, channel, text, ok1 && ok2 && ok3
}

func partyFields(body []byte) (scene uint32, verb byte, peer, party, rev int64, ok bool) {
	fs, err := wire.Parse(body)
	if err != nil {
		return
	}
	m := wire.FieldMap(fs)
	scene, ok1 := wire.U32(m[1])
	if _, okOp := wire.Str(m[2]); !okOp {
		return
	}
	if _, okLo := wire.U32(m[3]); !okLo {
		return
	}
	if _, okHi := wire.U32(m[4]); !okHi {
		return
	}
	party, okParty := qOf(m, 5)
	rev, okRev := qOf(m, 7)
	if !okParty || !okRev || party < 0 || rev < 0 {
		return
	}
	verb, ok2 := u8(m[9])
	lo, ok3 := wire.U32(m[10])
	hi, ok4 := wire.U32(m[11])
	if _, okObj := wire.U32(m[12]); !okObj {
		return
	}
	if _, okReady := u8(m[13]); !okReady {
		return
	}
	return scene, verb, contract.JoinQ(lo, hi), party, rev, ok1 && ok2 && ok3 && ok4
}

// Q16 and Q22 have different meanings for a bag swap, a forge, and
// engraving. Decode them once and let each action interpret its own pair.
type itemRequest struct {
	scene                          uint32
	verb                           byte
	srcBox, dstBox                 int64
	srcSlot, dstSlot, qty          uint32
	charRev, bagRev, iid, revision int64
	q16, q22                       int64
}

func itemFields(body []byte) (r itemRequest, ok bool) {
	m := itemFieldMap(body, 23)
	if m == nil {
		return
	}
	if r.scene, ok = wire.U32(m[1]); !ok {
		return
	}
	if _, ok = wire.Str(m[2]); !ok {
		return
	}
	if r.charRev, ok = qOf(m, 3); !ok {
		return
	}
	if r.bagRev, ok = qOf(m, 5); !ok {
		return
	}
	if r.verb, ok = u8(m[7]); !ok {
		return
	}
	if r.iid, ok = qOf(m, 8); !ok {
		return
	}
	if r.revision, ok = qOf(m, 10); !ok {
		return
	}
	if r.qty, ok = wire.U32(m[12]); !ok {
		return
	}
	if r.srcBox, ok = qOf(m, 13); !ok {
		return
	}
	if r.srcSlot, ok = wire.U32(m[15]); !ok {
		return
	}
	if r.q16, ok = qOf(m, 16); !ok {
		return
	}
	mode, ok := u8(m[18])
	if !ok {
		return
	}
	if r.dstBox, ok = qOf(m, 19); !ok {
		return
	}
	if r.dstSlot, ok = wire.U32(m[21]); !ok {
		return
	}
	if r.q22, ok = qOf(m, 22); !ok {
		return
	}
	switch r.verb {
	case 11, 12, 14, 15:
		// Older clients send one, current clients echo the selected
		// stack. Its exact size is checked by the material transaction.
		ok = r.qty >= 1 && r.qty <= 999 && mode == 0
	case 13:
		// The powder preview confirms one piece and has no destination.
		ok = r.qty == 1 && mode == 0
	case 21, 23:
		ok = r.qty == 0 && mode == 0 && r.srcBox == nxstore.BoxBag && r.dstBox == nxstore.BoxBag && r.srcSlot == 0 && r.dstSlot == 0 && r.iid == 0 && r.revision == 0 && r.q16 == 0 && r.q22 == 0
	case 24, 25:
		ok = r.qty == 1 && mode == 0 && r.srcBox == 0 && r.dstBox == 0 && r.iid == 0 && (r.verb == 24 || (r.q16 > 0 && r.q22 > 0))
	case 22:
		ok = r.qty == 1 && mode == 0 && r.srcBox == 0 && r.dstBox == 0 && r.srcSlot == 0 && r.dstSlot > 0 && r.dstSlot <= uint32(len(coachMaps)+len(trainingStops)) && r.iid == 0 && r.revision == 0 && r.q16 > 0 && r.q22 > 0
	case 20:
		ok = r.qty >= 1 && r.qty <= 99 && mode == 0 && r.srcBox == nxstore.BoxBag && r.iid > 0 && r.revision > 0 && r.dstBox == 0 && r.dstSlot <= 3 && r.q16 == 0 && r.q22 == 0
	case 18, 19:
		validQty := r.verb == 18 && r.qty == 0 || r.verb == 19 && r.qty == 1
		ok = validQty && mode == 0 && r.q16 == 0 && r.q22 == 0
	}
	return
}

func statsFields(body []byte) (scene uint32, mode byte, target progress.Axes, token statsToken, ok bool) {
	fs, err := wire.Parse(body)
	if err != nil {
		return
	}
	m := wire.FieldMap(fs)
	scene, ok = wire.U32(m[1])
	if !ok {
		return
	}
	if _, ok = wire.Str(m[2]); !ok {
		return
	}
	if token.charRev, ok = qOf(m, 3); !ok {
		return
	}
	mode, ok = u8(m[5])
	if !ok {
		return
	}
	strN, ok1 := wire.U16(m[6])
	agiN, ok2 := wire.U16(m[7])
	vitN, ok3 := wire.U16(m[8])
	spiN, ok4 := wire.U16(m[9])
	var ok5, ok6 bool
	token.quote, ok5 = qOf(m, 10)
	token.revision, ok6 = qOf(m, 12)
	if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 {
		ok = false
		return
	}
	target = progress.Axes{int(strN), int(agiN), int(vitN), int(spiN)}
	return scene, mode, target, token, true
}

func qPresent(m map[byte]wire.Field, tag byte) bool {
	_, ok1 := wire.U32(m[tag])
	_, ok2 := wire.U32(m[tag+1])
	return ok1 && ok2
}

func qOf(m map[byte]wire.Field, tag byte) (int64, bool) {
	lo, ok1 := wire.U32(m[tag])
	hi, ok2 := wire.U32(m[tag+1])
	if !ok1 || !ok2 {
		return 0, false
	}
	return contract.JoinQ(lo, hi), true
}

// A group has five social slots, but departures take a fixed copy of one
// to three members. The party number alone cannot admit a replacement.
func (c *cityParties) departure(cid int64) (int64, []int64, int) {
	if c == nil {
		return 0, []int64{cid}, 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	pid := c.who[cid]
	if pid == 0 {
		return 0, []int64{cid}, 0
	}
	slot := c.parties[pid]
	if slot == nil {
		return 0, nil, contract.CodeBusy
	}
	frozen, ok := night.LockSmall(slot.p.Members)
	if !ok {
		return 0, nil, contract.CodeFull
	}
	roster := make([]int64, 0, len(frozen))
	for _, id := range frozen {
		peer, err := strconv.ParseInt(id, 10, 64)
		if err != nil || peer <= 0 || c.who[peer] != pid {
			return 0, nil, contract.CodeBusy
		}
		roster = append(roster, peer)
	}
	slices.Sort(roster)
	if !slices.Contains(roster, cid) {
		return 0, nil, contract.CodeBusy
	}
	return pid, roster, 0
}
