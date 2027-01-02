// Package directory 管名册与唯一在场。创建只写名册，选角后才占一个实体。
package directory

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"sync"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
)

type Outcome struct {
	Replaced uint64
	OK       bool
	Code     int
	Receipt  nxstore.Receipt
	Person   nxstore.Person
	People   []nxstore.Person
	Account  nxstore.Account
	State    int
	Scene    uint32
	EID      uint32
	IsNew    bool
}

// Outfit contains only public appearance data, never item IDs, inventory,
// revisions or socket contents. Weapon, helmet, chest, gloves, legs, boots.
type Outfit struct {
	Legend      byte
	Broken      byte // Bits 0..6 cover main hand, five armour pieces and cloak.
	Cloak       uint32
	Templates   [6]uint32
	Offhand     uint32   // Public template in slot 2, zero when empty.
	Armour      [6]uint8 // Head, torso, hands, legs, feet and cloak.
	Grade, Plus byte
}

type presence struct {
	Outfit     Outfit
	StepTicks  byte
	StepOffset uint16
	Layer      byte
	MapKey     string
	CID        int64
	Scene      uint32
	EID        uint32
	Conn       uint64
	X          int
	Y          int
	Job        int
	Sex        int
	HP         int
	MaxHP      int
	Name       string
	Until      time.Time
}

// Seat 是城里另一个人的可见投影。
type Seat struct {
	Outfit     Outfit
	StepTicks  byte
	StepOffset uint16
	Layer      byte
	MapKey     string
	CID        int64
	Name       string
	X          int
	Y          int
	Job        int
	Sex        int
	HP         int
	MaxHP      int
	EID        uint32
}

type Directory struct {
	db    *nxstore.DB
	mu    sync.Mutex
	live  map[int64]*presence
	byCID map[int64]*presence // Same seats as live, including reconnect reservations.
	scene uint32
	conn  uint64
	clock time.Time
}

func New(db *nxstore.DB) *Directory {
	return &Directory{db: db, live: map[int64]*presence{}, byCID: map[int64]*presence{}}
}

func (d *Directory) PrepareSatchel(items []dataspec.NextItem) error {
	return d.db.PrepareSatchel(items)
}

func (d *Directory) Register(login, pass string) (Outcome, error) {
	key, ok := contract.NormLogin(login)
	if !ok || pass == "" {
		return Outcome{Code: contract.CodeFormat}, nil
	}
	a, err := d.db.Register(key, nxstore.HashPass(pass))
	if err == nxstore.ErrExists {
		return Outcome{Code: contract.CodeName}, nil
	}
	if err != nil {
		return Outcome{}, err
	}
	return Outcome{OK: true, Account: a, IsNew: true}, nil
}

func (d *Directory) Login(login, pass, token string) (Outcome, error) {
	key, ok := contract.NormLogin(login)
	if !ok {
		return Outcome{Code: contract.CodeFormat}, nil
	}
	if token != "" {
		a, err := d.db.AuthToken(key, nxstore.HashToken(token))
		if err == nil {
			a.Token = token
			return Outcome{OK: true, Account: a}, nil
		}
		if err != nxstore.ErrAuth {
			return Outcome{}, err
		}
		if pass == "" {
			return Outcome{Code: contract.CodeOwner}, nil
		}
	}
	if pass == "" {
		return Outcome{Code: contract.CodeFormat}, nil
	}
	a, err := d.db.Login(key, nxstore.HashPass(pass))
	if err == nxstore.ErrAuth {
		return Outcome{Code: contract.CodeOwner}, nil
	}
	if err != nil {
		return Outcome{}, err
	}
	plain, ver, err := d.db.IssueToken(a.AID)
	if err != nil {
		return Outcome{}, err
	}
	a.Token = plain
	a.TokenVer = ver
	return Outcome{OK: true, Account: a}, nil
}

func (d *Directory) Roster(aid int64) (Outcome, error) {
	a, err := d.db.Account(aid)
	if err != nil {
		return Outcome{}, err
	}
	ps, err := d.db.People(aid)
	if err != nil {
		return Outcome{}, err
	}
	return Outcome{OK: true, Account: a, People: ps}, nil
}

func paramHash(aid int64, p nxstore.Person) []byte {
	// Preserve the original input bytes for every existing creation receipt.
	params := p.Name + "|" + itoa(aid) + "|" + itoa(int64(p.Look)) + "|" + itoa(int64(p.Sex)) + "|" + itoa(int64(p.Job))
	if p.Satchel {
		params += "|satchel=1"
	}
	sum := sha256.Sum256([]byte(params))
	return sum[:]
}

func itoa(v int64) string {
	return string(appendInt(nil, v))
}

func appendInt(dst []byte, v int64) []byte {
	if v == 0 {
		return append(dst, '0')
	}
	var buf [20]byte
	i := len(buf)
	u := v
	if u < 0 {
		u = -u
	}
	for u > 0 {
		i--
		buf[i] = byte('0' + u%10)
		u /= 10
	}
	if v < 0 {
		i--
		buf[i] = '-'
	}
	return append(dst, buf[i:]...)
}

func (d *Directory) Create(aid int64, op []byte, rev int64, name string, look, sex, job int) (Outcome, error) {
	return d.CreateWithSatchel(aid, op, rev, name, look, sex, job, false)
}

func (d *Directory) CreateWithSatchel(aid int64, op []byte, rev int64, name string, look, sex, job int, multi bool) (Outcome, error) {
	if len(op) != 16 {
		return Outcome{Code: contract.CodeFormat}, nil
	}
	display, ok := contract.NormChar(name)
	if !ok {
		return Outcome{Code: contract.CodeFormat}, nil
	}
	if !allowedLook(look, sex, job) {
		return Outcome{Code: contract.CodeClosed}, nil
	}
	tpl, ok := starterMainHand(job)
	if !ok {
		return Outcome{Code: contract.CodeClosed}, nil
	}
	town := "royalia"
	if job == 2 {
		town = "arcana"
	} else if job == 3 || job == 5 {
		town = "sylvan"
	}
	return d.create(aid, op, rev, nxstore.Person{
		Name: display, Track: contract.TrackNormal, Look: look, Sex: sex, Job: job, Level: 1, MapKey: town, Satchel: multi,
	}, tpl)
}

// CreateHero accepts only the beta template. Appearance, stats and gear are server-owned.
func (d *Directory) CreateHero(aid int64, op []byte, rev int64, template int) (Outcome, error) {
	return d.CreateHeroWithSatchel(aid, op, rev, template, false)
}

func (d *Directory) CreateHeroWithSatchel(aid int64, op []byte, rev int64, template int, multi bool) (Outcome, error) {
	job, level, _, offered := (night.Offer{Enabled: true}).Create(contract.TrackHero, template, 0)
	if !offered || len(op) != 16 {
		return Outcome{Code: contract.CodeClosed}, nil
	}
	return d.create(aid, op, rev, nxstore.Person{
		Name: night.Heroes[template].Name, Track: contract.TrackHero, Look: template, Sex: 2, Job: job, Level: level, MapKey: night.Heroes[template].City, Satchel: multi,
	}, night.Heroes[template].Weapon)
}

func (d *Directory) create(aid int64, op []byte, rev int64, person nxstore.Person, tpl int) (Outcome, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	hash := paramHash(aid, person)
	prev, found, err := d.db.FindReceipt(aid, op)
	if err != nil {
		return Outcome{}, err
	}
	if found {
		if bytes.Equal(prev.Hash, hash) {
			p, err := d.db.Person(prev.CID)
			if err != nil {
				return Outcome{}, err
			}
			return Outcome{OK: true, Receipt: prev, Person: p}, nil
		}
		return Outcome{Code: contract.CodeDiffOp, Receipt: prev}, nil
	}
	a, err := d.db.Account(aid)
	if err != nil {
		return Outcome{}, err
	}
	if rev != 0 && rev != a.RosterRev {
		return Outcome{Code: contract.CodeRevision}, nil
	}
	people, err := d.db.People(aid)
	if err != nil {
		return Outcome{}, err
	}
	if len(people) >= contract.RosterCap {
		return Outcome{Code: contract.CodeFull}, nil
	}
	if person.Track == contract.TrackHero {
		for _, p := range people {
			if p.Track == person.Track && p.Look == person.Look {
				return Outcome{Code: contract.CodeClaimed}, nil
			}
		}
	} else {
		taken, err := d.db.NameTaken(stringsLower(person.Name))
		if err != nil {
			return Outcome{}, err
		}
		if taken {
			return Outcome{Code: contract.CodeName}, nil
		}
	}
	var extra [][2]int
	if origin, ok := progress.OriginOf(person.Job, person.Sex); ok && person.Track == contract.TrackNormal {
		extra = append(extra, [2]int{origin.Tpl, origin.Slot})
	}
	r, err := d.db.CreatePerson(aid, op, hash, person, tpl, 1, extra...)
	if err != nil {
		return Outcome{}, err
	}
	p, err := d.db.Person(r.CID)
	if err != nil {
		return Outcome{}, err
	}
	return Outcome{OK: true, Receipt: r, Person: p}, nil
}

func stringsLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

// starterMainHand 是 I01 普通出生的本职 1 级主手，创建后穿在槽 1。
// 职业号 1 战士、2 法师、3 弓手对应展开序 k=1、3、2。
func starterMainHand(job int) (int, bool) {
	switch job {
	case 1:
		return 1001001, true
	case 2:
		return 1003001, true
	case 3:
		return 1002001, true
	case 4, 5:
		return 1000001 + job*1000, true
	default:
		return 0, false
	}
}

func allowedLook(look, sex, job int) bool {
	switch job {
	case 1: // 圣骑士、剑士共用近战技能树
		return (sex == 1 && look == 1) || (sex == 2 && look == 2)
	case 2, 5:
		return sex == 1 && look == 1
	case 4:
		return sex == 2 && look == 2
	case 3:
		// Look 2 is the original female archer. Keep existing clients and saves valid.
		return sex == 2 && (look == 2 || look == 3)
	default:
		return false
	}
}

func (d *Directory) BindConn() uint64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.conn++
	return d.conn
}

func (d *Directory) DropConn(id uint64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.sweepLocked()
	for _, p := range d.live {
		if p.Conn == id {
			p.Conn = 0
			p.Until = d.now().Add(60 * time.Second)
		}
	}
}

func (d *Directory) now() time.Time {
	if !d.clock.IsZero() {
		return d.clock
	}
	return time.Now()
}

func (d *Directory) sweepLocked() {
	now := d.now()
	for aid, p := range d.live {
		if p.Conn == 0 && !p.Until.IsZero() && !now.Before(p.Until) {
			delete(d.byCID, p.CID)
			delete(d.live, aid)
		}
	}
}

// At 把目录时钟拨到 t 并清掉已经到期的断线座位。测试用来走完 60 秒。
func (d *Directory) At(t time.Time) {
	d.mu.Lock()
	d.clock = t
	d.sweepLocked()
	d.mu.Unlock()
}

// PeerEID names another player only for the lifetime of a selection.
// Keep player visuals in a positive 31-bit range separate from self (1)
// and the small target indices used for monsters. Identity is still CID.
func PeerEID(scene uint32) uint32 {
	const base = uint32(1 << 30)
	return base | (scene & (base - 1))
}

// Normally the first candidate is free. On wraparound, a live or held seat
// may still use the same public ID. Selection already holds the directory lock.
func (d *Directory) advanceSceneLocked() {
next:
	for {
		d.scene++
		if d.scene == 0 {
			continue
		}
		for _, seat := range d.live {
			if PeerEID(seat.Scene) == PeerEID(d.scene) {
				continue next
			}
		}
		return
	}
}

func (d *Directory) Select(aid, cid, rev int64, take bool, conn uint64) (Outcome, error) {
	return d.SelectWithCaps(aid, cid, rev, take, conn, 0)
}

// ActiveConn identifies the controller to quiesce before a takeover. The gate
// serializes selection and teardown. Held seats have no controller.
func (d *Directory) ActiveConn(aid, cid int64) uint64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	if cur := d.live[aid]; cur != nil && cur.CID == cid {
		return cur.Conn
	}
	return 0
}

func (d *Directory) SelectWithCaps(aid, cid, rev int64, take bool, conn uint64, enabled uint32) (Outcome, error) {
	p, err := d.db.Person(cid)
	if err == sql.ErrNoRows {
		return Outcome{Code: contract.CodeMissing}, nil
	}
	if err != nil {
		return Outcome{}, err
	}
	if p.AID != aid {
		return Outcome{Code: contract.CodeOwner}, nil
	}
	// Refuse incompatible clients before they can reserve or replace a seat.
	if p.Satchel && !contract.SupportsSatchel(enabled) {
		return Outcome{Code: contract.CodeCaps}, nil
	}
	a, err := d.db.Account(aid)
	if err != nil {
		return Outcome{}, err
	}
	if rev != 0 && rev != a.RosterRev {
		return Outcome{Code: contract.CodeRevision}, nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.sweepLocked()
	if cur, ok := d.live[aid]; ok {
		if cur.CID == cid && cur.Conn == conn {
			return Outcome{OK: true, Person: p, State: contract.StateLive, Scene: cur.Scene, EID: cur.EID}, nil
		}
		if cur.CID == cid && take {
			replaced := cur.Conn
			cur.Conn = conn
			cur.Until = time.Time{}
			cur.Name = p.Name
			return Outcome{Replaced: replaced, OK: true, Person: p, State: contract.StateLive, Scene: cur.Scene, EID: cur.EID}, nil
		}
		if cur.CID != cid {
			return Outcome{Code: contract.CodeLeave}, nil
		}
		return Outcome{Code: contract.CodeBusy}, nil
	}
	d.advanceSceneLocked()
	cur := &presence{MapKey: p.MapKey, CID: cid, Scene: d.scene, EID: 1, Conn: conn, X: p.X, Y: p.Y, Job: p.Job, Sex: p.Sex, Name: p.Name}
	d.live[aid], d.byCID[cid] = cur, cur
	return Outcome{OK: true, Person: p, State: contract.StateLive, Scene: cur.Scene, EID: cur.EID}, nil
}

func (d *Directory) Leave(aid, cid int64, conn uint64) (Outcome, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	cur, ok := d.live[aid]
	if !ok || cur.CID != cid || cur.Conn != conn {
		return Outcome{Code: contract.CodeScene}, nil
	}
	delete(d.byCID, cid)
	delete(d.live, aid)
	return Outcome{OK: true, State: contract.StateRoster}, nil
}

func (d *Directory) Query(aid int64, op []byte) (Outcome, error) {
	r, found, err := d.db.FindReceipt(aid, op)
	if err != nil {
		return Outcome{}, err
	}
	if !found {
		return Outcome{Code: 0, Receipt: nxstore.Receipt{Status: 4}}, nil
	}
	return Outcome{OK: true, Receipt: r}, nil
}

func (d *Directory) Transfer(fromAID int64, op []byte, iid, toCID, expectRev int64) (Outcome, error) {
	if len(op) != 16 || iid == 0 || toCID == 0 {
		return Outcome{Code: contract.CodeFormat}, nil
	}
	hash := moveHash(iid, toCID, expectRev)
	prev, found, err := d.db.FindReceipt(fromAID, op)
	if err != nil {
		return Outcome{}, err
	}
	if found {
		if bytes.Equal(prev.Hash, hash) {
			return Outcome{OK: true, Receipt: prev}, nil
		}
		return Outcome{Code: contract.CodeDiffOp, Receipt: prev}, nil
	}
	r, err := d.db.MoveHolding(fromAID, op, hash, iid, toCID, expectRev)
	if err == nxstore.ErrSpace {
		return Outcome{Code: contract.CodeSpace}, nil
	}
	if err == nxstore.ErrRange {
		return Outcome{Code: contract.CodeRange}, nil
	}
	if err == nxstore.ErrMissing {
		return Outcome{Code: contract.CodeMissing}, nil
	}
	if err == nxstore.ErrRevision {
		return Outcome{Code: contract.CodeRevision}, nil
	}
	if err == nxstore.ErrOwner {
		return Outcome{Code: contract.CodeOwner}, nil
	}
	if err == nxstore.ErrBound {
		return Outcome{Code: contract.CodeBound}, nil
	}
	if err != nil {
		return Outcome{}, err
	}
	return Outcome{OK: true, Receipt: r}, nil
}

func (d *Directory) Credit(aid, cid, expect, delta int64) (Outcome, error) {
	p, err := d.db.Person(cid)
	if err == sql.ErrNoRows {
		return Outcome{Code: contract.CodeMissing}, nil
	}
	if err != nil {
		return Outcome{}, err
	}
	if p.AID != aid {
		return Outcome{Code: contract.CodeOwner}, nil
	}
	if _, err := d.db.AddCoin(cid, expect, delta); err != nil {
		if err == nxstore.ErrRevision {
			return Outcome{Code: contract.CodeRevision}, nil
		}
		if err == nxstore.ErrMissing {
			return Outcome{Code: contract.CodeMissing}, nil
		}
		return Outcome{}, err
	}
	return Outcome{OK: true}, nil
}

func moveHash(iid, toCID, expectRev int64) []byte {
	sum := sha256.Sum256([]byte(itoa(iid) + "|" + itoa(toCID) + "|" + itoa(expectRev)))
	return sum[:]
}

func (d *Directory) Wallet(cid int64) (int64, int64, error) {
	return d.db.Wallet(cid)
}

func (d *Directory) SavePlace(cid int64, mapKey string, x, y, board, hp int, layer byte) error {
	return d.db.SaveLayer(cid, mapKey, x, y, board, hp, layer)
}

func (d *Directory) Training(cid int64) (nxstore.TrainingState, error) {
	return d.db.TrainingState(cid)
}

func (d *Directory) TrainGroup(cid int64, r progress.Reward, peers map[int64]int, recoveredHP int, hands *nxstore.CastHands) (nxstore.TrainingState, error) {
	return d.db.TrainGroupState(cid, r, peers, recoveredHP, hands)
}

func (d *Directory) Train(cid int64, r progress.Reward) (progress.Training, error) {
	return d.db.Train(cid, r)
}

func (d *Directory) Trail(cid int64) (hp, beasts, fangs, kit int, err error) {
	return d.db.Trail(cid)
}

func (d *Directory) SaveTrail(cid int64, beasts, fangs, kit int) error {
	return d.db.SaveTrail(cid, beasts, fangs, kit)
}

// Validate the finisher. Helper IDs come only from the server's hit ledger
// and the presence snapshot captured for this kill.
func (d *Directory) AddBossProof(aid, cid int64, conn uint64, proof int, helpers ...int64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.controlsRoad(aid, cid, conn) {
		return nxstore.ErrMissing
	}
	return d.db.AddBossProof(cid, proof, helpers...)
}

func (d *Directory) ClaimHuntBook(aid, cid int64, conn uint64, slot, tpl int) (int64, bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.controlsRoad(aid, cid, conn) {
		return 0, false, nxstore.ErrMissing
	}
	return d.db.ClaimHuntBook(cid, slot, tpl)
}

func (d *Directory) Give(cid int64, tpl int) (int64, error) {
	return d.db.Give(cid, tpl)
}

func (d *Directory) Salvage(aid, cid int64, conn uint64, quote nxstore.SalvageQuote) (int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.controlsRoad(aid, cid, conn) {
		return 0, nxstore.ErrOwner
	}
	return d.db.Salvage(cid, quote)
}

func (d *Directory) Engrave(aid, cid int64, conn uint64, op nxstore.Etch, rules dataspec.NextRuneRules) (int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.controlsRoad(aid, cid, conn) {
		return 0, nxstore.ErrOwner
	}
	return d.db.Engrave(cid, op, rules)
}

func (d *Directory) GiveDrop(cid int64, tpl, bind, grade, plus int) (int64, error) {
	return d.db.GiveDrop(cid, tpl, bind, grade, plus)
}

func (d *Directory) GiveBound(cid int64, tpl, bind int) (int64, error) {
	return d.db.GiveBound(cid, tpl, bind)
}

func (d *Directory) GrantCoin(cid, delta int64) (int64, int64, error) {
	return d.db.GrantCoin(cid, delta)
}

func (d *Directory) GrantPartyCoin(members []int64, delta int64) ([]nxstore.PartyWallet, error) {
	return d.db.GrantPartyCoin(members, delta)
}

func (d *Directory) GrantPartyCoinBatch(shares []nxstore.PartyShare) ([]nxstore.PartyWallet, error) {
	return d.db.GrantPartyCoinBatch(shares)
}

func (d *Directory) LiveCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.sweepLocked()
	return len(d.live)
}

func (d *Directory) Note(cid int64, x, y, hp, maxHP int, name, mapKey string, stepTicks byte, stepOffset uint16, level byte, outfit Outfit) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if p := d.byCID[cid]; p != nil && p.Conn != 0 {
		p.X, p.Y, p.HP, p.MaxHP = x, y, hp, maxHP
		p.StepTicks = stepTicks
		p.StepOffset = stepOffset
		p.Layer = level
		p.Outfit = outfit
		p.MapKey = mapKey
		if name != "" {
			p.Name = name
		}
	}
}

func (d *Directory) Seen(except int64) []Seat {
	return d.seen(except, "")
}

// FilterPartyOnMap keeps only live, same-map CIDs in the caller's party map.
// The active source is already known and may not have published a map yet.
func (d *Directory) FilterPartyOnMap(source int64, key string, roster map[int64]int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for id := range roster {
		if id == source {
			continue
		}
		if p := d.byCID[id]; p == nil || p.Conn == 0 || p.MapKey == "" || p.MapKey != key {
			delete(roster, id)
		}
	}
}

// SeenOnMap filters by the internal map key before copying public seats.
// A private actor with an empty map has no peers.
func (d *Directory) SeenOnMap(except int64, mapKey string) []Seat {
	if mapKey == "" {
		return nil
	}
	return d.seen(except, mapKey)
}

func (d *Directory) seen(except int64, mapKey string) []Seat {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []Seat
	for _, p := range d.live {
		if p.CID == except || p.Conn == 0 || p.MapKey == "" || mapKey != "" && p.MapKey != mapKey {
			continue
		}
		out = append(out, Seat{
			Outfit: p.Outfit,
			MapKey: p.MapKey, CID: p.CID, Name: p.Name, X: p.X, Y: p.Y, Job: p.Job, Sex: p.Sex,
			HP: p.HP, MaxHP: p.MaxHP, StepTicks: p.StepTicks, StepOffset: p.StepOffset, Layer: p.Layer,
			EID: PeerEID(p.Scene),
		})
	}
	return out
}

func (d *Directory) Holdings(cid int64) ([]nxstore.Holding, error) {
	return d.db.Holdings(cid)
}

func (d *Directory) CarriedItem(cid, iid int64) (nxstore.Holding, error) {
	return d.db.CarriedItem(cid, iid)
}

func (d *Directory) VaultItems(cid int64) ([]nxstore.Holding, error) {
	return d.db.VaultItems(cid)
}

func (d *Directory) MoveVault(aid, cid int64, conn uint64, move nxstore.VaultMove) (int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.controlsRoad(aid, cid, conn) {
		return 0, nxstore.ErrOwner
	}
	return d.db.MoveVault(aid, cid, move)
}

func (d *Directory) BagRev(cid int64) (int64, error) {
	return d.db.BagRev(cid)
}

func (d *Directory) BagStatus(cid int64) (int64, bool, error) {
	return d.db.BagStatus(cid)
}

func (d *Directory) ClaimStarterSupplies(aid, cid int64, conn uint64) (int64, bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.controlsRoad(aid, cid, conn) {
		return 0, false, nxstore.ErrOwner
	}
	return d.db.ClaimStarterSupplies(cid)
}

func (d *Directory) Invested(cid int64) ([4]int, error) {
	return d.db.Axes(cid)
}

func (d *Directory) SaveAxes(aid, cid int64, conn uint64, charRev int64, before, axes [4]int) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.controlsRoad(aid, cid, conn) {
		return nxstore.ErrOwner
	}
	return d.db.SaveAxes(cid, charRev, before, axes)
}

func (d *Directory) Buy(aid, cid int64, conn uint64, expectRev, price int64, tpl, qty int) (int64, int64, int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.controlsRoad(aid, cid, conn) {
		return 0, 0, 0, nxstore.ErrOwner
	}
	return d.db.Buy(cid, expectRev, price, tpl, qty)
}

func (d *Directory) Sell(aid, cid int64, conn uint64, expectRev, iid, itemRev int64, qty int, pay int64) (int64, int64, int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.controlsRoad(aid, cid, conn) {
		return 0, 0, 0, nxstore.ErrOwner
	}
	return d.db.Sell(cid, expectRev, iid, itemRev, qty, pay)
}

func (d *Directory) SellBatch(aid, cid int64, conn uint64, walletRev, expected int64, lines []nxstore.SaleLine, price func(nxstore.Holding) int) (int64, int64, int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.controlsRoad(aid, cid, conn) {
		return 0, 0, 0, nxstore.ErrOwner
	}
	return d.db.SellBatch(cid, walletRev, expected, lines, price)
}

func (d *Directory) SaveImpact(cid int64, hit nxstore.FieldImpact) (int64, error) {
	return d.db.SaveImpact(cid, hit)
}

func (d *Directory) Mend(aid, cid int64, conn uint64, expectRev, iid, itemRev, fee int64) (int64, int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.controlsRoad(aid, cid, conn) {
		return 0, 0, nxstore.ErrOwner
	}
	return d.db.Mend(cid, expectRev, iid, itemRev, fee)
}

func (d *Directory) MoveItem(aid, cid int64, conn uint64, move nxstore.ItemMove) (int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.controlsRoad(aid, cid, conn) {
		return 0, nxstore.ErrOwner
	}
	// A connected equip must include the actor's current school and level.
	if move.Verb == 2 && move.Wearer == nil {
		return 0, nxstore.ErrUnmet
	}
	return d.db.MoveItem(cid, move)
}

func (d *Directory) Relocate(cid int64, verb int, srcBox int64, srcSlot int, dstBox int64, dstSlot int) (int64, error) {
	return d.db.Relocate(cid, verb, srcBox, srcSlot, dstBox, dstSlot)
}

// Consume 在当前连接仍持有角色时一并扣药、保存生命并返回新的 bag_rev。
func (d *Directory) Consume(aid, cid int64, conn uint64, iid, expectRev int64, place nxstore.FieldPlace) (int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.controlsRoad(aid, cid, conn) {
		return 0, nxstore.ErrOwner
	}
	return d.db.ConsumeAt(cid, iid, expectRev, place)
}

func (d *Directory) CityTrade(aid, cid int64, conn uint64, order nxstore.CityOrder) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.controlsRoad(aid, cid, conn) {
		return nxstore.ErrOwner
	}
	return d.db.CityTrade(cid, order)
}

func (d *Directory) RideCoach(aid, cid int64, conn uint64, rev, price int64, p nxstore.FieldPlace) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.controlsRoad(aid, cid, conn) {
		return nxstore.ErrOwner
	}
	return d.db.RideCoach(cid, rev, price, p)
}

// PartyVital is an internal snapshot for the party list and support skills.
// Coordinates are used only for range checks, never sent in roster packets.
type PartyVital struct {
	CID            int64
	MapKey         string
	Job, HP, MaxHP int
	X, Y           int
}

// FillVitals reads a group in one lock. Reused rows must lose stale
// health and map data when a member disconnects or enters a private room.
func (d *Directory) FillVitals(rows []PartyVital) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := range rows {
		cid := rows[i].CID
		rows[i] = PartyVital{CID: cid}
		if p := d.byCID[cid]; p != nil && p.Conn != 0 && p.MapKey != "" {
			rows[i] = PartyVital{CID: cid, MapKey: p.MapKey, Job: p.Job, HP: p.HP, MaxHP: p.MaxHP, X: p.X, Y: p.Y}
		}
	}
}

// SelectedConn locates the current recipient for a character notification,
// including one in a private instance. Held seats have no active socket.
func (d *Directory) SelectedConn(cid int64) uint64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	if p := d.byCID[cid]; p != nil {
		return p.Conn
	}
	return 0
}

// PlaceOf 报在线角色的当前图，离线或私场不提供位置。
func (d *Directory) PlaceOf(cid int64) (mapKey string, ok bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if p := d.byCID[cid]; p != nil && p.Conn != 0 && p.MapKey != "" {
		return p.MapKey, true
	}
	return "", false
}
