package gate

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/directory"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/sim"
	"reliquia/server/internal/wire"
)

// NxServer 是 M0 的 next 入口。不接受 proto 1，不开放 char_enter。
type NxServer struct {
	elevation   *elevation
	ln          net.Listener
	http        *http.Server
	health      net.Listener
	dir         *directory.Directory
	world       string
	rules       string
	cap         *sim.Capital
	pack        *dataspec.NextPack
	closeOnce   sync.Once
	closeErr    error
	workers     sync.WaitGroup
	mu          sync.Mutex
	sockets     map[net.Conn]struct{} // Covers handshakes too. Nil after shutdown starts.
	saveErr     error
	conns       map[uint64]*nxConn
	parties     *cityParties
	presenceMu  sync.Mutex
	fieldHolds  fieldHolds
	roadClock   uint64
	sharedUntil atomic.Int64
	roadMu      sync.Mutex
	roads       map[uint32]*roadRoom
	nextRoad    uint32
	rescue      rescueWorld
	hitRoster   map[int]attackers
	firstHit    map[int]*huntClaim
	threat      map[int]threatWindow
	fieldMu     sync.Mutex
	mazes       map[int64]*mazeEvent
	hydraEID    uint32
	mazeRev     atomic.Uint64
	mazeCleanup bool
	freeMobs    []int
	views       map[string]mobView
	mobKeys     []mobViewKey
	mobRevision uint32
	windTarget  map[int]int64
	mobs        []night.MobActor
	mobStop     chan struct{}

	// Immutable after primeMobs. Excludes event and private slots.
	practiceSpots []practiceSpot
	zoneMobs      map[string][]int
	eventStart    int

	// 仅未拾取的地面件留在内存。已拾取的暂存物由 nxstore 保存。
	groundMu     sync.Mutex
	ground       []groundItem
	groundNext   int64
	groundSerial uint64
	groundRev    map[string]uint64
}

type NxConfig struct {
	Terrain3D string
	World     string
	Maps      string
	Addr      string
	HTTPAddr  string
	Pack      *dataspec.NextPack
	Dir       *directory.Directory
}

func ListenNx(cfg NxConfig) (*NxServer, error) {
	if cfg.Pack == nil || cfg.Dir == nil {
		return nil, fmt.Errorf("next: 缺规则包或名册")
	}
	if cfg.Maps != "" && cfg.Maps != cfg.Pack.SpawnMap {
		return nil, fmt.Errorf("next: -maps=%s 与开放图 %s 不符", cfg.Maps, cfg.Pack.SpawnMap)
	}
	if _, ok := cfg.Pack.Maps[cfg.Pack.SpawnMap]; !ok {
		return nil, fmt.Errorf("next: 未开放 %s", cfg.Pack.SpawnMap)
	}
	if err := cfg.Dir.PrepareSatchel(cfg.Pack.Items); err != nil {
		return nil, fmt.Errorf("next: 行囊物品表: %w", err)
	}
	var overlay *elevation
	if cfg.Terrain3D != "" {
		var err error
		overlay, err = loadElevation(cfg.Terrain3D, cfg.Pack.Terrain["royalia"])
		if err != nil {
			return nil, fmt.Errorf("terrain3d: %w", err)
		}
	}
	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return nil, err
	}
	// Fail before starting the simulation if the requested health port is busy.
	var health net.Listener
	if cfg.HTTPAddr != "" {
		health, err = net.Listen("tcp", cfg.HTTPAddr)
		if err != nil {
			ln.Close()
			return nil, fmt.Errorf("next: -http=%s: %w", cfg.HTTPAddr, err)
		}
	}
	s := &NxServer{
		elevation: overlay, ln: ln, health: health, dir: cfg.Dir, world: cfg.World,
		rules: cfg.Pack.RulesDigest, cap: sim.Start(), pack: cfg.Pack,
		sockets: map[net.Conn]struct{}{},
		conns:   map[uint64]*nxConn{},
		parties: newCityParties(),
	}
	s.primeMobs()
	if err := s.initRescue(time.Now().Unix()); err != nil {
		s.Close()
		return nil, err
	}
	if err := s.restoreEvents(time.Now().Unix()); err != nil {
		s.Close()
		return nil, err
	}
	s.mobStop = make(chan struct{})
	s.workers.Go(func() { s.runMobs(s.mobStop) })
	if health != nil {
		mux := http.NewServeMux()
		mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, "ok build=next rules=%s\n", s.rules)
		})
		s.http = &http.Server{
			Addr: health.Addr().String(), Handler: mux,
			ReadHeaderTimeout: 5 * time.Second,
			WriteTimeout:      5 * time.Second,
			IdleTimeout:       30 * time.Second,
		}
		s.workers.Go(func() { s.http.Serve(health) })
	}
	s.workers.Go(s.accept)
	return s, nil
}

func (s *NxServer) Addr() string { return s.ln.Addr().String() }

// HealthAddr reports the actual bound address, including an ephemeral port.
// It is empty when the health endpoint was not requested.
func (s *NxServer) HealthAddr() string {
	if s.health == nil {
		return ""
	}
	return s.health.Addr().String()
}

// Close waits for disconnect handling and final position writes before the
// caller releases the database session. Repeated callers share the result.
func (s *NxServer) Close() error {
	s.closeOnce.Do(func() {
		// An in-flight Accept either registered its socket or sees nil.
		// Never hold mu while closing connections or waiting for players.
		s.mu.Lock()
		sockets := s.sockets
		s.sockets = nil
		s.mu.Unlock()
		listenErr := s.ln.Close()
		if s.mobStop != nil {
			close(s.mobStop)
		}
		s.cap.Stop()
		for c := range sockets {
			c.Close()
		}
		if s.http != nil {
			s.http.Close()
		}
		if s.health != nil {
			// Close can run before Serve has registered the listener.
			s.health.Close()
		}
		s.workers.Wait()
		s.closeErr = errors.Join(listenErr, s.saveErr)
	})
	return s.closeErr
}

func (s *NxServer) track(n *nxConn) {
	n.publishMap()
	s.mu.Lock()
	s.conns[n.conn] = n
	s.mu.Unlock()
}

func (s *NxServer) untrack(n *nxConn) {
	s.mu.Lock()
	delete(s.conns, n.conn)
	s.mu.Unlock()
}

func (s *NxServer) accept() {
	for {
		c, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		if s.sockets == nil {
			s.mu.Unlock()
			c.Close()
			return
		}
		s.sockets[c] = struct{}{}
		s.mu.Unlock()
		s.workers.Go(func() {
			s.serve(c)
			s.mu.Lock()
			delete(s.sockets, c)
			s.mu.Unlock()
		})
	}
}

type nxConn struct {
	c             net.Conn
	buf           []byte
	out           chan []byte
	writer        sync.WaitGroup
	seq           uint16
	aid           int64
	conn          uint64
	s             *NxServer
	mu            sync.Mutex
	offered       uint32
	act           *actor
	lastPublicMap string
	deliveryMap   atomic.Pointer[string] // Current public map, independent of the last movement broadcast.
	roadID        uint32
	roadOcc       string
	roadRecorded  bool
	tickStop      chan struct{}
}

func (s *NxServer) serve(c net.Conn) {
	nc := &nxConn{c: c, s: s, conn: s.dir.BindConn()}
	defer nc.writer.Wait()
	defer c.Close() // Only the connection owner interrupts an in-flight Write.
	defer nc.disconnected()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	f, err := nc.read()
	if err != nil || f.ID != wire.MsgHello {
		return
	}
	fs, err := wire.Parse(f.Body)
	if err != nil || len(fs) < 1 {
		return
	}
	ver, ok := wire.U16(fs[0])
	if !ok || ver != contract.NextWire {
		nc.send(wire.MsgRedirect, u16field(1, 1))
		return
	}
	nc.send(wire.MsgWelcome, welcomeBody(s))
	f, err = nc.read()
	if err != nil || f.ID != wire.MsgCaps {
		return
	}
	offered, ok := offeredCaps(s, f.Body)
	if !ok {
		nc.send(wire.MsgRedirect, u16field(1, 2))
		return
	}
	nc.offered = offered
	nc.send(wire.MsgReady, readyBody(s, offered))
	f, err = nc.read()
	if err != nil {
		return
	}
	var out directory.Outcome
	switch f.ID {
	case wire.MsgReg:
		login, pass, _, ok := authFields(f.Body)
		if !ok {
			nc.send(wire.MsgError, errBody(contract.CodeFormat, "格式不对"))
			return
		}
		out, err = s.dir.Register(login, pass)
	case wire.MsgLogin:
		login, pass, token, ok := authFields(f.Body)
		if !ok {
			nc.send(wire.MsgError, errBody(contract.CodeFormat, "格式不对"))
			return
		}
		out, err = s.dir.Login(login, pass, token)
	default:
		nc.send(wire.MsgReject, rejectBody(0, nil, contract.CodePhase, 0, 0))
		return
	}
	if err != nil || !out.OK {
		code := out.Code
		if code == 0 {
			code = contract.CodeFormat
		}
		nc.send(wire.MsgError, errBody(code, "登录没有完成"))
		return
	}
	nc.aid = out.Account.AID
	isNew := byte(0)
	if out.IsNew {
		isNew = 1
	}
	nc.send(wire.MsgAuthOK, authOKBody(out.Account.Login, out.Account.Token, out.Account.TokenVer, isNew))
	_ = c.SetDeadline(time.Time{})
	roster, err := s.dir.Roster(nc.aid)
	if err != nil {
		return
	}
	nc.sendPerson(0, roster)
	// 握手拒绝等短回复同步写完。在场连接只入队，避免持锁等网络。
	stopWriter := nc.startWriter()
	defer stopWriter()
	s.track(nc)

	nc.loop()
}

func (n *nxConn) loop() {
	for {
		f, err := n.read()
		if err != nil {
			return
		}
		if f.ID != wire.MsgPing && f.ID != wire.MsgLeave {
			n.mu.Lock()
			waiting := n.act != nil && n.act.downUntil > 0
			n.mu.Unlock()
			if waiting && f.ID != wire.MsgAction {
				n.send(wire.MsgReject, rejectBody(0, nil, contract.CodeUnmet, 0, 0))
				continue
			}
		}
		if f.ID == wire.MsgRoadTool {
			n.handleRoadTool(f.Body)
			continue
		}
		if f.ID == wire.MsgRoadInput {
			n.handleRoadInput(f.Body)
			continue
		}
		if f.ID != wire.MsgPing && f.ID != wire.MsgLeave {
			n.mu.Lock()
			inRoad := n.roadID != 0
			n.mu.Unlock()
			if inRoad {
				n.send(wire.MsgReject, rejectBody(0, nil, contract.CodePhase, 0, 0))
				continue
			}
		}
		switch f.ID {
		case wire.MsgGear:
			n.handleGear(f.Body)
		case wire.MsgRescue:
			n.handleRescue(f.Body)
		case wire.MsgTreasure:
			n.handleTreasure(f.Body)
		case wire.MsgRoster:
			rev, page := rosterReq(f.Body)
			roster, err := n.s.dir.Roster(n.aid)
			if err != nil {
				return
			}
			if rev != 0 && rev != roster.Account.RosterRev {
				n.send(wire.MsgReject, rejectBody(0, nil, contract.CodeRevision, 2, roster.Account.RosterRev))
				continue
			}
			n.sendPerson(page, roster)
		case wire.MsgCreate:
			op, rev, name, look, sex, job, track, template, multi, ok := createReq(f.Body)
			if !ok {
				n.send(wire.MsgReject, rejectBody(0, op, contract.CodeFormat, 0, 0))
				continue
			}
			if multi && !contract.SupportsSatchel(n.offered) {
				n.send(wire.MsgReject, rejectBody(0, op, contract.CodeCaps, 0, 0))
				continue
			}
			var out directory.Outcome
			switch {
			case track == contract.TrackNormal && template == 0:
				out, err = n.s.dir.CreateWithSatchel(n.aid, op, rev, name, look, sex, job, multi)
			case track == contract.TrackHero && name == "" && look == 0 && sex == 0 && job == 0:
				out, err = n.s.dir.CreateHeroWithSatchel(n.aid, op, rev, template, multi)
			default:
				n.send(wire.MsgReject, rejectBody(0, op, contract.CodeClosed, 0, 0))
				continue
			}
			if err != nil {
				return
			}
			if !out.OK {
				n.send(wire.MsgReject, rejectBody(0, op, out.Code, 0, 0))
				continue
			}
			n.send(wire.MsgReceipt, receiptBody(out.Receipt))
		case wire.MsgSelect:
			if !n.selectPlayer(f.Body) {
				return
			}
		case wire.MsgLeave:
			if !n.leavePlayer(f.Body) {
				return
			}
		case wire.MsgMove:
			n.onMove(f.Body)
		case wire.MsgAction:
			n.onAction(f.Body)
		case wire.MsgInteract:
			n.onInteract(f.Body)
			n.s.fan(n)
		case wire.MsgDirectSale:
			n.onDirectSale(f.Body)
		case wire.MsgPrice:
			n.onPrice(f.Body)
		case wire.MsgConfirm:
			n.onConfirm(f.Body)
		case wire.MsgQuest:
			n.onQuest(f.Body)
		case wire.MsgDrink:
			n.onDrink(f.Body)
		case wire.MsgPick:
			n.onPick(f.Body)
		case wire.MsgPing:
			n.onPing(f.Body)
		case wire.MsgItem:
			n.onItem(f.Body)
		case wire.MsgStats:
			n.onStats(f.Body)
		case wire.MsgChat:
			n.onChat(f.Body)
		case wire.MsgParty:
			n.onParty(f.Body)
		case wire.MsgQuery:
			op := bytesAt(f.Body, 2)
			out, err := n.s.dir.Query(n.aid, op)
			if err != nil {
				return
			}
			n.send(wire.MsgReceipt, receiptBody(out.Receipt))
		case wire.MsgStatus:
			n.send(wire.MsgPresence, presenceBody(0, directory.Outcome{State: contract.StateRoster}))
		default:
			n.send(wire.MsgReject, rejectBody(0, nil, contract.CodeClosed, 0, 0))
		}
	}
}

func (n *nxConn) sendPerson(page int, roster directory.Outcome) {
	people := roster.People
	pages := 1
	if len(people) > 0 {
		pages = len(people)
	}
	var b wire.Builder
	b.U32(1, 0)
	b.Q(2, roster.Account.RosterRev)
	b.U16(4, uint16(pages))
	b.U16(5, uint16(page))
	if len(people) == 0 || page < 0 || page >= len(people) {
		b.U8(6, 0)
		b.Q(7, 0)
		_ = b.Str(9, "")
		b.U8(10, 0)
		b.U32(11, 0)
		b.U32(12, 0)
		b.U8(13, 0)
		b.U32(14, 0)
		b.U16(15, 0)
		b.U8(16, 0)
		b.U32(17, 0)
		_ = b.Str(18, "")
		b.Q(19, 0)
		b.Q(21, 0)
	} else {
		p := people[page]
		b.U8(6, 1)
		b.Q(7, p.CID)
		_ = b.Str(9, p.Name)
		b.U8(10, byte(p.Track))
		if p.Track == contract.TrackHero {
			b.U32(11, uint32(p.Look))
		} else {
			b.U32(11, 0)
		}
		b.U32(12, uint32(p.Look))
		b.U8(13, byte(p.Sex))
		b.U32(14, uint32(p.Job))
		b.U16(15, uint16(p.Level))
		b.U8(16, byte(progress.Rank(p.Level)))
		b.U32(17, 1)
		_ = b.Str(18, p.MapKey)
		b.Q(19, p.CharRev)
		b.Q(21, 0)
		if p.Noa != 0 && n.offered&contract.BitMaze != 0 {
			b.U8(23, p.Noa)
		}
		if p.Satchel && contract.SupportsSatchel(n.offered) {
			b.U8(24, 1)
		}
	}
	body, _ := b.Bytes()
	n.send(wire.MsgPerson, body)
}

func (n *nxConn) read() (wire.Frame, error) {
	for {
		f, k, err := wire.Decode(n.buf)
		if err == nil {
			n.buf = n.buf[k:]
			return f, nil
		}
		if err != wire.ErrShort {
			return wire.Frame{}, err
		}
		tmp := make([]byte, 2048)
		_ = n.c.SetReadDeadline(time.Now().Add(30 * time.Second))
		rn, rerr := n.c.Read(tmp)
		if rn > 0 {
			n.buf = append(n.buf, tmp[:rn]...)
		}
		if rerr != nil {
			return wire.Frame{}, rerr
		}
	}
}

func (n *nxConn) send(id uint16, body []byte) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.write(id, body)
}

func (n *nxConn) write(id uint16, body []byte) {
	n.seq++
	frame, err := wire.Encode(id, n.seq, body)
	if err != nil {
		return
	}
	if n.out == nil {
		n.writeFrame(frame)
		return
	}
	select {
	case n.out <- frame:
	default:
		// 快照页、命中、回执不能单独丢。积压过多时断开，重连后完整同步。
		_ = n.c.Close()
	}
}

// 每连接一个有界 FIFO。网络写入只在此协程执行，不能占住角色锁。
// 其他协程可能仍持有此连接的快照，不能关闭 out。
func (n *nxConn) startWriter() func() {
	n.out = make(chan []byte, 256)
	stop := make(chan struct{})
	n.writer.Go(func() {
		// One private buffer, allocated only for a burst. Never wait for
		// another frame or retain a reference to a different connection.
		const maxFrames, maxBytes = 64, 8 << 10
		var batch []byte
		for {
			select {
			case <-stop:
				return
			case frame := <-n.out:
				// This goroutine is the only reader. Take at most the frames
				// already queued, leaving room for any legal next frame.
				if pending := min(len(n.out), maxFrames-1); pending > 0 {
					if batch == nil {
						batch = make([]byte, 0, maxBytes)
					}
					batch = append(batch[:0], frame...)
					for pending > 0 && maxBytes-len(batch) >= wire.HeadLen+wire.MaxBody {
						batch = append(batch, (<-n.out)...)
						pending--
					}
					frame = batch
				}
				// Both cases of the outer select can be ready on shutdown.
				select {
				case <-stop:
					return
				default:
				}
				if !n.writeFrame(frame) {
					return
				}
			}
		}
	})
	return func() { close(stop) }
}

func (n *nxConn) writeFrame(frame []byte) bool {
	// 超时可能已写出半帧，不能再接下一帧。
	if err := n.c.SetWriteDeadline(time.Now().Add(2 * time.Second)); err == nil {
		if count, err := n.c.Write(frame); err == nil && count == len(frame) {
			return true
		}
	}
	_ = n.c.Close()
	return false
}

func welcomeBody(s *NxServer) []byte {
	var b wire.Builder
	b.U32(1, 1)
	b.U32(2, uint32(s.cap.Tick()))
	_ = b.Str(3, s.rules)
	_ = b.Str(4, "")
	_ = b.Str(5, "")
	_ = b.Str(6, "next")
	b.U8(7, 1)
	_ = b.Str(8, "")
	_ = b.Str(9, "")
	out, _ := b.Bytes()
	return out
}

func readyBody(s *NxServer, offered uint32) []byte {
	var b wire.Builder
	_ = b.Str(1, s.world)
	b.U16(2, contract.NextWire)
	b.U32(3, contract.RequiredCaps)
	b.U32(4, offered&contract.SupportedCaps)
	_ = b.Str(5, s.rules)
	_ = b.Str(6, s.rules)
	_ = b.Str(7, s.rules)
	b.Q(8, time.Now().UnixMilli())
	b.U8(10, contract.TickHz)
	b.U8(11, contract.RosterCap)
	if offered&contract.BitItems != 0 {
		b.U8(27, 127) // rescue, town selection, Delphi, coaches, grid migration, extended shop
	} // rescue dialogue and scroll destinations
	if contract.SupportsSatchel(offered) {
		// Only manual swaps are available on the carried grid.
		const swap = 1
		b.U8(23, swap)
		b.U8(26, 1) // Explicit, one-way conversion of a legacy character.
	}
	if offered&contract.BitTraining != 0 {
		// Independent of the bag format and HUD. Older worlds can
		// report training points without applying the tier in combat.
		const directJobMastery, offhandBonus, accessories, fieldSales, mainHandReach = 1, 2, 4, 8, 16
		const fieldSlows = 128
		flags := byte(directJobMastery | offhandBonus | accessories | mainHandReach | fieldSlows)
		if offered&contract.BitItems != 0 {
			const guardSalvage = 64
			flags |= fieldSales | guardSalvage
		}
		b.U8(24, flags)
	}
	if offered&contract.BitFieldUI != 0 {
		const heroGroundStep, heroReturn, heroParry = 1, 2, 4
		b.U8(25, heroGroundStep|heroReturn|heroParry)
	}
	out, _ := b.Bytes()
	return out
}

func offeredCaps(s *NxServer, body []byte) (uint32, bool) {
	fs, err := wire.Parse(body)
	if err != nil {
		return 0, false
	}
	m := wire.FieldMap(fs)
	world, ok1 := wire.Str(m[1])
	wireVer, ok2 := wire.U16(m[2])
	offered, ok3 := wire.U32(m[3])
	if !ok1 || !ok2 || !ok3 {
		return 0, false
	}
	if world != s.world || wireVer != contract.NextWire {
		return 0, false
	}
	if offered&contract.RequiredCaps != contract.RequiredCaps {
		return 0, false
	}
	enabled := offered & contract.SupportedCaps
	if enabled&contract.BitItems == 0 {
		enabled &^= contract.BitSatchel
	}
	if enabled&contract.BitMobView == 0 {
		enabled &^= contract.BitRespawn
	}
	return enabled, true
}

func authFields(body []byte) (string, string, string, bool) {
	fs, err := wire.Parse(body)
	if err != nil {
		return "", "", "", false
	}
	m := wire.FieldMap(fs)
	name, ok1 := wire.Str(m[1])
	pass, ok2 := wire.Str(m[2])
	token, _ := wire.Str(m[3])
	return name, pass, token, ok1 && ok2
}

func authOKBody(name, token string, tokenVer int64, isNew byte) []byte {
	var b wire.Builder
	_ = b.Str(1, name)
	_ = b.Str(2, token)
	b.U32(3, uint32(tokenVer))
	b.U8(4, isNew)
	out, _ := b.Bytes()
	return out
}

func errBody(code int, msg string) []byte {
	var b wire.Builder
	b.U16(1, uint16(code))
	_ = b.Str(2, msg)
	out, _ := b.Bytes()
	return out
}

func u16field(tag byte, v uint16) []byte {
	var b wire.Builder
	b.U16(tag, v)
	out, _ := b.Bytes()
	return out
}

func rosterReq(body []byte) (int64, int) {
	fs, err := wire.Parse(body)
	if err != nil {
		return 0, 0
	}
	m := wire.FieldMap(fs)
	lo, ok1 := wire.U32(m[2])
	hi, ok2 := wire.U32(m[3])
	page, ok3 := wire.U16(m[4])
	if !ok1 || !ok2 || !ok3 {
		return 0, 0
	}
	return contract.JoinQ(lo, hi), int(page)
}

func createReq(body []byte) (op []byte, rev int64, name string, look, sex, job, track, template int, multi, ok bool) {
	fs, err := wire.Parse(body)
	if err != nil {
		return
	}
	m := wire.FieldMap(fs)
	opS, ok1 := wire.Str(m[1])
	lo, ok2 := wire.U32(m[2])
	hi, ok3 := wire.U32(m[3])
	name, ok4 := wire.Str(m[4])
	trackU, ok5 := u8(m[5])
	tpl, tplOK := u8(m[6])
	if _, present := m[6]; present && !tplOK {
		return
	}
	lookU, ok6 := wire.U32(m[7])
	sexU, ok7 := u8(m[8])
	jobU, ok8 := wire.U32(m[9])
	if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 || !ok7 || !ok8 {
		return
	}
	op, err = decodeHex(opS)
	if err != nil {
		return
	}
	if field, present := m[10]; present {
		layout, valid := u8(field)
		if !valid || layout > 1 {
			return
		}
		multi = layout == 1
	}
	return op, contract.JoinQ(lo, hi), name, int(lookU), int(sexU), int(jobU), int(trackU), int(tpl), multi, true
}

func rejectBody(req uint32, op []byte, code, retry int, rev int64) []byte {
	return rejectWithDelay(req, op, code, retry, rev, 0)
}

func putReject(b *wire.Builder, req uint32, op []byte, code, retry int, rev int64) {
	b.U32(1, req)
	_ = b.Str(2, hex32(op))
	b.U16(3, uint16(code))
	b.U8(4, byte(retry))
	b.Q(5, rev)
}

func rejectWithDelay(req uint32, op []byte, code, retry int, rev int64, ticks int) []byte {
	var b wire.Builder
	putReject(&b, req, op, code, retry, rev)
	if ticks > 0 {
		b.U16(8, uint16(ticks))
	}
	out, _ := b.Bytes()
	return out
}

func presenceBody(req uint32, out directory.Outcome) []byte {
	var b wire.Builder
	b.U32(1, req)
	b.U8(2, byte(out.State))
	b.Q(3, out.Person.CID)
	b.U32(5, out.Scene)
	b.U32(6, out.EID)
	_ = b.Str(7, out.Person.MapKey)
	body, _ := b.Bytes()
	return body
}

func selectReq(body []byte) (int64, int64, bool) {
	fs, err := wire.Parse(body)
	if err != nil {
		return 0, 0, false
	}
	m := wire.FieldMap(fs)
	lo, _ := wire.U32(m[2])
	hi, _ := wire.U32(m[3])
	clo, _ := wire.U32(m[4])
	chi, _ := wire.U32(m[5])
	take, _ := u8(m[6])
	return contract.JoinQ(clo, chi), contract.JoinQ(lo, hi), take == 1
}

func qAt(body []byte, tag byte) int64 {
	fs, err := wire.Parse(body)
	if err != nil {
		return 0
	}
	m := wire.FieldMap(fs)
	lo, _ := wire.U32(m[tag])
	hi, _ := wire.U32(m[tag+1])
	return contract.JoinQ(lo, hi)
}

func bytesAt(body []byte, tag byte) []byte {
	fs, err := wire.Parse(body)
	if err != nil {
		return nil
	}
	m := wire.FieldMap(fs)
	s, ok := wire.Str(m[tag])
	if !ok {
		return nil
	}
	b, err := decodeHex(s)
	if err != nil {
		return nil
	}
	return b
}

func decodeHex(s string) ([]byte, error) {
	if len(s) != 32 {
		return nil, io.ErrUnexpectedEOF
	}
	out := make([]byte, 16)
	for i := 0; i < 16; i++ {
		hi, ok1 := fromHex(s[i*2])
		lo, ok2 := fromHex(s[i*2+1])
		if !ok1 || !ok2 {
			return nil, io.ErrUnexpectedEOF
		}
		out[i] = hi<<4 | lo
	}
	return out, nil
}

func fromHex(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	default:
		return 0, false
	}
}

func u8(f wire.Field) (byte, bool) {
	if len(f.Val) != 1 {
		return 0, false
	}
	return f.Val[0], true
}

func receiptBody(r nxstore.Receipt) []byte {
	var b wire.Builder
	b.U32(1, 0)
	_ = b.Str(2, hex32(r.Op))
	b.U16(3, uint16(r.Kind))
	b.U8(4, byte(r.Status))
	b.U16(5, uint16(r.Code))
	b.Q(6, r.CID)
	b.Q(8, r.RosterRev)
	b.Q(10, 0)
	b.Q(12, r.Tx)
	b.U32(14, 0)
	out, _ := b.Bytes()
	return out
}

func hex32(b []byte) string {
	const hexdigits = "0123456789abcdef"
	if len(b) == 0 {
		return ""
	}
	out := make([]byte, len(b)*2)
	for i, c := range b {
		out[i*2] = hexdigits[c>>4]
		out[i*2+1] = hexdigits[c&0x0f]
	}
	return string(out)
}
