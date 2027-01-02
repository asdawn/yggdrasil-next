package gate

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"reliquia/server/internal/next/attire"
	"slices"
	"sort"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/directory"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/sim/road"
	"reliquia/server/internal/wire"
)

// 迈锡尼整图安全。狮子门去平原，废矿东岗去西井，回廊进不去。
// 猎证要十只魔兽和五枚兽牙，齐了在看板领本职第二本书。
const (
	birthX      = 48
	birthY      = 28
	boardX      = 46
	boardY      = 34
	boardNeed   = 1
	dutyQuest   = 1
	stepMilli   = 2000
	walkMilli   = 1250
	cellMilli   = 10000
	potNPC      = 1
	smithNPC    = 2
	potHP       = 2100001
	potPrice    = 100
	quoteWindow = int64(30000)
)

type actor struct {
	legend, flashUntil, downUntil, overkill int
	maze                                    mazeVisit
	reportedNoa                             noaReport
	mazeRev                                 uint64
	rescue                                  rescueViewer
	mobOrigin                               [2]int
	mobSerial                               uint32
	layer                                   byte
	escortUntil                             uint64
	road                                    road.Progress
	lastMobView                             uint32
	lastMobZone                             string
	lastMobScene                            uint32
	lastMobPage                             *mobPage
	lastRespawn                             map[uint32]respawnStamp
	lastGround                              *groundList
	groundCheck                             uint64
	groundScan                              groundScan
	groundUntil                             int64
	nextSpaceHint                           uint64
	weaponBonus, mainTemplate               int
	hands                                   nxstore.CastHands
	offhand                                 handBonus
	accessories                             accessoryBonus
	runes                                   inscription
	gearStats                               outfitBonus
	gearPulse                               int
	gearArmour, wardReady, wardUntil        int
	rallyReady                              int
	outfit                                  directory.Outfit
	peerRefresh                             bool
	wearableArmour                          bool
	satchel                                 bool
	starterPending                          bool
	cid                                     int64
	scene                                   uint32
	eid                                     uint32
	name                                    string
	job                                     int
	advances, charge, barrier, lastSkill    int
	sheath                                  sheathShield
	focus                                   night.Focus
	focusNext                               int
	climb                                   *towerRun
	sex                                     int
	level                                   int
	charRev                                 int64
	training                                progress.Training
	x                                       int
	y                                       int
	board                                   int
	coins                                   int64
	walletRev                               int64
	bagRev                                  int64
	lockerTotal                             int
	reportedSkills                          skillReport
	wear                                    wearReport
	wearNoticeBatch                         uint32
	invested                                progress.Axes
	path                                    []moveStep
	stepOffset                              uint16
	walking                                 bool
	stepTicks                               byte
	acc                                     int
	critTick                                int // authoritative impact, independent of client command sequence
	seq                                     uint32
	batch                                   uint32
	view                                    int64
	maxHP                                   int
	maxMP                                   int
	quote                                   int64
	quoteRev                                int64
	quoteItemRev                            int64
	quoteSaleRev                            int64
	quoteAtSmith                            bool
	quoteGuard                              *nxstore.GuardQuote
	quoteAxes                               *axisPreview
	quoteWallet                             int64
	quoteReq                                uint32
	settledQuote                            int64
	returns                                 uint32
	moveRevision                            uint32
	pin                                     starPin
	parryUntil                              int
	partyNext                               uint64
	partyView                               []memberNote
	notedHP, notedMaxHP                     int
	quoteUntil                              int64
	quoteKind                               byte
	quoteObj                                int64
	quoteQty                                int
	quoteTotal                              int64
	mapKey                                  string
	zoneKey                                 string
	hp                                      int
	mp                                      int
	arm                                     int
	swing                                   night.Swing
	castNext                                int
	// 前摇与伤害段（V06/01）：casting 是尚未提交的前摇，segs 是已提交、
	// 等待落地的伤害段。扣蓝与冷却起点都在生效拍 e（C03 §2.2 Commit）。
	casting     bool
	castE       int
	castTarget  uint32
	castSkill   int
	castCoeff   int
	castReach   int
	castCost    int
	castCD      int
	castSeq     uint32
	castTrained bool
	castSegs    []int
	castRec     int // 后摇拍：主动作锁到 e+Rec（C03 §1）
	castKind    int // 5185 形状字段（V06/02）：0 点 1 圆 2 线
	castR1      int
	castR2      int
	castAim     spellAim // 起手目标位置以及发给客户端的八向
	castLock    bool     // 野外界面等待提交拍的地面中心
	castStep    bool     // 304、503、9002、9005 点地位移，与点敌施法分开
	busyUntil   int      // 忙锁截止拍：e+Rec，移动不清（C03 §2 已生效后摇不清）
	segs        []pendSeg
	embers      []ember
	hunt        night.Hunt
	killPending bool       // 当前出手或本拍有击杀，尚未发送结果。
	trailDirty  bool       // 已结算的猎证尚未写入。
	pots        night.Pots // 只用冷却字段：HPUntil/MPUntil，血法分开计
	shortDose   bool       // 本次在线最后一瓶小生命药没有补满，只用于回营提示。
	bigDoseGain int        // 上次中生命药换大瓶最多可多保留的生命值，仅用于本次在线提示。
	restReady   int
	restHint    bool
	huntAdvice  huntAdvice
}

// pendSeg 是一段待落地的伤害。at 是预定的结算拍（e+偏移），
// 回包按此拍盖戳，段序即刻序。seq 是出手动作的 action_seq。
type pendSeg struct {
	aim    spellAim
	power  strikePower
	target uint32
	at     int
	skill  int
	coeff  int
	reach  int
	seq    uint32
}

func (seg pendSeg) powerFor(a *actor) strikePower {
	if seg.power.level == 0 { // Direct strikes have no earlier skill commitment.
		return a.strikePower()
	}
	return seg.power
}

func (s *NxServer) zoneRoyalia() uint32 {
	if s.pack == nil {
		return 0
	}
	for _, z := range s.pack.Zones {
		if z.Key == "royalia.center" {
			return uint32(z.ID)
		}
	}
	return 0
}

func (s *NxServer) terrainRoyalia() *dataspec.TerrainGrid {
	if s.pack == nil {
		return nil
	}
	return s.pack.Terrain["royalia"]
}

func (n *nxConn) beginPlay(out directory.Outcome) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.offered&contract.BitCombat == 0 {
		return
	}
	p := out.Person
	// A retried selection on this live connection only refreshes the view.
	// The durable position can be the return address of an active instance.
	if a := n.act; a != nil && a.cid == p.CID && a.scene == out.Scene {
		if err := n.loadPurse(p.CID); err != nil {
			_ = n.c.Close()
			return
		}
		a.lastMobZone, a.groundCheck = "", 0
		n.noteLocked()
		n.writeSnapshot()
		// The client keeps the same scene and its ground page. Replay
		// the page even if the last visible item was just taken.
		if a.lastGround != nil && n.offered&contract.BitFieldUI != 0 {
			n.refreshGroundLocked(groundReplay)
		}
		return
	}
	training, err := n.s.dir.Training(p.CID)
	if err != nil {
		_ = n.c.Close()
		return
	}
	holds, err := n.s.dir.Holdings(p.CID)
	if err != nil {
		_ = n.c.Close()
		return
	}
	x, y, mapKey := placeOf(p)
	var level byte
	if mapKey == "royalia" && n.s.elevation != nil && p.Layer == 1 {
		if n.s.elevation.id(position3{x, y, 1}) != 0 {
			level = 1
		}
	}
	if level == 0 {
		x, y = n.s.landing(mapKey, x, y)
	}
	axes, err := n.s.dir.Invested(p.CID)
	if err != nil {
		_ = n.c.Close()
		return
	}
	n.stopTickLocked()
	n.act = &actor{
		cid: p.CID, scene: out.Scene, eid: out.EID, name: p.Name, satchel: p.Satchel,
		legend: legendID(p.Track, p.Look), job: p.Job, sex: p.Sex, level: training.Level, training: training.Training, charRev: training.CharRev,
		layer: level, x: x, y: y, board: p.Board, mapKey: mapKey, zoneKey: zoneAt(mapKey, x, y),
		invested: axes,
	}
	// A saved HP value may exceed the naked limit. Apply the equipped
	// weapon and active bag charm before restoring any resources.
	n.prepareEquipment(holds)
	n.act.hp, n.act.mp = n.act.maxHP, n.act.maxMP
	// Don't publish a partial actor, save default HP on disconnect, or
	// consume the previous session's cooldowns on a failed read.
	if n.loadPurse(p.CID) != nil || n.loadRetainedTrail() != nil || n.loadRoadLocked() != nil {
		n.act = nil
		_ = n.c.Close()
		return
	}
	n.s.fieldHolds.restore(n.act, n.s.cap.Tick())
	n.resumeRoadLocked()
	stop := make(chan struct{})
	n.tickStop = stop
	n.s.workers.Go(func() { n.runTick(stop) })
	n.noteLocked()
	if n.roadID != 0 {
		// Resuming a terminal expedition may have delivered rewards.
		n.writeSnapshot()
	} else {
		n.writeEquippedSnapshot(holds)
	}
}

func (n *nxConn) loadPurse(cid int64) error {
	coin, rev, err := n.s.dir.Wallet(cid)
	if err != nil {
		return err
	}
	bag, pending, err := n.s.dir.BagStatus(cid)
	if err != nil {
		return err
	}
	n.act.coins, n.act.walletRev = coin, rev
	n.act.bagRev, n.act.starterPending = bag, pending
	return nil
}

func updateLimits(a *actor) {
	naked, ok := a.naked(a.level)
	if !ok {
		return
	}
	eff, _, _ := progress.Effective(a.invested, a.level)
	a.maxHP = progress.MaxHP(a.level, naked[2]+eff[2], a.runes.life+a.accessories.life)
	a.maxMP = progress.MaxMP(a.level, naked[3]+eff[3], a.runes.mana+a.offhand.mana+a.accessories.mana)
	a.arm = progress.Armor(naked[2]+eff[2], a.gearArmour+a.runes.armour+a.offhand.armour)
}

func placeOf(p nxstore.Person) (x, y int, mapKey string) {
	x, y = p.X, p.Y
	mapKey = p.MapKey
	if mapKey == "" {
		mapKey = "royalia"
	}
	if x == 0 && y == 0 {
		if bx, by, ok := dataspec.PublicBirth(mapKey); ok {
			return bx, by, mapKey
		}
		return birthX, birthY, "royalia"
	}
	if zoneAt(mapKey, x, y) == "" {
		return birthX, birthY, "royalia"
	}
	return x, y, mapKey
}

func (a *actor) vitalsChanged() bool {
	return a.hp != a.notedHP || a.maxHP != a.notedMaxHP
}

func (n *nxConn) noteLocked() {
	if n.act == nil {
		return
	}
	mapKey := n.publishMap()
	n.s.dir.Note(n.act.cid, n.act.x, n.act.y, n.act.hp, n.act.maxHP, n.act.name, mapKey, n.act.stepTicks, n.act.stepOffset, n.act.layer, n.act.outfit)
	n.act.notedHP, n.act.notedMaxHP = n.act.hp, n.act.maxHP
}

func (n *nxConn) endPlay(disconnected bool) {
	n.mu.Lock()
	act := n.act
	previous := n.lastPublicMap
	n.lastPublicMap = ""
	if disconnected {
		n.detachRoadLocked()
	} else {
		n.leaveRoadLocked(false)
	}
	if act != nil && act.downUntil != 0 {
		n.resolveDown()
	}
	if act != nil && act.climb != nil {
		act.changeFloor(0)
	}
	if act != nil && act.maze.ID != 0 {
		p := act.maze.Site
		act.mapKey, act.x, act.y = p.Map, p.X, p.Y
	}
	if act != nil {
		n.retryHuntProgress()
		n.s.fieldHolds.store(act, n.s.cap.Tick())
	}
	n.act = nil
	n.publishMap()
	n.stopTickLocked()
	n.mu.Unlock()
	if act != nil {
		if previous != "" {
			n.s.fanSeat(n, directory.Seat{CID: act.cid, EID: directory.PeerEID(act.scene)}, previous)
		}
		if err := n.s.dir.SavePlace(act.cid, act.mapKey, act.x, act.y, act.board, act.hp, act.layer); err != nil {
			n.s.mu.Lock()
			if n.s.sockets == nil && n.s.saveErr == nil {
				n.s.saveErr = fmt.Errorf("停服时保存角色位置失败: %w", err)
			}
			n.s.mu.Unlock()
		}
		n.s.pushNotes(n.s.parties.disconnect(act.cid))
	}
}

func (n *nxConn) stopTickLocked() {
	if n.tickStop != nil {
		close(n.tickStop)
		n.tickStop = nil
	}
}

func (n *nxConn) runTick(stop <-chan struct{}) {
	t := time.NewTicker(time.Second / contract.TickHz)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			n.step()
		}
	}
}

func (n *nxConn) step() {
	n.mu.Lock()
	if n.roadID != 0 {
		n.mu.Unlock()
		return
	}
	if n.act != nil && n.act.downUntil != 0 {
		if int(n.s.cap.Tick()) >= n.act.downUntil {
			n.resolveDown()
		}
		n.mu.Unlock()
		return
	}
	moved := n.act != nil && n.syncMaze()
	var towerBatch uint32
	refreshTower := false
	if n.act != nil && n.act.climb != nil {
		towerBatch = n.act.batch
		refreshTower = n.stepTower()
	}
	walking := n.act != nil && len(n.act.path) > 0
	var now int
	if n.act != nil {
		now = int(n.s.cap.Tick())
	}
	if walking {
		speed := n.s.moveRate(n.act)
		n.act.acc += speed
		step := n.act.path[0]
		if n.act.acc >= step.cost {
			n.act.stepTicks = byte(cellMilli / speed)
			n.act.acc -= step.cost
			x, y := step.x, step.y
			n.act.path = n.act.path[1:]
			// Public gates require a destination. The hidden gate activates
			// on any step onto its tile, including intermediate path cells.
			if to, ok := walkExit(n.act.mapKey, x, y); ok && n.act.climb == nil && step.level == 0 && len(n.act.path) == 0 {
				n.travel(to)
			} else if !n.enterTemple(step) {
				n.act.layer = step.level
				n.act.x, n.act.y, n.act.stepOffset = x, y, step.offset
				if n.act.climb == nil {
					oldZone := n.act.zoneKey
					n.act.zoneKey = zoneAt(n.act.mapKey, x, y)
					if n.act.parryUntil > 0 && (oldZone != n.act.zoneKey || now >= n.act.parryUntil || !n.act.heroField()) {
						n.act.parryUntil = 0
					}
					if n.act.pin.until > 0 && !n.act.activePin(now) {
						n.act.pin = starPin{}
					}
				}
				n.act.casting = false      // 前摇中实际位移取消，零扣零 CD（C03 §2.2）
				n.act.stepFocus(now, true) // include stack loss in this movement snapshot
				n.savePlace()
				n.noteLocked()
				n.writeSnapshot()
				n.notifyWolfPack()
			}
			moved = true
		}
	}
	var hits []hitOut
	var side killSide
	if n.act != nil {
		n.syncPath()
		recovered := n.act.recoverGear(now)
		rested := n.stepRest(now, walking || moved)
		n.syncPartyVitals()
		batch, next, origin := n.act.batch, n.act.castNext, n.act.moveOrigin()
		lostShield := n.act.sheath.expire(now)
		stacks := n.act.focus.F
		windLanding := n.act.casting && n.act.castStep && n.act.castSkill == windSkill && now >= n.act.castE
		if !windLanding {
			// Count actual walking time including progress inside a cell.
			n.act.stepFocus(now, walking)
		}
		hits, side = n.stepCastLocked(now)
		if len(n.act.embers) > 0 {
			hits = n.stepEmbersLocked(int(n.s.cap.Tick()), hits, &side)
		}
		leaped := n.act.moveOrigin() != origin
		if windLanding {
			n.act.stepFocus(now, walking || leaped)
		}
		moved = moved || leaped
		// A delayed or missed hit may not produce a training snapshot at commit.
		refreshCast := n.offered&contract.BitFieldUI != 0 && (lostShield || n.act.castNext != next || n.act.focus.F != stacks) && n.act.batch == batch
		// A later strike or an ember can kill without awarding XP, healing
		// or training. Publish all such kills together before their hits.
		if n.act.killPending {
			n.writeCombatSnapshot(0)
		} else if refreshCast || (leaped || rested || recovered) && n.act.batch == batch || refreshTower && n.act.batch == towerBatch {
			n.writeSnapshot()
		}
		if rested && !n.act.restHint && n.offered&contract.BitFieldUI != 0 {
			n.act.restHint = true
			n.write(wire.MsgText, textBody(n.act.scene, 0, "休整", "安全区站定5秒后，每秒回5%生命和3%法力。"))
		}
		n.sendMobViewLocked()
		n.syncRescue(false)
		// The socket and world run on separate timers. A late step may
		// miss a multiple of four, so poll once when the list is due.
		if tick := n.s.cap.Tick(); n.offered&contract.BitFieldUI != 0 && tick >= n.act.groundCheck {
			if n.act.groundCheck == 0 {
				n.sendGroundLocked()
			} else {
				n.refreshGroundLocked(groundPoll)
			}
			n.act.groundCheck = tick + 4
		}
		// Damage, repairs and forced returns can change the public row
		// without a walking step. Coalesce them into a single fanout.
		moved = moved || n.act.peerRefresh
	}
	n.mu.Unlock()
	if moved {
		n.s.fan(n)
	}
	// 掉落投影要先于命中帧到达，与 onAction 的旧次序一致（readUntilHit 靠它）。
	n.blessPeers(side.blessing)
	n.s.refreshContributors(side)
	n.s.pushDrops(side.drops)
	for _, h := range hits {
		n.send(h.id, h.body)
	}
}

// hitOut 是一帧待发的命中回包。
type hitOut struct {
	id   uint16
	body []byte
}

// Check the same skill at press and release. Equipment or training can
// change during windup. Target selection and timing of release stay fixed.
func (a *actor) fieldSpell(id int, step bool) (night.Skill, int) {
	row, ok := night.SkillOf(id)
	if !ok || (row.Job != a.job && !(id == 9007 && a.job == 1)) {
		return night.Skill{}, contract.CodeClosed
	}
	if step && id == heroReturnSkill {
		// The point-blank attack keeps its original damage, cost and shield.
		row.Reach, row.Wind, row.Rec, row.CD, row.MP = returnReach, 2, 4, 55, 420
		row.Kind, row.R1, row.Cap = night.KindPoint, 0, 1
	}
	if id == 9007 {
		if a.mainTemplate != 1090001 || !a.wearer().CanEquip(1090001, 1) {
			return night.Skill{}, contract.CodeUnmet
		}
		return row, 0
	}
	if id == 207 && a.legend != 35 {
		return night.Skill{}, contract.CodeClosed
	}
	row = a.empowered(row)
	if a.legend == 35 && (id == 207 || id == 202 || id == 204 || id == 206) {
		row.Coeff = row.Coeff * 3 / 2
	}
	if a.legend == 38 && waterSpell(id) {
		row.Coeff *= 2
	}
	if id == 207 {
		return row, 0
	}
	if row.Coeff <= 0 || !a.knows(id) {
		return night.Skill{}, contract.CodeUnmet
	}
	if step && (row.ID == windSkill || row.ID == heroReturnSkill) {
		row.Coeff = 0
	}
	return row, 0
}

// Validate, charge, move and strike under one field lock. A leap hits
// around the landing, but line steps sweep from the original cell.
// Directory writes and packet delivery stay outside the lock.
func (s *NxServer) commitCast(a *actor) ([]landHit, bool) {
	aim := a.castAim
	if a.returningToPin() && !s.pinStillValid(a) {
		return nil, false
	}
	var impact night.Skill
	if a.movingCast() {
		s.fieldMu.Lock()
		defer s.fieldMu.Unlock()
		if a.castSkill != windSkill && !a.returningToPin() {
			impact, _ = night.SkillOf(a.castSkill)
			if a.castCoeff <= 0 || len(a.castSegs) != 1 || a.castSegs[0] != 0 {
				return nil, false
			}
		}
		if !s.canLandLocked(a) {
			return nil, false
		}
		if !lineStep(a.castSkill) {
			a.landStep()
		}
	} else {
		var valid bool
		aim, valid = s.aim(a, a.castTarget, a.castReach)
		if !valid {
			return nil, false
		}
	}
	a.mp -= a.castCost
	a.castNext = a.castE + a.castCD
	if a.castSkill == 9007 {
		a.flashUntil = a.castE + 60*contract.TickHz
	}
	a.busyUntil = a.castE + a.castRec
	if a.returningToPin() {
		return nil, true
	}
	if a.castStep && a.castSkill == windSkill {
		// Wind step has no victim, damage segments or practice.
		a.rally(windSkill, a.castE, 0, a.skillPower(windSkill))
		return nil, true
	}
	if a.castCoeff > 0 {
		coeff, power := a.commitStrike(a.castSkill, a.castCoeff)
		for _, off := range a.castSegs {
			a.segs = append(a.segs, pendSeg{
				at: a.castE + off, skill: a.castSkill, target: a.castTarget, aim: aim, power: power,
				coeff: coeff, reach: a.castReach, seq: a.castSeq,
			})
		}
	}
	if a.movingCast() {
		a.critTick = a.castE
		hits := s.strikeAreaLocked(a, a.segs[0], impact.Shape(), false)
		if lineStep(a.castSkill) {
			a.landStep()
		}
		return hits, true
	}
	return nil, true
}

// stepCastLocked 推进前摇提交与伤害段。持 n.mu 调用；旁路（分币、掉落）
// 交回调用方在锁外做。前摇在 e 拍 Commit：复验蓝（看 e 前值）、扣蓝、
// 起 CD（自 e，C03 §1），再把各段排进 segs；段拍到期逐段独立结算，
// 每段一帧 5186，skill 与 tick 字段让客户端看见段序。
func (n *nxConn) stepCastLocked(now int) ([]hitOut, killSide) {
	var hits []hitOut
	var side killSide
	var stepHits []landHit
	a := n.act
	if a.casting && now >= a.castE {
		a.casting = false
		row, code := a.fieldSpell(a.castSkill, a.castStep)
		if code != 0 {
			return []hitOut{{wire.MsgReject, rejectBody(a.castSeq, nil, code, 0, 0)}}, side
		}
		a.castCoeff, a.castCD, a.castCost = row.Coeff, row.CD, a.skillCost(row)
		if a.mp < a.castCost {
			return []hitOut{{wire.MsgReject, rejectBody(a.castSeq, nil, contract.CodeUnmet, 0, 0)}}, side
		}
		var valid bool
		stepHits, valid = n.s.commitCast(a)
		if !valid {
			return []hitOut{{wire.MsgReject, rejectBody(a.castSeq, nil, contract.CodeRange, 0, 0)}}, side
		}
		if a.castLock && len(a.segs) > 0 {
			// Publish the same fixed centre used by every segment before
			// the first hit, including skills whose first offset is zero.
			first := a.segs[0]
			n.write(wire.MsgCast, castPhase(a, uint32(first.skill), castCommitted, first.seq, int64(a.castE), int64(first.at), first.aim))
		}
		if a.movingCast() {
			n.savePlace()
			n.noteLocked()
		}
		if a.castCoeff <= 0 {
			hits = append(hits, hitOut{wire.MsgHit, hitLandedAt(a, a.castSkill, a.castSeq, int64(a.castE))})
		}
	}
	for len(a.segs) > 0 && a.segs[0].at <= now {
		seg := a.segs[0]
		a.segs = a.segs[1:]
		// 每段按当时位置重判命中集（V06/03）：形状招走 strikeArea 逐目标结算，
		// 每目标每段一帧 5186；点招保留按下时的指定目标。目标死亡只取消余段。
		a.critTick = seg.at
		var lands []landHit
		if stepHits != nil {
			lands = stepHits
			if a.castStep && lineStep(seg.skill) && len(lands) == 1 && lands[0].eid == 0 {
				hits = append(hits, hitOut{wire.MsgHit, hitLandedAt(a, seg.skill, seg.seq, int64(seg.at))})
				continue
			}
		} else if row, ok := night.SkillOf(seg.skill); ok && row.Kind != night.KindPoint {
			locked := row.LocksArea()
			if !locked {
				seg.aim = a.castAim
			}
			lands = n.s.strikeArea(a, seg, row.Shape(), locked)
		} else {
			lands = []landHit{n.s.strikePoint(a, seg, false)}
		}
		hits = n.settleCast(seg, lands, hits, &side)
	}
	return hits, side
}

// Direct skills and lingering damage share each kill, drop and group award.
// Only the first effective native hit can train or change cast state.
func (n *nxConn) settleCast(seg pendSeg, lands []landHit, hits []hitOut, side *killSide) []hitOut {
	a := n.act
	beforeKills := a.hunt.Beasts
	var shares xpShares
	var cuts []nxstore.PartyShare
	reward := progress.Reward{SkillNo: seg.skill % 100, Unarmed: seg.power.hands[0] == 0}
	for _, ld := range lands {
		if ld.dmg > 0 && !ld.ember && !a.castTrained && !reward.Practice {
			reward.Practice = true
			// A lethal hit may block on loot and progress writes before delivery.
			side.blessing = n.s.captureBlessing(a.blessingFor(seg.skill, seg.power))
		}
		if ld.killed {
			reward.XP += n.s.killXP(a, ld, &shares)
			n.recordHuntKill(ld)
			if cut := n.allocateKill(ld, side); len(cut.Members) > 0 {
				cuts = append(cuts, cut)
			}
		}
	}
	if len(cuts) > 0 {
		wallets, err := n.s.dir.GrantPartyCoinBatch(cuts)
		n.publishPartyCoin(side, wallets, err)
	}
	// All kills here belong to one resolved damage segment under n.mu.
	// Roll each milestone in hit order, then persist the final hunt state
	// before training or receipts, even when none of the kills gave XP.
	if a.hunt.Beasts != beforeKills {
		n.saveKillProgress()
	}
	if reward.Practice {
		before := a.charge
		a.rally(seg.skill, seg.at, len(lands), seg.power)
		if side.blessing != nil && a.charge != before {
			side.blessing.assist = false
		}
	}
	// Later strikes and burns can still heal on a tower kill, even with
	// both practice and experience already accounted for elsewhere.
	if reward.Practice || reward.XP > 0 || a.climb != nil && a.hp > a.notedHP {
		if n.trainField(reward, shares, &seg.power.hands) && len(shares) > 0 {
			if side.xp == nil {
				side.xp = xpShares{}
			}
			for id, xp := range shares {
				side.xp[id] += xp
			}
		}
		if reward.Practice {
			a.castTrained = true
		}
	}
	// A lethal skill can refill HP. Its later hit packets must carry the
	// same post-reward vitals as the snapshot sent by trainField.
	for _, ld := range lands {
		hits = append(hits, hitOut{wire.MsgHit, hitSeg(a, ld, seg.skill, seg.seq, int64(seg.at))})
	}
	return hits
}

func (n *nxConn) onMove(body []byte) {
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
	scene, seq, mode, xq, yq, walking, level, origin, ok := moveFields(body)
	if !ok {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeFormat, 0, 0))
		return
	}
	if scene != n.act.scene {
		n.write(wire.MsgReject, rejectBody(seq, nil, contract.CodeScene, 0, 0))
		return
	}
	if seq != n.act.seq+1 {
		n.write(wire.MsgReject, rejectBody(seq, nil, contract.CodeDiffOp, 0, 0))
		return
	}
	n.act.seq = seq
	// An in-flight request from the previous field is still sequenced.
	// Neither a stale walk nor a stale stop may affect the new route.
	if origin != 0 && origin != n.act.moveOrigin() {
		return
	}
	if mode == 4 {
		n.act.path = nil
		n.act.acc = 0
		return
	}
	if mode != 2 {
		n.write(wire.MsgReject, rejectBody(seq, nil, contract.CodeClosed, 0, 0))
		return
	}
	x, xok := cellOf(xq)
	y, yok := cellOf(yq)
	g := n.s.terrain(n.act.mapKey)
	if n.act.climb != nil {
		if !n.act.climb.ready && y > 8 {
			n.write(wire.MsgReject, rejectBody(seq, nil, contract.CodeRange, 0, 0))
			return
		}
		g = n.act.climb.floor().grid
	}
	if !xok || !yok || g == nil {
		n.write(wire.MsgReject, rejectBody(seq, nil, contract.CodeRange, 0, 0))
		return
	}
	var path []moveStep
	var reach bool
	if n.s.elevation != nil && n.act.mapKey == "royalia" {
		path, reach = n.s.elevation.route(position3{n.act.x, n.act.y, n.act.layer}, position3{x, y, level})
	} else if level == 0 && n.act.canStand(n.s, x, y) {
		path, reach = route(g, n.act.x, n.act.y, x, y, n.act.mapKey)
	}
	if !reach {
		n.write(wire.MsgReject, rejectBody(seq, nil, contract.CodeRange, 0, 0))
		return
	}
	n.act.path = path
	n.act.walking = walking
	// Keep a fraction of a tick between consecutive steps. Repeated clicks
	// also redirect a walk without restarting its time budget.
	if n.act.casting {
		n.act.casting = false // 移动指令接管即取消前摇：零扣、零 CD（C03 §2.2）
	}
	n.adviseDetour(x, y)
}

func (n *nxConn) onInteract(body []byte) {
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
	scene, seq, verb, ok := interactFields(body)
	if !ok {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeFormat, 0, 0))
		return
	}
	if scene != n.act.scene {
		n.write(wire.MsgReject, rejectBody(seq, nil, contract.CodeScene, 0, 0))
		return
	}
	if seq != n.act.seq+1 {
		n.write(wire.MsgReject, rejectBody(seq, nil, contract.CodeDiffOp, 0, 0))
		return
	}
	n.act.seq = seq
	if n.act.layer != 0 {
		n.write(wire.MsgReject, rejectBody(seq, nil, contract.CodeRange, 0, 0))
		return
	}
	if verb == starterSuppliesVerb {
		n.claimStarterSupplies(seq)
		return
	}
	if verb == 13 || verb == 14 || n.act.maze.ID != 0 {
		if code := n.mazeAction(verb); code != 0 {
			n.write(wire.MsgReject, rejectBody(seq, nil, code, 0, 0))
		}
		return
	}
	if n.act.climb != nil {
		if code := n.towerAction(verb); code != 0 {
			n.write(wire.MsgReject, rejectBody(seq, nil, code, 0, 0))
			if code == contract.CodeSpace {
				n.write(wire.MsgText, textBody(n.act.scene, 0, "高塔", "背包和暂存已满。请在本层腾出一格，再点出口领奖。"))
			}
		}
		return
	}
	if verb >= 10 && verb <= 12 {
		n.write(wire.MsgReject, rejectBody(seq, nil, contract.CodeRange, 0, 0))
		return
	}
	if verb == 4 || verb == 5 {
		n.useRoadRoute(verb)
		return
	}
	if verb == 2 || verb == 3 || verb >= 6 && verb <= 9 {
		n.enterRoad(verb%2 == 1, verb >= 6, verb >= 8)
		return
	}
	if verb != 1 {
		n.write(wire.MsgReject, rejectBody(seq, nil, contract.CodeClosed, 0, 0))
		return
	}
	if n.act.mapKey == "royalia" && cheb(n.act.x, n.act.y, boardX, boardY) <= 2 {
		n.turnInBook(4, seq)
		return
	}
	if to, ok := gateTo(n.act.mapKey, n.act.x, n.act.y); ok {
		n.travel(to)
		return
	}
	if n.act.zoneKey == "grassland.farm" && cheb(n.act.x, n.act.y, 48, 48) <= 2 {
		if n.act.hunt.Fangs < 5 {
			n.act.hunt.Fang()
			if err := n.saveTrail(); err != nil {
				n.act.hunt.Fangs--
				n.write(wire.MsgReject, rejectBody(seq, nil, contract.CodeBusy, 0, 0))
				return
			}
		}
		n.writeSnapshot()
		return
	}
	if n.act.mapKey == "grassland" && cheb(n.act.x, n.act.y, 240, 32) <= 2 {
		n.turnInBook(3, seq)
		return
	}
	n.write(wire.MsgReject, rejectBody(seq, nil, contract.CodeRange, 0, 0))
}

func (n *nxConn) onQuest(body []byte) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.offered&contract.BitParty == 0 {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeClosed, 0, 0))
		return
	}
	if n.act == nil {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodePhase, 0, 0))
		return
	}
	scene, quest, verb, ok := questFields(body)
	if !ok {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeFormat, 0, 0))
		return
	}
	if scene != n.act.scene {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeScene, 0, 0))
		return
	}
	if quest != dutyQuest {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeClosed, 0, 0))
		return
	}
	switch verb {
	case 1:
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeClaimed, 0, 0))
	case 2:
		n.turnInBook(2, 0)
	default:
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeFormat, 0, 0))
	}
}

func (n *nxConn) turnInBook(slot int, seq uint32) {
	var stored bool
	var code int
	if slot == 4 {
		stored, code = n.claimWellBook()
		if code == 0 {
			n.act.board = 1
			n.savePlace()
		}
	} else {
		stored, code = n.claimHuntBook(slot)
	}
	title := [...]string{2: "第二技能书", 3: "第三技能书", 4: "第四技能书"}[slot]
	if code != 0 {
		n.write(wire.MsgReject, rejectBody(seq, nil, code, 0, 0))
		if code == contract.CodeSpace || code == contract.CodeFull {
			msg := "背包和暂存已满。请腾出一格，再领" + title + "。"
			if n.act.satchel {
				msg = "暂存已满。请在行囊留出竖向两格，再领" + title + "。"
			}
			n.write(wire.MsgText, textBody(n.act.scene, 0, "技能书", msg))
		}
		return
	}
	n.writeSnapshot()
	if stored {
		msg := fmt.Sprintf("%s已存入背包 → 暂存，达到 %d 级解锁，无需取回。", title, (slot-1)*10)
		if n.act.knows(n.act.job*100 + slot) {
			msg = title + "已存入背包 → 暂存，技能已解锁，无需取回。"
		}
		n.write(wire.MsgText, textBody(n.act.scene, 0, "技能书", msg))
	}
}

func (n *nxConn) claimHuntBook(slot int) (bool, int) {
	a := n.act
	if a.layer != 0 {
		return false, contract.CodeRange
	}
	hunt := a.hunt
	switch slot {
	case 2:
		if !dataspec.Town(a.mapKey) || cheb(a.x, a.y, boardX, boardY) > 2 {
			return false, contract.CodeRange
		}
		if hunt.Book2 {
			return false, contract.CodeClaimed
		}
		if !hunt.ChooseKit("stand") {
			return false, contract.CodeUnmet
		}
	case 3:
		if a.mapKey != "grassland" || cheb(a.x, a.y, 240, 32) > 2 {
			return false, contract.CodeRange
		}
		if hunt.Book3 {
			return false, contract.CodeClaimed
		}
		if !hunt.Book2 || !hunt.Third("clear") {
			return false, contract.CodeUnmet
		}
	default:
		return false, contract.CodeClosed
	}
	if a.job < 1 || a.job > 6 {
		return false, contract.CodeClosed
	}
	tpl, ok := n.s.pack.BookTemplate(a.job, slot)
	if !ok {
		return false, contract.CodeClosed
	}
	if !n.retryHuntProgress() {
		return false, contract.CodeBusy
	}
	bag, stored, err := n.s.dir.ClaimHuntBook(n.aid, a.cid, n.conn, slot, tpl)
	if err != nil {
		return false, shopCode(err)
	}
	a.hunt, a.bagRev = hunt, bag
	return stored, 0
}

// killSide 是击杀结算后要在放开本连接锁之外做的旁路动作：
// 同队分币的钱包刷新与地面件投影，都要锁别的连接，不能持自己的锁做。
type killSide struct {
	revive   *reviveRequest
	xp       xpShares
	proofs   map[int64]int
	blessing *partyBlessing
	coins    []coinGrant
	drops    []groundItem
}

type coinGrant struct {
	cid   int64
	coins int64
	rev   int64
}

// A group spell can settle several kills in one tick. Each share is
// already committed. Keep just the newest absolute wallet per teammate,
// in first delivery order. A party has at most four other recipients.
func (side *killSide) addCoin(g coinGrant) {
	if prev := side.coinFor(g.cid); prev != nil {
		if g.rev > prev.rev {
			*prev = g
		}
		return
	}
	side.coins = append(side.coins, g)
}

func (side *killSide) coinFor(cid int64) *coinGrant {
	for i := range side.coins {
		if side.coins[i].cid == cid {
			return &side.coins[i]
		}
	}
	return nil
}

func (n *nxConn) onAction(body []byte) {
	n.mu.Lock()
	id, resp, side := n.onActionLocked(body)
	if side.revive != nil {
		n.mu.Unlock()
		n.reviveNearby(*side.revive)
		return
	}
	if id == wire.MsgCast {
		// Windup has no kill side effects. Queue it under the actor lock
		// so a concurrent step can never publish the lock before windup.
		n.write(id, resp)
		n.mu.Unlock()
		return
	}
	n.mu.Unlock()
	n.s.refreshContributors(side)
	n.s.pushDrops(side.drops)
	n.send(id, resp)
}

// C03 §1. Once an independent ground effect commits, only its listed
// recovery locks the caster. Other attacks still have to finish every
// pending strike, even if the clock has advanced just before their step.
func (a *actor) committedRecovery() (int, bool) {
	until, pending := a.busyUntil, false
	for _, seg := range a.segs {
		if !night.IndependentGround(seg.skill) {
			until, pending = max(until, seg.at), true
		}
	}
	return until, pending
}

// Combat timing hints only. The rejected action consumes its own sequence and is
// never queued. A pending windup may still be cancelled before it commits.
func (n *nxConn) combatReject(seq, skill, target uint32, code, now int) []byte {
	if n.offered&contract.BitFieldUI == 0 {
		return rejectBody(seq, nil, code, 0, 0)
	}
	a := n.act
	unlock, pending := a.committedRecovery()
	spell := a.castNext
	if a.casting {
		unlock = max(unlock, a.castE+a.castRec)
		if !night.IndependentGround(a.castSkill) {
			for _, off := range a.castSegs {
				unlock = max(unlock, a.castE+off)
			}
		}
		cd := a.castCD
		if row, code := a.fieldSpell(a.castSkill, a.castStep); code == 0 {
			cd = row.CD
		}
		spell = max(spell, a.castE+cd)
	}
	if a.casting || pending {
		// Clock tick may have advanced just before this actor's step.
		unlock = max(unlock, now+1)
	}
	basic := unlock
	if a.swing.Ready {
		basic = max(basic, a.swing.NextAt())
	}
	ticks := func(deadline int) uint16 { return uint16(min(65535, max(0, deadline-now))) }
	var b wire.Builder
	putReject(&b, seq, nil, code, 0, 0)
	b.U16(9, ticks(basic))
	b.U32(10, skill)
	b.U32(11, target)
	b.U32(12, a.scene)
	b.U16(13, ticks(max(unlock, spell)))
	b.Q(14, int64(now))
	out, _ := b.Bytes()
	return out
}

func (n *nxConn) onActionLocked(body []byte) (uint16, []byte, killSide) {
	reject := func(code int) (uint16, []byte, killSide) {
		return wire.MsgReject, rejectBody(0, nil, code, 0, 0), killSide{}
	}
	if n.offered&contract.BitCombat == 0 {
		return reject(contract.CodeClosed)
	}
	if n.act == nil {
		return reject(contract.CodePhase)
	}
	scene, seq, phase, act, skill, target, point, ok := actionFields(body)
	if !ok {
		return reject(contract.CodeFormat)
	}
	if scene != n.act.scene {
		return wire.MsgReject, rejectBody(seq, nil, contract.CodeScene, 0, 0), killSide{}
	}
	if seq != n.act.seq+1 {
		return wire.MsgReject, rejectBody(seq, nil, contract.CodeDiffOp, 0, 0), killSide{}
	}
	n.act.seq = seq
	if phase != 1 || act != 1 {
		return wire.MsgReject, rejectBody(seq, nil, contract.CodeClosed, 0, 0), killSide{}
	}
	step := groundStep(skill, point.kind)
	if step && (target != 0 || n.offered&contract.BitFieldUI == 0 || skill != windSkill && point.origin == 0) {
		return wire.MsgReject, rejectBody(seq, nil, contract.CodeClosed, 0, 0), killSide{}
	}
	if n.act.hp <= 0 {
		return reject(contract.CodeUnmet)
	}
	if n.act.climb == nil && campAt(n.act.mapKey, n.act.x, n.act.y) && skill != 407 {
		return wire.MsgHit, hitBody(n.act), killSide{}
	}
	// 前摇、尚未结束的连续攻击及后摇不接受新动作（C03 §1、§2.1）。
	// 后摇自 e 起算且移动不清（C03 §2「已生效后摇不清」）。
	nowTick := int(n.s.cap.Tick())
	// An early basic is still waiting on the previous weapon even when
	// skill recovery has ended. Legacy clients expect an empty hit here.
	swingBusy := skill == 0 && n.offered&contract.BitFieldUI != 0 && n.act.swing.Ready && nowTick < n.act.swing.NextAt()
	if until, pending := n.act.committedRecovery(); n.act.casting || pending || nowTick < until || swingBusy {
		return wire.MsgReject, n.combatReject(seq, skill, target, contract.CodeBusy, nowTick), killSide{}
	}
	if skill == 407 {
		a := n.act
		if a.legend != 38 || a.climb != nil || a.layer != 0 || n.roadID != 0 {
			return reject(contract.CodeClosed)
		}
		return 0, nil, killSide{revive: &reviveRequest{cid: a.cid, scene: a.scene, zone: a.zoneKey, x: a.x, y: a.y, target: target, seq: seq}}
	}
	if skill == 9007 && nowTick < n.act.flashUntil {
		return wire.MsgReject, rejectBody(seq, nil, contract.CodeBusy, 0, 0), killSide{}
	}
	coeff, reach := night.B, 0
	useSwing := true
	if skill != 0 {
		row, code := n.act.fieldSpell(int(skill), step)
		if code != 0 {
			return wire.MsgReject, rejectBody(seq, nil, code, 0, 0), killSide{}
		}
		now := nowTick
		// Shared CD outlasts independent ground effects. Never overwrite
		// the cast record if the simulation is behind the network clock.
		if now < n.act.castNext || len(n.act.segs) > 0 {
			return wire.MsgReject, n.combatReject(seq, skill, target, contract.CodeClosed, now), killSide{}
		}
		cost := n.act.skillCost(row)
		if n.act.mp < cost {
			return wire.MsgReject, rejectBody(seq, nil, contract.CodeUnmet, 0, 0), killSide{}
		}
		// 只预检不扣：扣蓝、起 CD 与首段结算都在 e=b+Wind 的 Commit 拍。
		// 前摇中被位移/死亡取消则零扣、零 CD（C03 §2.2）。
		var aim spellAim
		var valid bool
		if row.ID == leapSkill {
			aim, target, valid = n.s.planLeap(n.act, target, row)
		} else if step && row.ID == heroReturnSkill {
			aim, valid = n.s.planHeroReturn(n.act, point, now+row.Wind)
		} else if step {
			aim, valid = n.s.planGroundStep(n.act, point, row.Reach)
		} else {
			aim, valid = n.s.aim(n.act, target, row.TargetReach())
		}
		if !valid {
			return wire.MsgReject, rejectBody(seq, nil, contract.CodeRange, 0, 0), killSide{}
		}
		if row.ID == leapSkill || step {
			n.act.path, n.act.acc = nil, 0
		}
		n.act.castStep = step
		n.act.castTarget = target
		n.act.castTrained = false
		n.act.casting = true
		n.act.castE = now + row.Wind
		n.act.castSkill = row.ID
		n.act.castCoeff, n.act.castReach = row.Coeff, row.TargetReach()
		n.act.castCost, n.act.castCD, n.act.castSeq = cost, row.CD, seq
		n.act.castSegs = row.Segs
		n.act.castRec = row.Rec
		n.act.castKind, n.act.castR1, n.act.castR2 = row.Kind, row.R1, row.R2
		n.act.castAim = aim
		n.act.castLock = n.offered&contract.BitFieldUI != 0 && row.LocksArea() && len(row.Segs) > 0 && row.Segs[len(row.Segs)-1] > 0
		return wire.MsgCast, castBody(n.act, skill, int64(now), int64(n.act.castE)), killSide{}
	}
	n.act.critTick = int(n.s.cap.Tick())
	hit := n.s.strikeOne(n.act, coeff, reach, useSwing, target)
	if hit.dmg <= 0 {
		return wire.MsgHit, hitBody(n.act), killSide{}
	}
	var side killSide
	reward := progress.Reward{Practice: true, Unarmed: n.act.mainTemplate == 0}
	if hit.killed {
		side = n.settleHuntKill(hit)
		reward.XP = n.s.killXP(n.act, hit, &side.xp)
	}
	// Use the same active hand IDs as skills. A broken or mismatched
	// pair cannot wear an offhand whose bonuses were not applied.
	if !n.trainField(reward, side.xp, &n.act.hands) {
		side.xp = nil
	}
	return wire.MsgHit, hitStrike(n.act, hit), side
}

// 只在服务端确认命中后调用。动作序号已在 onActionLocked 校验，
// 一次施法的所有目标和后续伤害段共用 castTrained。
func (n *nxConn) trainField(r progress.Reward, peers xpShares, hands *nxstore.CastHands) bool {
	a := n.act
	// A stationary player can recover on a kill or on a nonlethal skill.
	// Persist the actual result before publishing it to the party.
	recoveredHP := 0
	if a.hp > a.notedHP {
		recoveredHP = a.hp
	}
	t, err := n.s.dir.TrainGroup(a.cid, r, peers, recoveredHP, hands)
	// Also suppress a warning on a mixed group kill, irrespective of
	// target order. A later pulse without training waits for a snapshot.
	if err != nil || r.XP > 0 {
		a.huntAdvice.streak = 0
	}
	if err != nil {
		a.killPending = false
		n.write(wire.MsgReject, rejectBody(a.seq, nil, contract.CodeMissing, 0, 0))
		return false
	}
	if t.WearRev != 0 {
		a.bagRev = t.WearRev
	}
	if a.applyTraining(t) {
		n.savePlace()
		n.noteLocked()
	}
	// A nonlethal hit may break a weapon even when the client did not
	// negotiate training updates. Resolve any later action with fresh gear.
	if a.killPending || t.HandBroken || r.XP > 0 || n.offered&contract.BitTraining != 0 || a.satchel && t.WearRev != 0 {
		n.writeCombatSnapshot(r.XP)
	} else if a.vitalsChanged() {
		// A self-heal can land without a kill or a training snapshot.
		n.noteLocked()
	}
	return true
}

func (n *nxConn) writeCombatSnapshot(xp int) {
	n.act.killPending = false
	if n.writeSnapshotBeforeAdvice() {
		n.notifyHuntLevel(xp)
	}
}

// Publish the action first. Leave a newly learned skill or a durability
// notice visible for its full batch, and never send advice on a failed read.
func (n *nxConn) writeSnapshotBeforeAdvice() bool {
	a := n.act
	batch, learned := a.batch, a.reportedSkills.learned
	n.writeSnapshot()
	return a.batch != batch && a.wearNoticeBatch != a.batch && a.reportedSkills.learned == learned && n.offered&contract.BitFieldUI != 0
}

// Use the revision committed with this snapshot, including any earlier
// party awards whose notifications were waiting on this connection.
func (a *actor) applyTraining(t nxstore.TrainingState) bool {
	a.charRev = t.CharRev
	return a.setTraining(t.Training)
}

func (a *actor) setTraining(t progress.Training) bool {
	a.training = t
	if a.level == t.Level {
		return false
	}
	advanced := t.Level > a.level
	a.huntAdvice.streak = 0
	a.level = t.Level
	updateLimits(a)
	if advanced {
		a.hp, a.mp = a.maxHP, a.maxMP
	}
	return true
}

// Tower waves can heal and roll a chart, but do not roll field equipment
// or runes. Never spend a player's next field milestone on those kills.
func (n *nxConn) recordHuntKill(hit landHit) {
	n.act.killPending = true
	n.trackHuntLevel(hit)
	if n.act.climb == nil {
		n.act.recordBeast()
	}
}

func (n *nxConn) settleHuntKill(hit landHit) killSide {
	n.recordHuntKill(hit)
	side := n.payKill(hit)
	if n.act.climb == nil {
		n.saveKillProgress()
	}
	return side
}

// Freeze everyone's map eligibility in one directory read. Suspended
// seats and players in private rooms have no public map key.
func (s *NxServer) coinMates(a *actor) []int64 {
	ids := s.parties.mates(a.cid)
	if len(ids) < 2 || a.mapKey == "" {
		return nil
	}
	var peers [4]directory.PartyVital
	rows := peers[:0]
	for _, id := range ids {
		if id != a.cid {
			rows = append(rows, directory.PartyVital{CID: id})
		}
	}
	s.dir.FillVitals(rows)
	same := ids[:0]
	for _, row := range rows {
		if row.MapKey == a.mapKey {
			same = append(same, row.CID)
		}
	}
	return same
}

// payKill 结算击杀：币按同图在线队员均分、余数归击杀者（V09 裁定）；
// 物品先落地面件，不直接入包（V11）。掷值用 night.Basis，装备/药行按
// night 权重表（luck.go）结算。成长和刻纹提供的幸运只作用于品质。
func (n *nxConn) payKill(hit landHit) killSide {
	var side killSide
	share := n.allocateKill(hit, &side)
	if len(share.Members) > 0 {
		wallets, err := n.s.dir.GrantPartyCoin(share.Members, share.Amount)
		n.publishPartyCoin(&side, wallets, err)
	}
	return side
}

func (n *nxConn) publishPartyCoin(side *killSide, wallets []nxstore.PartyWallet, err error) {
	if err != nil {
		if n.offered&contract.BitFieldUI != 0 {
			n.write(wire.MsgText, textBody(n.act.scene, 0, "猎场", "本次队友分币保存失败。"))
		}
		return
	}
	for _, w := range wallets {
		side.addCoin(coinGrant{cid: w.CID, coins: w.Coins, rev: w.Rev})
	}
}

// Freeze a separate list of eligible teammates for every kill. Only their
// automatic wallet credits may be grouped with the rest of this segment.
func (n *nxConn) allocateKill(hit landHit, side *killSide) nxstore.PartyShare {
	elite, level, eid, mx, my := hit.elite, hit.level, hit.eid, hit.mx, hit.my
	var shareForParty nxstore.PartyShare
	tick := int64(n.s.cap.Tick())
	beforeDrops := len(side.drops)
	n.dropChartFor(eid, int(tick), mx, my, side, hit.first)
	if n.act.climb != nil {
		n.act.fieldRecovery(level, elite)
		return shareForParty
	}
	if n.act.maze.ID == 0 && !night.OpenHunt(n.act.zoneKey) {
		return shareForParty
	}
	roll := fieldRoll{first: hit.first, source: hit.source}
	coin, items := roll.rewards(n.act, level, elite, eid, int(tick))
	n.act.fieldRecovery(level, elite)
	if elite && eid > 0 {
		proof := 0
		n.s.fieldMu.Lock()
		if int(eid) <= len(n.s.mobs) {
			m := &n.s.mobs[eid-1]
			// The outpost unlock uses the same participation window but
			// carries neither a world-boss seal nor its extra loot.
			if m.Elite && m.Zone == "elfwood.post" && n.act.zoneKey == m.Zone && m.Name == "破门兽" {
				proof = 16
			}
			for _, b := range atlas.Bosses {
				if b.Zone == n.act.zoneKey && b.Name == m.Name && m.Zone == b.Zone {
					proof = bossSeal(b.Zone) << honoursShift
					if b.Zone == "sands.temple" {
						proof |= 32
					}
					items = append(items, night.Grant{Tpl: 2000004, Bind: 1})
					if b.Zone == "wasteland.throne" {
						items = append(items, night.Grant{Tpl: nxstore.GuardPattern, Bind: nxstore.BindStarter})
					}
				}
			}
		}
		n.s.fieldMu.Unlock()
		if proof != 0 {
			n.awardBossProof(side, hit.hits, proof)
		}
	}
	if len(items) > 0 || len(side.drops) > beforeDrops {
		coin = 0
	}
	if coin > 0 {
		same := n.s.coinMates(n.act)
		cnt := int64(len(same) + 1)
		share := int64(coin) / cnt
		killer := share + int64(coin)%cnt
		// Only the killer's own share lands at the monster. Teammates may
		// be across the map and retain their automatic payout.
		if n.groundCoins() {
			n.placeLoot(groundItem{Coin: killer, X: mx, Y: my, MapKey: n.act.mapKey, Owner: n.act.cid}, tick)
		} else if next, rev, err := n.s.dir.GrantCoin(n.act.cid, killer); err == nil {
			n.act.coins = next
			n.act.walletRev = rev
		}
		if len(same) > 0 && share > 0 {
			shareForParty = nxstore.PartyShare{Members: same, Amount: share}
		}
	}
	pid := n.s.parties.partyOf(n.act.cid)
	personal := hit.first
	if hit.first != nil && hit.first.owner != n.act.cid && len(roll.personal) > 0 {
		personal = n.s.claimAt(n.act, nil)
	}
	for i, it := range items {
		drop := groundItem{
			Tpl: it.Tpl, Bind: it.Bind, Grade: it.Grade, Plus: it.Plus, X: mx, Y: my, MapKey: n.act.mapKey, Owner: n.act.cid, Party: pid,
		}
		if slices.Contains(roll.personal, i) {
			drop.protect(personal)
		} else {
			drop.protect(hit.first)
		}
		side.drops = append(side.drops, n.placeLoot(drop, tick))
	}
	return shareForParty
}

// Full-list clients can discover distant loot on approach. Preserve the
// original owner notification and legacy same-map notices without a list.
func (s *NxServer) pushDrops(drops []groundItem) {
	if len(drops) == 0 {
		return
	}
	now := int64(s.cap.Tick())
	var maps [2]string
	keys := maps[:0]
	for i := range drops {
		if key := drops[i].MapKey; !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	var local [32]*nxConn
	for _, c := range s.mapAudience(local[:0], nil, keys...) {
		c.mu.Lock()
		if a := c.act; a != nil && c.roadID == 0 && a.climb == nil {
			var pid int64
			var checked bool
			for i := range drops {
				it := &drops[i]
				if it.MapKey != a.mapKey {
					continue
				}
				if c.offered&contract.BitFieldUI != 0 && it.Owner != a.cid && cheb(a.x, a.y, it.X, it.Y) > groundViewReach {
					continue
				}
				if !checked {
					pid, checked = s.parties.partyOf(a.cid), true
				}
				c.write(wire.MsgDrop, dropBody(a, it, pid, now))
			}
		}
		c.mu.Unlock()
	}
}

// dropBody 是 528a nx_drop 的一页。priority 按接收者现刻身份算：
// 1本人/2队员/3自由/4无权；until_ms 为下一个权属边界，50 毫秒一拍。
func dropBody(a *actor, it *groundItem, pid int64, now int64) []byte {
	pri, bound := it.priority(a.cid, pid, now)
	var b wire.Builder
	putP(&b, a, 0)
	b.Q(7, it.ID)
	b.Q(9, it.Rev)
	b.U32(11, 0)
	b.U32(12, uint32(it.Tpl))
	b.U8(13, byte(it.Grade))
	b.U8(14, byte(it.Plus))
	b.U8(15, pri)
	b.Q(16, bound*1000/contract.TickHz)
	out, _ := b.Bytes()
	return out
}

// 地面件窗口按 I01 §4：[0,100) 拍仅本人，[100,200) 冻结小队含本人，
// [200,1200) 自由，到期消失。20Hz 下即 5 秒本人、再 5 秒同队、总存活 60 秒。
const (
	ownerOnlyTicks  = 100
	partyFreeTicks  = 200
	groundLifeTick  = 1200
	groundViewReach = 10
	pickReach       = 2 // 切比雪夫格。I01 写 1.5 格半径加视线，M1 取 2 格不看视线（V11 裁定）
)

// groundItem 是一件地面掉落。会话内存结构，重启不保留。
type groundItem struct {
	claim       *huntClaim
	Site        nxstore.DigSite
	Grade, Plus int
	Coin        int64 // positive only for a private currency pile, never a bag template
	ID          int64
	Rev         int64
	Tpl         int
	Bind        int
	X, Y        int
	MapKey      string
	Owner       int64
	Party       int64
	Land        int64
	Until       int64
}

func (it *groundItem) returnTo(p nxstore.DigSite) {
	it.MapKey, it.X, it.Y = p.Map, p.X, p.Y
	it.Rev++
}

// A kill may settle, or a failed pickup roll back, after another visitor
// closes the maze. Serialize both with retire, always fieldMu before groundMu.
func (n *nxConn) placeLoot(it groundItem, now int64) groundItem {
	if v := n.act.maze; v.ID > 0 {
		n.s.fieldMu.Lock()
		defer n.s.fieldMu.Unlock()
		if n.s.mazes[v.ID] == nil {
			it.returnTo(v.Site)
		}
	}
	return n.s.spawnGround(it, now)
}

// Under groundMu, invalidate only the affected map. Scheduled expiry
// needs no revision because each scan remembers its own next deadline.
func (s *NxServer) changeGroundLocked(key string) {
	if s.groundRev == nil {
		s.groundRev = make(map[string]uint64)
	}
	s.groundSerial++
	s.groundRev[key] = s.groundSerial
}

func (s *NxServer) spawnGround(it groundItem, now int64) groundItem {
	s.groundMu.Lock()
	defer s.groundMu.Unlock()
	s.changeGroundLocked(it.MapKey)
	if it.ID == 0 {
		s.groundNext++
		it.ID, it.Rev = s.groundNext, 1
		it.Land, it.Until = now, now+groundLifeTick
		s.ground = append(s.ground, it)
		return it
	}
	// Rollback must preserve the order of tied rows. Appending a failed
	// pickup could hide it beyond row 12 and reset the client's retry guard.
	idx := s.groundIndex(it.ID)
	if idx < len(s.ground) && s.ground[idx].ID == it.ID {
		return s.ground[idx]
	}
	s.ground = slices.Insert(s.ground, idx, it)
	return it
}

// Under groundMu, IDs are strictly increasing even if later drops landed
// or other players picked up items during a storage transaction.
func (s *NxServer) groundIndex(id int64) int {
	return sort.Search(len(s.ground), func(i int) bool { return s.ground[i].ID >= id })
}

// takeGround 验权并摘走一件地面件。code 非 0 时按 E01 拒绝分层回码。
func (s *NxServer) takeGround(id, rev, cid, pid int64, mapKey string, x, y, now int) (groundItem, int) {
	s.groundMu.Lock()
	defer s.groundMu.Unlock()
	idx := s.groundIndex(id)
	if idx == len(s.ground) || s.ground[idx].ID != id {
		return groundItem{}, contract.CodeMissing
	}
	it := s.ground[idx]
	if int64(now) >= it.Until {
		s.ground = slices.Delete(s.ground, idx, idx+1)
		return groundItem{}, contract.CodeMissing
	}
	if rev != 0 && rev != it.Rev {
		return groundItem{}, contract.CodeRevision
	}
	if it.MapKey != mapKey {
		return groundItem{}, contract.CodeMissing
	}
	if cheb(x, y, it.X, it.Y) > pickReach {
		return groundItem{}, contract.CodeRange
	}
	if !it.available(cid, pid, int64(now)) {
		return groundItem{}, contract.CodeOwner
	}
	s.ground = slices.Delete(s.ground, idx, idx+1)
	s.changeGroundLocked(it.MapKey)
	return it, 0
}

// sweepGround 清到期地面件，由怪物 tick 循环顺带驱动。
func (s *NxServer) sweepGround() {
	now := int64(s.cap.Tick())
	s.groundMu.Lock()
	s.ground = pruneGround(s.ground, now)
	s.groundMu.Unlock()
}

// Read just the deadline unless a survivor actually needs moving. A failed
// pickup can restore a drop anywhere in ID order, so check the entire list.
func pruneGround(items []groundItem, now int64) []groundItem {
	keep := 0
	for i := range items {
		if items[i].Until <= now {
			continue
		}
		if i != keep {
			items[keep] = items[i]
		}
		keep++
	}
	return slices.Delete(items, keep, len(items))
}

// onDrink 是 5106 nx_drink：group 1生命/2法力（3增益未接）。
// 满值与冷却中都拒绝且不扣件；先拒后扣，扣件走 Consume 原子完成。
func (n *nxConn) onDrink(body []byte) {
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
	scene, group, iid, irev, ok := drinkFields(body)
	if !ok {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeFormat, 0, 0))
		return
	}
	if scene != n.act.scene {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeScene, 0, 0))
		return
	}
	if group != 1 && group != 2 {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeClosed, 0, 0))
		return
	}
	h, found := n.holding(iid)
	if !found {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeMissing, 0, 0))
		return
	}
	if h.Container != nxstore.BoxBag || !potGroup(h.Tpl, group) {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeClosed, 0, 0))
		return
	}
	now := int(n.s.cap.Tick())
	if group == 1 && now < n.act.pots.HPUntil || group == 2 && now < n.act.pots.MPUntil {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeBusy, 0, 0))
		return
	}
	if group == 1 && n.act.hp >= n.act.maxHP || group == 2 && n.act.mp >= n.act.maxMP {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeUnmet, 0, 0))
		return
	}
	p := n.act.pots
	p.HP, p.MP = 1, 1
	p.Life, p.Mana = n.act.hp, n.act.mp
	limit := n.act.maxHP
	if group == 2 {
		limit = n.act.maxMP
	}
	missing := n.act.maxHP - n.act.hp
	drank := p.Drink(now, limit, h.Tpl)
	if !drank {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeUnmet, 0, 0))
		return
	}
	bag, err := n.s.dir.Consume(n.aid, n.act.cid, n.conn, iid, irev, n.act.fieldPlace(p.Life))
	if err != nil {
		n.write(wire.MsgReject, rejectBody(0, nil, shopCode(err), 0, 0))
		return
	}
	n.act.pots = p
	if group == 1 {
		n.act.bigDoseGain = 0
		if h.Tpl == potHP+1 && p.Life < limit {
			large, _ := night.PotionOf(potHP + 2)
			n.act.bigDoseGain = min(limit, n.act.hp+large.Restore) - p.Life
		}
		n.act.hp = p.Life
		n.act.shortDose = h.Tpl == potHP && p.Life < limit
	} else if group == 2 {
		n.act.mp = p.Mana
	}
	n.act.bagRev = bag
	n.noteLocked()
	if n.writeSnapshotBeforeAdvice() && h.Tpl == potHP {
		n.notifyShoalDose(missing)
	}
}

func potGroup(tpl int, group byte) bool {
	pot, ok := night.PotionOf(tpl)
	return ok && pot.Group == group
}

// Throttle both the private message and the extra read for the tidy preview.
func (n *nxConn) allowSpaceHint() bool {
	a := n.act
	if !a.satchel || n.offered&contract.BitFieldUI == 0 {
		return false
	}
	now := n.s.cap.Tick()
	if now < a.nextSpaceHint {
		return false
	}
	a.nextSpaceHint = now + 3*contract.TickHz
	return true
}

func (n *nxConn) vaultSpaceHint(err error) {
	var full *nxstore.VaultSpaceError
	if !errors.As(err, &full) || !n.allowSpaceHint() {
		return
	}
	next := "请先腾出位置。"
	if n.s.dir.FitsAfterTidy(n.act.cid, full.Size) {
		next = "请在行囊拖动物品留出空位后再取回。"
	}
	msg := fmt.Sprintf("取回需要%d×%d连续空位。%s", full.Size.W, full.Size.H, next)
	n.write(wire.MsgText, textBody(n.act.scene, 0, "仓库", msg))
}

func (n *nxConn) lockerSpaceHint(err error) {
	var full *nxstore.LockerClaimError
	if !errors.As(err, &full) || !n.allowSpaceHint() {
		return
	}
	next := "请先腾出连续空位。"
	if full.FitsSorted {
		next = "请拖动行囊里的物品，留出连续空位再取回。"
	}
	msg := fmt.Sprintf("这件占%d×%d。%s", full.Size.W, full.Size.H, next)
	n.write(wire.MsgText, textBody(n.act.scene, 0, "暂存", msg))
}

func (n *nxConn) pickupSpaceHint(err error) {
	a := n.act
	var full *nxstore.LockerFullError
	if !errors.As(err, &full) || !n.allowSpaceHint() {
		return
	}
	msg := fmt.Sprintf("暂存已满。行囊留出%d×%d空位，或先领回%d件再拾取。", full.Size.W, full.Size.H, full.Need)
	if n.s.dir.FitsAfterTidy(a.cid, full.Size) {
		msg = fmt.Sprintf("暂存已满。请手动留出%d×%d空位，再拾取。", full.Size.W, full.Size.H)
	}
	n.write(wire.MsgText, textBody(a.scene, 0, "拾取", msg))
}

// onPick 是 5202 nx_pick。背包满时进本人暂存，提交失败放回原地。
func (n *nxConn) onPick(body []byte) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.offered&contract.BitItems == 0 {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeClosed, 0, 0))
		return
	}
	if n.act == nil {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodePhase, 0, 0))
		return
	}
	scene, dropID, dropRev, ok := pickFields(body)
	if !ok {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeFormat, 0, 0))
		return
	}
	if scene != n.act.scene {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeScene, 0, 0))
		return
	}
	if n.act.climb != nil {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeRange, 0, 0))
		return
	}
	it, code := n.s.takeGround(dropID, dropRev, n.act.cid, n.s.parties.partyOf(n.act.cid), n.act.mapKey, n.act.x, n.act.y, int(n.s.cap.Tick()))
	if code != 0 {
		n.write(wire.MsgReject, rejectBody(0, nil, code, 0, 0))
		return
	}
	stored := false
	if it.Coin > 0 {
		balance, rev, err := n.s.dir.PickCoin(n.aid, n.act.cid, n.conn, it.Coin)
		if err != nil {
			n.placeLoot(it, it.Land)
			n.write(wire.MsgReject, rejectBody(0, nil, shopCode(err), 0, 0))
			return
		}
		n.act.coins, n.act.walletRev = balance, rev
	} else {
		bag, overflow, err := n.s.dir.PickDrop(n.aid, n.act.cid, n.conn, nxstore.FieldDrop{
			Site: it.Site, Tpl: it.Tpl, Bind: it.Bind, Grade: it.Grade, Plus: it.Plus,
		})
		if err != nil {
			n.placeLoot(it, it.Land)
			n.write(wire.MsgReject, rejectBody(0, nil, shopCode(err), 0, 0))
			n.pickupSpaceHint(err)
			return
		}
		stored = overflow
		n.act.bagRev = bag
	}
	n.writeSnapshot()
	if n.groundCoins() {
		var b wire.Builder
		b.U32(1, n.act.scene)
		b.Q(2, it.ID)
		b.U32(4, uint32(it.Tpl))
		b.U32(5, uint32(it.Coin))
		if stored {
			b.U8(6, nxstore.BoxLocker)
		}
		receipt, _ := b.Bytes()
		n.write(wire.MsgPicked, receipt)
		n.sendGroundLocked()
	}
}

func (n *nxConn) onPrice(body []byte) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.offered&contract.BitItems == 0 {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeClosed, 0, 0))
		return
	}
	if n.act == nil {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodePhase, 0, 0))
		return
	}
	req, scene, kind, npc, object, revision, qty, unit, ok := priceFields(body)
	if !ok {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeFormat, 0, 0))
		return
	}
	if scene != n.act.scene {
		n.write(wire.MsgReject, rejectBody(req, nil, contract.CodeScene, 0, 0))
		return
	}
	if n.roadID != 0 || n.act.hp <= 0 || n.act.layer != 0 || !dataspec.Town(n.act.mapKey) || unit != 0 || qty < 1 || qty > 99 {
		n.write(wire.MsgReject, rejectBody(req, nil, contract.CodeRange, 0, 0))
		return
	}
	var total int64
	var obj, itemRev, saleRev int64
	var guard *nxstore.GuardQuote
	switch kind {
	case 1:
		price, ok := potionPrice(object)
		if object == nxstore.ReassignDew && n.canReassign(n.act) {
			if qty != 1 {
				n.write(wire.MsgReject, rejectBody(req, nil, contract.CodeRange, 0, 0))
				return
			}
			price, ok = nxstore.DewPrice, true
		}
		site := ".potion"
		if unitPrice, gear := nxstore.SmithPrice(int(object)); gear && object == int64(int(object)) {
			if npc != smithNPC || qty != 1 {
				n.write(wire.MsgReject, rejectBody(req, nil, contract.CodeRange, 0, 0))
				return
			}
			price, ok, site = unitPrice, true, ".smith"
		} else if object == nxstore.TownScroll {
			price, ok = nxstore.ScrollPrice, true
		}
		if !ok || (site == ".potion" && npc != potNPC) {
			n.write(wire.MsgReject, rejectBody(req, nil, contract.CodeClosed, 0, 0))
			return
		}
		if !n.s.nearSite(n.act.x, n.act.y, n.act.mapKey+site) {
			n.write(wire.MsgReject, rejectBody(req, nil, contract.CodeRange, 0, 0))
			return
		}
		total = int64(price) * int64(qty)
		obj = object
	case 2:
		site := ".potion"
		if npc == smithNPC {
			site = ".smith"
		}
		if (npc != potNPC && npc != smithNPC) || !n.s.nearSite(n.act.x, n.act.y, n.act.mapKey+site) {
			n.write(wire.MsgReject, rejectBody(req, nil, contract.CodeRange, 0, 0))
			return
		}
		h, ok := n.holding(object)
		if !ok {
			n.write(wire.MsgReject, rejectBody(req, nil, contract.CodeMissing, 0, 0))
			return
		}
		if h.Bind != 0 {
			n.write(wire.MsgReject, rejectBody(req, nil, contract.CodeBound, 0, 0))
			return
		}
		price, ok := potionPrice(int64(h.Tpl))
		if h.Tpl == nxstore.TownScroll {
			price, ok = nxstore.ScrollPrice, true
		}
		sell := price / 4
		if _, lv, gear := weaponInfo(h.Tpl); gear {
			sell, ok = 50+20*lv, true
		} else if offer, accepted := merchantResale(h); accepted && n.offered&contract.BitTraining != 0 {
			if revision <= 0 || revision != h.Rev {
				n.write(wire.MsgReject, rejectBody(req, nil, contract.CodeRevision, 0, 0))
				return
			}
			sell, ok, saleRev = offer, true, h.Rev
		}
		if !ok || h.Container != nxstore.BoxBag || int(qty) > h.Qty {
			n.write(wire.MsgReject, rejectBody(req, nil, contract.CodeClosed, 0, 0))
			return
		}
		itemRev = h.Rev
		total = int64(sell) * int64(qty)
		obj = object
	case 3:
		if npc != smithNPC || qty != 1 || !n.s.nearSite(n.act.x, n.act.y, n.act.mapKey+".smith") {
			n.write(wire.MsgReject, rejectBody(req, nil, contract.CodeRange, 0, 0))
			return
		}
		h, ok := n.holding(object)
		if !ok {
			n.write(wire.MsgReject, rejectBody(req, nil, contract.CodeMissing, 0, 0))
			return
		}
		if h.MaxDur <= 0 || h.Dur >= h.MaxDur {
			n.write(wire.MsgReject, rejectBody(req, nil, contract.CodeUnmet, 0, 0))
			return
		}
		fee, allowed := repairFee(h)
		if !allowed {
			n.write(wire.MsgReject, rejectBody(req, nil, contract.CodeClosed, 0, 0))
			return
		}
		itemRev = h.Rev
		total = fee
		obj = object
	case guardRecipe:
		if !n.smithRecipeEnabled(n.act, object) {
			n.write(wire.MsgReject, rejectBody(req, nil, contract.CodeClosed, 0, 0))
			return
		}
		if npc != smithNPC || qty != 1 || !n.s.nearSite(n.act.x, n.act.y, "royalia.smith") {
			n.write(wire.MsgReject, rejectBody(req, nil, contract.CodeRange, 0, 0))
			return
		}
		plan, err := n.s.dir.QuoteGuard(n.aid, n.act.cid, n.conn, object)
		if err != nil {
			n.write(wire.MsgReject, rejectBody(req, nil, shopCode(err), 0, 0))
			if s := plan.BlockedSize; n.act.satchel && errors.Is(err, nxstore.ErrSpace) && s.W*s.H > 1 {
				next := "请先腾出位置再询价。"
				if plan.FitsAfterTidy {
					next = "请拖动物品留出空间后再询价。"
				}
				msg := fmt.Sprintf("成品需要%d×%d连续空位。%s", s.W, s.H, next)
				n.write(wire.MsgText, textBody(n.act.scene, 0, "铁匠", msg))
			}
			return
		}
		guard = &plan
		obj, total = object, plan.Fee
	default:
		n.write(wire.MsgReject, rejectBody(req, nil, contract.CodeClosed, 0, 0))
		return
	}
	var wallet int64
	if guard != nil {
		wallet = guard.WalletRev
	} else {
		var err error
		_, wallet, err = n.s.dir.Wallet(n.act.cid)
		if err != nil {
			n.write(wire.MsgReject, rejectBody(req, nil, contract.CodeMissing, 0, 0))
			return
		}
	}
	n.act.quoteGuard, n.act.quoteAxes = guard, nil
	n.act.quoteReq = req
	n.act.quoteItemRev = itemRev
	n.act.quoteSaleRev = saleRev
	n.act.quoteAtSmith = npc == smithNPC
	n.act.quoteWallet = wallet
	n.act.quote++
	n.act.quoteRev = 1
	n.act.quoteKind = kind
	n.act.quoteObj = obj
	n.act.quoteQty = int(qty)
	n.act.quoteTotal = total
	n.act.quoteUntil = time.Now().UnixMilli() + quoteWindow
	n.write(wire.MsgQuote, quoteBody(n.act, n.s.rules))
	if guard != nil {
		for i, cost := range guard.Costs {
			if cost.Qty == 0 {
				continue
			}
			n.write(wire.MsgCost, guardCostBody(n.act, i+1, cost))
		}
	}
}

// Use the item's own level even when a veteran repairs beginner gear.
// Keep the opening discount and hold the rate through the ice valley:
// players relying on one skill wear both hands on more actions per kill.
func repairUnit(level int) int {
	switch {
	case level <= 18:
		regular := max(2, 5+level-max(0, 12-level))
		return min(regular, 5+3*max(0, level-13))
	case level <= 60:
		return min(30, max(20, level))
	default:
		return min(68, 30+3*(level-60)/2)
	}
}

// Both hands lose a point on each successful action. Keep the extra
// maintenance proportional to the secondary slot's smaller contribution.
func offhandRepairUnit(level int) int { return (repairUnit(level) + 4) / 5 }

func repairFee(h nxstore.Holding) (int64, bool) {
	if h.MaxDur <= 0 || h.Dur < 0 || h.Dur >= h.MaxDur || h.Tpl < 1001001 || h.Tpl >= 1090000 && !attire.Has(h.Tpl) || h.Tpl == 1071001 || h.Tpl == 1072001 {
		return 0, false
	}
	if _, lv, weapon := weaponInfo(h.Tpl); weapon && h.Bind == nxstore.BindStarter && lv == 1 && h.Grade == 0 {
		return 0, true
	}
	// The PC repair rate is the base-tier rate for every enhancement.
	unit := repairUnit(h.Tpl % 1000)
	if k := h.Tpl / 1000; k >= 1011 && k <= 1015 {
		unit = offhandRepairUnit(h.Tpl % 1000)
	}
	return int64(h.MaxDur-h.Dur) * int64(unit), true
}

func potionPrice(tpl int64) (int, bool) {
	if int64(int(tpl)) != tpl {
		return 0, false
	}
	pot, ok := night.PotionOf(int(tpl))
	return pot.Price, ok
}

func (n *nxConn) holding(iid int64) (nxstore.Holding, bool) {
	h, err := n.s.dir.CarriedItem(n.act.cid, iid)
	return h, err == nil
}

func (n *nxConn) onConfirm(body []byte) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.offered&contract.BitItems == 0 {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeClosed, 0, 0))
		return
	}
	if n.act == nil {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodePhase, 0, 0))
		return
	}
	scene, quote, quoteRev, walletRev, ok := confirmFields(body)
	if !ok {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeFormat, 0, 0))
		return
	}
	if scene != n.act.scene {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeScene, 0, 0))
		return
	}
	if n.act.quote == 0 || quote != n.act.quote || quoteRev != n.act.quoteRev || time.Now().UnixMilli() >= n.act.quoteUntil {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeQuote, 0, 0))
		return
	}
	if n.roadID != 0 || n.act.hp <= 0 || n.act.layer != 0 || !dataspec.Town(n.act.mapKey) {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeRange, 0, 0))
		return
	}
	kind := n.act.quoteKind
	if kind == reassignKind || kind == 1 && n.act.quoteObj == nxstore.ReassignDew && !n.canReassign(n.act) {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeClosed, 0, 0))
		return
	}
	if kind == guardRecipe && (n.act.quoteGuard == nil || !n.smithRecipeEnabled(n.act, n.act.quoteGuard.Recipe)) {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeClosed, 0, 0))
		return
	}
	_, smithPurchase := nxstore.SmithPrice(int(n.act.quoteObj))
	if kind == 3 || kind == guardRecipe || (kind == 2 && n.act.quoteAtSmith) || (kind == 1 && smithPurchase) {
		if !n.s.nearSite(n.act.x, n.act.y, n.act.mapKey+".smith") {
			n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeRange, 0, 0))
			return
		}
	} else if !n.s.nearSite(n.act.x, n.act.y, n.act.mapKey+".potion") {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeRange, 0, 0))
		return
	}
	coins, rev, err := n.s.dir.Wallet(n.act.cid)
	if err != nil {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeMissing, 0, 0))
		return
	}
	if rev != walletRev || rev != n.act.quoteWallet {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeRevision, 0, 0))
		return
	}
	if _, paid := night.Pay(int(coins), int(n.act.quoteTotal), true); kind != 2 && !paid {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeBalance, 0, 0))
		return
	}
	switch kind {
	case guardRecipe:
		coin, wrev, bag, err := n.s.dir.ForgeGuard(n.aid, n.act.cid, n.conn, *n.act.quoteGuard, n.act.quoteUntil)
		if !n.shopDone(err, coin, wrev, bag) {
			return
		}
		n.act.quoteGuard = nil
	case 1:
		coin, wrev, bag, berr := n.s.dir.Buy(n.aid, n.act.cid, n.conn, walletRev, n.act.quoteTotal, int(n.act.quoteObj), n.act.quoteQty)
		if !n.shopDone(berr, coin, wrev, bag) {
			return
		}
	case 2:
		coin, wrev, bag, serr := n.s.dir.Sell(n.aid, n.act.cid, n.conn, walletRev, n.act.quoteObj, n.act.quoteItemRev, n.act.quoteQty, n.act.quoteTotal)
		if !n.shopDone(serr, coin, wrev, bag) {
			return
		}
	case 3:
		coin, wrev, merr := n.s.dir.Mend(n.aid, n.act.cid, n.conn, walletRev, n.act.quoteObj, n.act.quoteItemRev, n.act.quoteTotal)
		if merr != nil {
			n.write(wire.MsgReject, rejectBody(0, nil, shopCode(merr), 0, 0))
			return
		}
		n.act.coins = coin
		n.act.walletRev = wrev
		if rev, err := n.s.dir.BagRev(n.act.cid); err == nil {
			n.act.bagRev = rev
		}
	default:
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeClosed, 0, 0))
		return
	}
	n.act.settledQuote = quote
	n.act.quoteUntil = 0
	n.writeSnapshot()
}

func (n *nxConn) shopDone(err error, coin, wrev, bag int64) bool {
	if err != nil {
		n.write(wire.MsgReject, rejectBody(0, nil, shopCode(err), 0, 0))
		return false
	}
	n.act.coins = coin
	n.act.walletRev = wrev
	n.act.bagRev = bag
	return true
}

func shopCode(err error) int {
	switch {
	case errors.Is(err, nxstore.ErrQuoteExpired):
		return contract.CodeQuote
	case errors.Is(err, nxstore.ErrSpace):
		return contract.CodeSpace
	case errors.Is(err, nxstore.ErrBalance):
		return contract.CodeBalance
	case errors.Is(err, nxstore.ErrBound):
		return contract.CodeBound
	case errors.Is(err, nxstore.ErrMissing):
		return contract.CodeMissing
	case errors.Is(err, nxstore.ErrUnmet):
		return contract.CodeUnmet
	case errors.Is(err, nxstore.ErrRevision):
		return contract.CodeRevision
	case errors.Is(err, nxstore.ErrRange):
		return contract.CodeRange
	case errors.Is(err, nxstore.ErrOwner):
		return contract.CodeOwner
	default:
		return contract.CodeClosed
	}
}

func (s *NxServer) nearSite(x, y int, key string) bool {
	if s.pack == nil {
		return false
	}
	for _, m := range s.pack.Merchants {
		if m.Key != key {
			continue
		}
		for i := 0; i+1 < len(m.Path); i += 2 {
			if cheb(x, y, m.Path[i], m.Path[i+1]) <= 2 {
				return true
			}
		}
	}
	return false
}

func hitBody(a *actor) []byte {
	return hitStrike(a, landHit{})
}

// hitLandedAt 是 Coeff=0 招式在 e 拍的「已出手」帧（战吼、风之步）。
func hitLandedAt(a *actor, skill int, seq uint32, tick int64) []byte {
	var b wire.Builder
	b.U32(1, a.scene)
	b.U32(2, seq)
	b.U32(3, a.eid)
	b.U32(4, a.eid)
	b.U32(5, uint32(skill))
	b.Q(6, tick)
	b.U16(8, 0)
	b.Q(9, 0)
	b.U32(11, uint32(a.hp))
	out, _ := b.Bytes()
	return out
}

// hitSeg 是一段独立结算的 5186 nx_hit：skill(5) 与段拍 tick(6) 盖戳，
// 段序即刻序，客户端按 tick 升序可见段序（E01 5186 既有字段，不新增协议号）。
func hitSeg(a *actor, hit landHit, skill int, seq uint32, tick int64) []byte {
	eid, dmg := hit.eid, hit.dmg
	var b wire.Builder
	b.U32(1, a.scene)
	b.U32(2, seq)
	b.U32(3, a.eid)
	b.U32(4, eid)
	b.U32(5, uint32(skill))
	b.Q(6, tick)
	flag := uint16(1)
	if dmg > 0 {
		flag = 0
	}
	b.U16(8, flag)
	b.Q(9, int64(dmg))
	b.U32(11, uint32(a.hp))
	if dmg > 0 && hit.critical {
		b.U8(12, 1)
	}
	if hit.ember {
		b.U8(13, 1)
	}
	out, _ := b.Bytes()
	return out
}

// E01 reserves phase 2 for interruption and phase 4 for completion.
const (
	castWindup    byte = 1
	castCommitted byte = 3
)

// castBody 是 5185 nx_cast 出手回执：phase=1 前摇，tick=b，end_tick=e。
// 形状字段 V06/02 接真值：11 dir 八向、14 shape、15 radius/线长、16 线半宽、
// 17 角度（月弧为正面 180 度）。18/19 用于直线瞄准、跃斩落点与已锁定地面中心。
func castBody(a *actor, skill uint32, begin, end int64) []byte {
	return castPhase(a, skill, castWindup, a.seq, begin, end, a.castAim)
}

func castPhase(a *actor, skill uint32, phase byte, seq uint32, begin, end int64, aim spellAim) []byte {
	var b wire.Builder
	b.U32(1, a.scene)
	b.U32(2, seq)
	b.U32(3, a.eid)
	b.U32(4, a.castTarget)
	b.U32(5, skill)
	b.U8(6, phase)
	b.Q(7, begin)
	b.Q(9, end)
	b.U8(11, uint8(aim.dir))
	b.U16(12, uint16(a.x*4+2))
	b.U16(13, uint16(a.y*4+2))
	b.U8(14, uint8(a.castKind))
	b.U16(15, uint16(a.castR1))
	b.U16(16, uint16(a.castR2))
	if a.castKind == night.KindArc {
		b.U16(17, 180)
	} else {
		b.U16(17, 0)
	}
	if a.castKind == night.KindLine || skill == leapSkill || a.castStep || phase == castCommitted {
		b.U16(18, uint16(aim.x*4+2))
		b.U16(19, uint16(aim.y*4+2))
	}
	if phase == castCommitted {
		b.U16(20, uint16(a.castSegs[len(a.castSegs)-1]))
		if night.IndependentGround(int(skill)) {
			b.U16(22, uint16(a.castRec))
		}
	} else if a.castLock {
		b.U8(21, 1)
	}
	if (lineStep(int(skill)) || skill == heroReturnSkill) && a.castStep {
		b.U8(23, 1)
	}
	out, _ := b.Bytes()
	return out
}

func hitStrike(a *actor, hit landHit) []byte {
	return hitSeg(a, hit, 0, a.seq, 0)
}

func quoteBody(a *actor, rules string) []byte {
	var b wire.Builder
	b.U32(1, a.scene)
	b.U8(2, 10)
	b.Q(3, a.cid)
	b.U32(5, a.batch)
	b.U16(6, 0)
	b.Q(7, a.quote)
	b.Q(9, a.quoteRev)
	b.U8(11, a.quoteKind)
	b.Q(12, a.quoteObj)
	if a.quoteGuard != nil {
		b.Q(14, nxstore.GuardRevision)
	} else if a.quoteAxes != nil {
		b.Q(14, 1)
	} else if a.quoteKind == 2 {
		b.Q(14, a.quoteSaleRev)
	} else {
		b.Q(14, 0)
	}
	b.U32(16, uint32(a.quoteQty))
	b.Q(17, 0)
	b.Q(19, a.quoteTotal)
	b.Q(21, 0)
	b.Q(23, a.quoteTotal)
	b.U16(25, 10000)
	b.Q(26, a.quoteUntil)
	_ = b.Str(28, rules)
	b.U32(29, a.quoteReq)
	b.Q(30, a.quoteWallet)
	if guard := a.quoteGuard; guard != nil {
		b.U32(32, uint32(guard.Tpl))
		b.U8(33, uint8(guard.Bind))
		b.U8(34, guard.Grade)
		if guard.Second != 0 {
			b.U32(35, uint32(guard.Second))
		}
	} else if a.quoteAxes != nil {
		a.quoteAxes.put(&b)
	}
	out, _ := b.Bytes()
	return out
}

func (n *nxConn) writeSnapshot() {
	if n.act == nil {
		return
	}
	a := n.act
	if a.maze.ID == noaVisit {
		n.refreshNoa()
	} else if a.maze.ID != 0 && a.mazeRev != n.s.mazeRev.Load() {
		n.s.fieldMu.Lock()
		gone := n.s.mazes[a.maze.ID] == nil
		n.s.fieldMu.Unlock()
		if gone {
			return
		} // syncMaze will publish the outside scene on the next tick.
	}
	holds, err := n.s.dir.Holdings(a.cid)
	if err != nil {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeMissing, 0, 0))
		return
	}
	previousLimit := a.maxHP
	n.prepareEquipment(holds)
	n.saveLifeAfterLimitChange(previousLimit)
	n.writeEquippedSnapshot(holds)
}

// A zero trail means full life on selection. Increasing capacity must not
// heal on takeover, and removing or breaking a ring must keep the clamp even
// if the player immediately equips another one. Preserve instance returns.
func (n *nxConn) saveLifeAfterLimitChange(previous int) {
	if previous > 0 && n.act.maxHP != previous && n.act.hp > 0 {
		n.savePlace()
	}
}

func (n *nxConn) prepareEquipment(holds []nxstore.Holding) {
	a := n.act
	a.weaponBonus = equippedBonus(a, holds)
	a.mainTemplate = 0
	a.offhand = handBonus{}
	a.accessories = accessoryBonus{}
	if n.s.pack != nil {
		a.loadEquipment(holds, n.s.pack.Runes)
	} else {
		updateLimits(a)
	}
}

func (n *nxConn) writeEquippedSnapshot(holds []nxstore.Holding) {
	a := n.act
	var outfit directory.Outfit
	outfit.Legend = byte(a.legend)
	a.wearableArmour = false
	a.hands = nxstore.CastHands{}
	for _, h := range holds {
		if h.Container != nxstore.BoxEquip {
			continue
		}
		if attire.Named(h.Tpl) && (!attire.ValidGrade(h.Tpl, h.Grade) || !a.wearer().CanEquip(h.Tpl, h.Slot)) {
			continue
		}
		if h.Slot == 11 {
			outfit.Cloak = uint32(h.Tpl)
		}
		if h.MaxDur > 0 && h.Dur <= 0 {
			switch {
			case h.Slot == 1:
				outfit.Broken |= 1
			case h.Slot >= 3 && h.Slot <= 7:
				outfit.Broken |= 1 << (h.Slot - 2)
			case h.Slot == 11:
				outfit.Broken |= 1 << 6
			}
		}
		if h.Slot >= 3 && h.Slot <= 11 && h.Dur > 0 && h.MaxDur > 0 {
			a.wearableArmour = true
		}
		if h.Slot == 1 {
			if h.Dur > 0 || h.MaxDur == 0 {
				a.hands[0] = h.IID
				a.mainTemplate = h.Tpl
			}
			outfit.Templates[0] = uint32(h.Tpl)
			if h.MaxDur == 0 || h.Dur > 0 {
				outfit.Grade = byte(max(1, min(7, h.Grade)))
				outfit.Plus = byte(max(0, min(15, h.Plus)))
			}
		} else if h.Slot == 2 {
			if a.offhand.skill != 0 {
				a.hands[1] = h.IID
			}
			outfit.Offhand = uint32(h.Tpl)
		} else if h.Slot == 11 && nxstore.ArmouredCloak(h.Tpl) && h.Dur > 0 {
			outfit.Armour[5] = byte(max(0, min(15, h.Plus)))
		} else if h.Slot >= 3 && h.Slot <= 7 {
			outfit.Templates[h.Slot-2] = uint32(h.Tpl)
			if h.Dur > 0 {
				outfit.Armour[h.Slot-3] = byte(max(0, min(15, h.Plus)))
			}
		}
	}
	// Party vitals are read from the directory. Passive healing and moving
	// the active bag charm can change them without changing the outfit.
	if changed := a.outfit != outfit; changed || a.vitalsChanged() {
		a.peerRefresh = a.peerRefresh || changed
		a.outfit = outfit
		n.noteLocked()
	}
	var seats []directory.Seat
	if a.climb == nil {
		seats = n.s.dir.SeenOnMap(a.cid, a.mapKey)
	}
	lockers, total, err := n.s.dir.LockerItems(a.cid)
	if err != nil {
		n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeMissing, 0, 0))
		return
	}
	if a.atVault() && n.offered&contract.BitItems != 0 {
		rows, err := n.s.dir.VaultItems(a.cid)
		if err != nil {
			n.write(wire.MsgReject, rejectBody(0, nil, contract.CodeMissing, 0, 0))
			return
		}
		holds = append(holds, rows...)
	}
	a.lockerTotal = total
	pages := 3 + len(holds) + len(seats) + len(lockers)
	a.batch++
	a.view++
	n.write(wire.MsgBegin, beginBody(n, a, pages))
	page := 0
	n.write(wire.MsgScene, sceneBody(n, a, page))
	page++
	n.write(wire.MsgSelf, selfBody(n, a, page))
	page++
	for _, seat := range seats {
		n.write(wire.MsgEntity, entityBody(a, page, seat, n.offered&contract.BitFormation != 0))
		page++
	}
	page = n.writeCells(a, page, holds, lockers)
	n.write(wire.MsgObjective, objectiveBody(n, a, page))
	n.write(wire.MsgEnd, endBody(n, a, pages))
	n.notifyWear(holds)
	n.notifySkills()
	n.notifyNoa()
}

func beginBody(n *nxConn, a *actor, pages int) []byte {
	var b wire.Builder
	putK(&b, a)
	b.U32(5, a.batch)
	b.Q(6, 0)
	b.Q(8, a.view)
	b.U16(10, uint16(pages))
	b.Q(11, int64(n.s.cap.Tick()))
	b.Q(13, time.Now().UnixMilli())
	_ = b.Str(15, n.s.rules)
	out, _ := b.Bytes()
	return out
}

func endBody(n *nxConn, a *actor, pages int) []byte {
	var b wire.Builder
	putK(&b, a)
	b.U32(5, a.batch)
	b.Q(6, a.view)
	b.U16(8, uint16(pages))
	out, _ := b.Bytes()
	return out
}

func sceneBody(n *nxConn, a *actor, page int) []byte {
	g := n.s.terrain(a.mapKey)
	w, h := 96, 64
	if g != nil {
		w, h = g.W, g.H
	}
	// Reserve the common case. The optional entrance list can grow it.
	size := 224
	if a.maze.ID != 0 && n.offered&contract.BitMaze != 0 {
		size = 448 // floor description and walk mask
	} else if n.s.elevation != nil && a.mapKey == "royalia" {
		size = 288 // 3D terrain digest
	}
	b := wire.NewBuilder(size)
	putP(&b, a, page)
	_ = b.Str(7, a.wireMap())
	b.U32(8, n.s.zoneID(a.zoneKey))
	b.U16(9, 1)
	b.Q(10, 0)
	b.U32(12, a.eid)
	b.U16(13, uint16(a.x*4+2))
	b.U16(14, uint16(a.y*4+2))
	b.Q(15, 1)
	b.U16(17, uint16(w))
	b.U16(18, uint16(h))
	_ = b.Str(19, terrainHex(n))
	b.U32(20, 0)
	b.Q(21, 0)
	if n.offered&contract.BitMaze != 0 {
		n.s.mazeScene(a, &b)
	}
	// New clients query personal commissions only when the server supports them.
	if n.offered&contract.BitChapter != 0 {
		b.U8(32, 1)
	}
	if n.s.elevation != nil && a.mapKey == "royalia" {
		b.U8(25, a.layer)
		_ = b.Str(26, n.s.elevation.digest)
	}
	if a.climb != nil {
		b.U8(27, byte(a.checkpoint()))
		if r := a.climb; r != nil {
			b.U8(28, byte(r.number))
			b.U8(29, byte(r.seal))
			b.U8(30, byte(r.remaining()))
			if r.ready {
				b.U8(31, 1)
			}
			if n.offered&contract.BitFieldUI != 0 {
				if ticks := r.hazardTicks(); ticks > 0 {
					b.U16(44, uint16(ticks))
				}
			}
		}
	}
	if a.stepTicks > 0 {
		b.U8(23, a.stepTicks)
	}
	if a.stepOffset != 0 {
		b.U16(24, a.stepOffset)
	}
	if n.offered&contract.BitFieldUI != 0 {
		b.U32(43, a.moveOrigin())
		if a.pin.until > 0 {
			a.putPin(&b, int(n.s.cap.Tick()))
		}
		var services byte
		if n.guardEnabled(a) {
			services |= 1 | 16 // guard set and the forest feather cloak (531)
		}
		if n.canReassign(a) {
			services |= 2
		}
		if n.harmonyEnabled(a) {
			services |= 4 | 8 | 64 // harmony, rune and bound pattern recipes
		}
		if a.starterPending && n.starterSupplyGate(a) == 0 {
			services |= starterSuppliesService
		}
		if services != 0 {
			b.U8(45, services)
		}
	}
	out, _ := b.Bytes()
	return out
}

func (a *actor) skillCost(row night.Skill) int {
	tier := progress.MasteryTier("skill", a.training.Skills[row.No-1], a.level)
	// The focus, tome and crest each add a reserve outside the cost base.
	cost := (a.maxMP - a.offhand.mana - a.accessories.mana) * row.MP * (10000 - 200*tier)
	if a.runes.ordered(2000035) {
		cost = cost * 9 / 10
	}
	return (cost + 99999999) / 100000000
}

func (a *actor) putSkills(b *wire.Builder, now int) {
	// All field skills share castNext. Report committed time only, in 50 ms ticks.
	remaining := max(0, a.castNext-now)
	b.U16(41, uint16(remaining))
	b.U16(42, uint16(a.castCD))
	for i := 1; i <= 4; i++ {
		if row, ok := night.SkillOf(a.job*100 + i); ok && row.Coeff > 0 {
			b.U32(byte(42+i), uint32(a.skillCost(row)))
		}
	}
}

const gearMasteryAvailable byte = 1 << 6 // SELF.63, independent of tier or equipment

func selfBody(n *nxConn, a *actor, page int) []byte {
	var b wire.Builder
	putP(&b, a, page)
	b.Q(7, a.cid)
	b.Q(9, a.charRev)
	b.U16(11, uint16(a.level))
	b.U8(12, byte(progress.Rank(a.level)))
	b.Q(13, int64(a.training.XP))
	b.Q(15, int64(progress.Need(a.level)))
	b.U32(17, uint32(a.hp))
	b.U32(18, uint32(a.maxHP))
	b.U32(19, uint32(a.mp))
	b.U32(20, uint32(a.maxMP))
	if a.legend != 0 {
		b.U8(67, byte(a.legend))
	}
	if a.downUntil != 0 || a.flashUntil != 0 {
		now := int(n.s.cap.Tick())
		b.U16(65, uint16(max(0, a.downUntil-now)))
		b.U16(66, uint16(max(0, a.flashUntil-now)))
	}
	b.Q(21, a.coins)
	b.Q(23, a.walletRev)
	b.Q(25, a.bagRev)
	if n.offered&contract.BitTraining != 0 {
		b.U32(27, uint32(a.training.Job))
		b.U32(28, uint32(a.training.Skills[0]))
		b.U32(29, uint32(a.training.Gear))
	}
	if n.offered&contract.BitFieldUI != 0 {
		b.U32(30, uint32(a.hunt.Beasts))
		b.U32(31, uint32(a.hunt.Fangs))
		b.U8(32, learnedMask(a))
		b.U8(33, bookMask(a))
		b.U32(34, uint32(a.weaponBonus))
		for i, v := range a.training.Skills {
			b.U32(byte(35+i), uint32(v))
		}
		now := int(n.s.cap.Tick())
		a.putSkills(&b, now)
		// Optional remaining ticks, only after a successful consumption.
		if a.pots.HPUntil > now {
			b.U16(61, uint16(a.pots.HPUntil-now))
		}
		if a.pots.MPUntil > now {
			b.U16(62, uint16(a.pots.MPUntil-now))
		}
		skills := a.fieldSkillCaps()
		if n.offered&contract.BitTraining != 0 {
			skills |= gearMasteryAvailable
		}
		if skills != 0 {
			b.U8(63, skills)
		}
		for i := 5; i <= 6; i++ {
			if row, ok := night.SkillOf(a.job*100 + i); ok {
				b.U32(byte(50+i), uint32(a.skillCost(row)))
			}
		}
		b.U8(57, byte(a.fieldCharge()))
		b.U32(58, uint32(a.shieldTotal(now)))
		b.U8(59, a.honours())
		if a.lockerTotal > 0 {
			b.U32(60, uint32(a.lockerTotal))
		}
		b.Q(47, a.settledQuote)
		b.U32(49, a.returns)
		b.U8(50, byte(a.runes.skill))
		if a.runes.has(2000033) {
			b.U16(51, uint16(max(0, a.wardUntil-int(n.s.cap.Tick()))))
		}
		b.U16(52, uint16(a.equipmentLuck()))
		if hp, mp := a.recoveryBP(); hp > 0 {
			b.U16(53, uint16(hp))
			b.U16(54, uint16(mp))
		}
	}
	if a.satchel && contract.SupportsSatchel(n.offered) {
		b.U8(64, 1)
	}
	out, _ := b.Bytes()
	return out
}

func objectiveBody(n *nxConn, a *actor, page int) []byte {
	state := byte(1)
	if a.board >= boardNeed {
		state = 2
	}
	var b wire.Builder
	putP(&b, a, page)
	b.U32(7, dutyQuest)
	b.U32(8, 1)
	b.U32(9, uint32(a.board))
	b.U32(10, boardNeed)
	b.U8(11, state)
	b.Q(12, 1)
	out, _ := b.Bytes()
	return out
}

func putK(b *wire.Builder, a *actor) {
	b.U32(1, a.scene)
	b.U8(2, 1)
	b.Q(3, a.cid)
}

func putP(b *wire.Builder, a *actor, page int) {
	putK(b, a)
	b.U32(5, a.batch)
	b.U16(6, uint16(page))
}

func terrainHex(n *nxConn) string {
	key := "royalia"
	if n.act != nil && n.act.mapKey != "" {
		key = n.act.mapKey
	}
	var raw []byte
	switch {
	case key == noaMap:
		raw = []byte(n.s.pack.Temple.Mask)
	case mazeKey(key):
		raw = []byte(n.s.pack.Mazes[key[4]-'0'].Mask)
	default:
		path := "terrain/" + key + ".terrain"
		if digest := n.s.pack.TerrainSHA[path]; digest != "" {
			return digest
		}
		// Hand-built packs and unknown keys retain the raw-byte fallback.
		raw = n.s.pack.FileBytes[path]
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func cellOf(q uint16) (int, bool) {
	if q < 2 || (int(q)-2)%4 != 0 {
		return 0, false
	}
	return (int(q) - 2) / 4, true
}

func (g routeGrid) detour(x0, y0, x1, y1 int) ([][2]int, bool) {
	if g.BlockedAt(x1, y1) || !g.inZone(x1, y1) {
		return nil, false
	}
	if x0 == x1 && y0 == y1 {
		return nil, true
	}
	if x0 < 0 || y0 < 0 || x0 >= g.W || y0 >= g.H {
		return nil, false
	}
	// Keep incoming directions for backtracking. The search queue only
	// needs its live frontier, not the cells already visited.
	offsets := [...]int{1, -1, g.W, -g.W}
	start, goal := y0*g.W+x0, y1*g.W+x1
	via := make([]byte, g.W*g.H)
	via[start] = 255
	queue := make([]int32, 1, min(len(via), 4*min(g.W, g.H)))
	queue[0] = int32(start)
	head := 0
	for head < len(queue) && via[goal] == 0 {
		cur := int(queue[head])
		head++
		// Compact only after at least half the buffer has been consumed.
		if head >= (cap(queue)+1)/2 {
			queue = queue[:copy(queue, queue[head:])]
			head = 0
		}
		x, y := cur%g.W, cur/g.W
		for i, delta := range [][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			nx, ny := x+delta[0], y+delta[1]
			idx := cur + offsets[i]
			if g.BlockedAt(nx, ny) || via[idx] != 0 || !g.inZone(nx, ny) {
				continue
			}
			via[idx] = byte(i + 1)
			if idx == goal {
				break
			}
			queue = append(queue, int32(idx))
		}
	}
	if via[goal] == 0 {
		return nil, false
	}
	var rev [][2]int
	for at := goal; at != start; at -= offsets[via[at]-1] {
		rev = append(rev, [2]int{at % g.W, at / g.W})
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev, true
}

func cheb(ax, ay, bx, by int) int {
	dx, dy := ax-bx, ay-by
	if dx < 0 {
		dx = -dx
	}
	if dy < 0 {
		dy = -dy
	}
	if dx > dy {
		return dx
	}
	return dy
}

func moveFields(body []byte) (scene, seq uint32, mode byte, x, y uint16, walking bool, level byte, origin uint32, ok bool) {
	fs, err := wire.Parse(body)
	if err != nil {
		return
	}
	m := wire.FieldMap(fs)
	scene, ok1 := wire.U32(m[1])
	seq, ok2 := wire.U32(m[2])
	mode, ok3 := u8(m[3])
	x, ok4 := wire.U16(m[5])
	y, ok5 := wire.U16(m[6])
	_, ok6 := u8(m[4])
	_, ok7 := wire.U32(m[7])
	if raw, present := m[9]; present {
		v, valid := u8(raw)
		if !valid || v > 1 {
			return
		}
		level = v
	}
	// Optional pace only requests a slower walk. The server chooses both rates.
	if raw, present := m[8]; present {
		pace, valid := u8(raw)
		if !valid || pace > 1 {
			return
		}
		walking = pace == 1
	}
	if raw, present := m[10]; present {
		v, valid := wire.U32(raw)
		if !valid || v == 0 {
			return
		}
		origin = v
	}
	return scene, seq, mode, x, y, walking, level, origin, ok1 && ok2 && ok3 && ok4 && ok5 && ok6 && ok7
}

func interactFields(body []byte) (scene, seq uint32, verb byte, ok bool) {
	fs, err := wire.Parse(body)
	if err != nil {
		return
	}
	m := wire.FieldMap(fs)
	scene, ok1 := wire.U32(m[1])
	seq, ok2 := wire.U32(m[2])
	target, ok3 := wire.U32(m[3])
	verb, ok4 := u8(m[4])
	return scene, seq, verb, ok1 && ok2 && ok3 && ok4 && (verb != starterSuppliesVerb || target == 0)
}

func questFields(body []byte) (scene, quest uint32, verb byte, ok bool) {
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
	quest, ok5 := wire.U32(m[5])
	if _, okLo := wire.U32(m[6]); !okLo {
		return
	}
	if _, okHi := wire.U32(m[7]); !okHi {
		return
	}
	verb, ok8 := u8(m[8])
	if _, okC := wire.U32(m[9]); !okC {
		return
	}
	if _, okN := wire.U32(m[10]); !okN {
		return
	}
	return scene, quest, verb, ok1 && ok5 && ok8
}

// Each required item tag must appear exactly once. Ignore newer extensions.
func itemFieldMap(body []byte, required byte) map[byte]wire.Field {
	fs, err := wire.Parse(body)
	if err != nil {
		return nil
	}
	m := make(map[byte]wire.Field, required)
	for _, f := range fs {
		if f.Tag > required {
			continue
		}
		if _, duplicate := m[f.Tag]; duplicate {
			return nil
		}
		m[f.Tag] = f
	}
	if len(m) != int(required) {
		return nil
	}
	return m
}

// Drinking and picking up share the same required tags, except that
// tag 7 is a potion group or a ground entity. Legacy requests explicitly
// encode revision zero. A missing half of a revision must never imply it.
func fieldItemFields(body []byte) (scene uint32, action wire.Field, id, rev int64, ok bool) {
	m := itemFieldMap(body, 11)
	if m == nil || !qPresent(m, 3) || !qPresent(m, 5) {
		return
	}
	scene, okScene := wire.U32(m[1])
	_, okOp := wire.Str(m[2])
	id, okID := qOf(m, 8)
	rev, okRev := qOf(m, 10)
	return scene, m[7], id, rev, okScene && okOp && okID && okRev && rev >= 0
}

func drinkFields(body []byte) (scene uint32, group byte, iid, irev int64, ok bool) {
	scene, action, iid, irev, complete := fieldItemFields(body)
	group, valid := u8(action)
	return scene, group, iid, irev, complete && valid
}

func pickFields(body []byte) (scene uint32, dropID, dropRev int64, ok bool) {
	scene, action, dropID, dropRev, complete := fieldItemFields(body)
	_, valid := wire.U32(action)
	return scene, dropID, dropRev, complete && valid
}

type actionPoint struct {
	kind   byte
	xq, yq uint16
	origin uint32
}

func actionFields(body []byte) (scene, seq uint32, phase, act byte, skill, target uint32, point actionPoint, ok bool) {
	fs, err := wire.Parse(body)
	if err != nil {
		return
	}
	m := wire.FieldMap(fs)
	scene, ok1 := wire.U32(m[1])
	seq, ok2 := wire.U32(m[2])
	_, ok3 := wire.U32(m[3])
	phase, ok4 := u8(m[4])
	act, ok5 := u8(m[5])
	_, ok6 := u8(m[6])
	skill, ok7 := wire.U32(m[7])
	kind, ok8 := u8(m[8])
	target, ok9 := wire.U32(m[9])
	xq, ok10 := wire.U16(m[10])
	yq, ok11 := wire.U16(m[11])
	point = actionPoint{kind: kind, xq: xq, yq: yq}
	if f, present := m[12]; present && groundStep(skill, kind) {
		var valid bool
		point.origin, valid = wire.U32(f)
		if !valid || point.origin == 0 {
			return
		}
	}
	return scene, seq, phase, act, skill, target, point, ok1 && ok2 && ok3 && ok4 && ok5 && ok6 && ok7 && ok8 && ok9 && ok10 && ok11
}

func priceFields(body []byte) (req, scene uint32, kind byte, npc uint32, object, revision int64, qty uint32, unit int64, ok bool) {
	m := itemFieldMap(body, 14)
	if m == nil {
		return
	}
	req, okReq := wire.U32(m[1])
	scene, okScene := wire.U32(m[2])
	kind, okKind := u8(m[3])
	npc, okNPC := wire.U32(m[4])
	object, okObj := qOf(m, 5)
	revision, okRev := qOf(m, 7)
	qty, okQty := wire.U32(m[9])
	option, okOpt := wire.U32(m[10])
	extra, okEx := qOf(m, 11)
	unit, okUnit := qOf(m, 13)
	if kind == guardRecipe && (revision != nxstore.GuardRevision || option != 0 || extra != 0) {
		return
	}
	ok = okReq && okScene && okKind && okNPC && okObj && okRev && okQty && okOpt && okEx && okUnit
	return
}

func confirmFields(body []byte) (scene uint32, quote, quoteRev, walletRev int64, ok bool) {
	m := itemFieldMap(body, 12)
	if m == nil || !qPresent(m, 3) || !qPresent(m, 5) {
		return
	}
	scene, okScene := wire.U32(m[1])
	_, okOp := wire.Str(m[2])
	quote, okQuote := qOf(m, 7)
	quoteRev, okRev := qOf(m, 9)
	walletRev, okWallet := qOf(m, 11)
	ok = okScene && okOp && okQuote && okRev && okWallet
	return
}
