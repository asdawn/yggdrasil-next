package gate

import (
	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/attire"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

// Dig site IDs are positive. This permanent hall is never a discoverable
// dig event, and is excluded from weekly cleanup and public portal lists.
const (
	noaVisit       = -1
	noaMap         = "maze0_noa"
	noaZone        = noaMap + ".hall"
	noaX, noaY     = 624, 7
	hydraX, hydraY = 50, 34
	hydraLevel     = 180
)

// Only actual movement can cross the seam. No public gate, proximity
// interaction, chart, or login at the return address can reveal it.
func (n *nxConn) enterTemple(step moveStep) bool {
	a := n.act
	if a.mapKey != "sands" || step.x != noaX || step.y != noaY || step.level != 0 ||
		a.climb != nil || a.maze.ID != 0 || a.hp <= 0 || n.offered&contract.BitMaze == 0 {
		return false
	}
	s := n.s
	if err := s.dir.SavePlace(a.cid, "sands", noaX, noaY, a.board, a.hp, 0); err != nil {
		a.path = nil
		n.write(wire.MsgReject, rejectBody(a.seq, nil, contract.CodeBusy, 0, 0))
		return true
	}
	s.fieldMu.Lock()
	if s.hydraEID == 0 {
		m := worldBoss{noaZone, s.pack.Temple.Boss, hydraX, hydraY, hydraLevel}.spawn()
		m.Max *= 4
		m.HP = m.Max
		m.Tactic = night.Hydra
		s.mobs = append(s.mobs, m)
		s.hydraEID = uint32(len(s.mobs))
		s.freezeMobsLocked()
	}
	s.fieldMu.Unlock()
	a.mazeRev = ^uint64(0)
	a.reportedNoa = noaReport{}
	a.maze = mazeVisit{noaVisit, nxstore.DigSite{Map: "sands", X: noaX, Y: noaY}, 1}
	n.relocate(gateLink{noaMap, mazeStartX, mazeStartY})
	return true
}

type noaReport struct {
	ready bool
	stage byte
}

// Announce a visit once, then only a change of the character's own
// blessing. The complete snapshot must precede this private message.
func (n *nxConn) notifyNoa() {
	a := n.act
	if a.maze.ID != noaVisit || a.mazeRev != n.s.mazeRev.Load() {
		return
	}
	current := noaReport{ready: true, stage: a.training.Noa}
	if current == a.reportedNoa {
		return
	}
	arrival := !a.reportedNoa.ready
	a.reportedNoa = current
	var msg string
	switch a.training.Noa {
	case progress.NoaBlessed:
		if a.job == contract.HeroJob {
			msg = "你获得了我的祝福。英灵保留自身的职业。"
			if arrival {
				msg = "英灵已获祝福，保留原职业，无需再战九头蛇。"
			}
		} else {
			msg = "你获得了我的祝福。来囚台与我交谈，可转为无职。"
			if arrival {
				msg = "你已有祝福。想转为无职，可直接来囚台找我。"
			}
		}
	case progress.Jobless:
		msg = "已转无职，保留招式。经验和熟练度按一成获得。跨系时，打怪和挖宝的普通主手随所持武器。"
		if arrival {
			msg = "你已转为无职。主手可跨系，副手仍限原职业。"
		}
	default:
		msg = "避开九格毒潮。九头蛇倒下前两秒内命中它，留在殿内获得祝福。"
	}
	n.write(wire.MsgText, textBody(a.scene, 0, "Noa Titan", msg))
}

// fieldMu serializes the lethal hit, the list of contributors and the
// grant. A failed commit leaves the guardian alive for the next attack.
func (s *NxServer) hurtHydra(a *actor, m *night.MobActor, eid uint32, damage int) int {
	if eid != s.hydraEID || a.mapKey != noaMap || m.Zone != noaZone || m.HP <= 0 {
		return 0
	}
	now := s.cap.Tick()
	if damage >= m.HP {
		helpers := make(map[int64]bool)
		for id, h := range s.hitRoster[int(eid)-1] {
			if now-h.tick <= 2*contract.TickHz {
				helpers[id] = true
			}
		}
		if err := s.dir.BlessNoa(a.cid, a.scene, noaMap, helpers); err != nil {
			return 0
		}
		s.mazeRev.Add(1)
	}
	m.Hurt(int(now), damage)
	return damage
}

func (n *nxConn) refreshNoa() {
	a := n.act
	rev := n.s.mazeRev.Load()
	if a.training.Noa == 0 && a.mazeRev != rev {
		t, err := n.s.dir.Training(a.cid)
		if err != nil {
			return
		}
		a.applyTraining(t)
	}
	a.mazeRev = rev
}

func (s *NxServer) templeScene(b *wire.Builder) {
	b.U8(34, 1)
	b.U8(35, 1)
	b.U8(36, 0)
	_ = b.Str(37, s.pack.Temple.Name+" · Noa Titan")
	_ = b.Str(38, s.pack.Temple.Mask)
	b.U16(40, hydraLevel)
	b.U8(41, 1)
}

func (n *nxConn) chooseJobless() int {
	a := n.act
	if a.maze.ID != noaVisit || a.mapKey != noaMap || cheb(a.x, a.y, mazeGoalX, mazeGoalY) > 1 {
		return contract.CodeRange
	}
	if a.training.Noa == progress.Jobless {
		return contract.CodeClaimed
	}
	if a.job == contract.HeroJob || a.training.Noa != progress.NoaBlessed {
		return contract.CodeUnmet
	}
	if err := n.s.dir.ChooseJobless(n.aid, a.cid, n.conn); err != nil {
		return contract.CodeBusy
	}
	a.training.Noa = progress.Jobless
	a.charRev++
	updateLimits(a)
	a.hp, a.mp = min(a.hp, a.maxHP), min(a.mp, a.maxMP)
	n.savePlace()
	n.noteLocked()
	n.writeSnapshot()
	n.writeAxes()
	return 0
}

func (a *actor) jobless() bool { return a.training.Noa == progress.Jobless }

// Only a usable cross-school main hand changes standard replacement drops.
// The named spine bow uses the longbow family, never the named reward ID.
func (a *actor) replacementFamily() int {
	if !a.jobless() || a.job < 1 || a.job > 5 {
		return 0
	}
	job, level, ok := weaponInfo(a.mainTemplate)
	if !ok || job == a.job || job > 5 || level > a.level {
		return 0
	}
	if a.mainTemplate == nxstore.SpineBow {
		return 23
	}
	return attire.Family(a.mainTemplate) - 1000
}

// The old job still identifies the original combat school and appearance.
// The jobless profile has no sex- or class-specific automatic growth.
func (a *actor) naked(level int) (progress.Axes, bool) {
	if a.jobless() {
		v := 10 + level - 1
		return progress.Axes{v, v, v, v}, level >= 1 && level <= 200
	}
	return progress.Naked(a.job, a.sex, level)
}

func (a *actor) wearer() nxstore.Wearer {
	stats, _ := a.naked(a.level)
	eff, _, _ := progress.Effective(a.invested, a.level)
	for i := range stats {
		stats[i] += eff[i]
	}
	// Stella uses the regular mage line, which only has one outfit profile.
	profileSex := a.sex
	if a.legend == 35 && a.job == 2 {
		profileSex = 1
	}
	return nxstore.Wearer{Job: a.job, Level: a.level, Sex: profileSex, Stats: stats, Jobless: a.jobless()}
}

func (a *actor) equipJob(tpl int) int {
	return a.wearer().JobFor(tpl)
}
