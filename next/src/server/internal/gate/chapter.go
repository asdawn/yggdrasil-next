package gate

import (
	"errors"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/sim/road"
	"reliquia/server/internal/wire"
)

// Town, field and expedition progress are separate from transient dialog UI.
var chapterStops = map[byte]gateLink{
	road.AcceptLetter: {"royalia", 51, 28}, road.ReturnBell: {"royalia", 51, 28},
	road.AskInn: {"royalia", 53, 34}, road.Supper: {"royalia", 53, 34},
	road.Bake: {"royalia", 44, 28}, road.Commend: {"royalia", 46, 55},
	road.FileReport: {"royalia", 46, 34}, road.MendAxle: {"royalia", 32, 34},
	road.BuyRed: {"royalia", 57, 29}, road.BuyBlue: {"royalia", 57, 29},
	road.Reunion: {"royalia", 50, 55},
	road.Carry:   {"grassland", 32, 32}, road.Deliver: {"grassland", 8, 32},
	road.Dig: {"grassland", 416, 32},
}

func atChapterStop(a *actor, action byte) bool {
	loc, ok := chapterStops[action]
	if action >= road.Forge && action <= road.Unfit {
		loc, ok = gateLink{"royalia", 27, 35}, true
	}
	return ok && a.mapKey == loc.toMap && cheb(a.x, a.y, loc.toX, loc.toY) <= 2
}

func (n *nxConn) sendChapter(action byte, status int) {
	if !n.journalEnabled() || n.offered&contract.BitChapter == 0 {
		return
	}
	a := n.act
	c := a.road.Chapter
	var left uint64
	if now := n.s.cap.Tick(); a.escortUntil > now {
		left = a.escortUntil - now
	}
	var b wire.Builder
	for i, value := range [...]uint32{a.scene, c.Revision, c.Steps, c.Bronze, uint32(c.Forged), uint32(c.Tempered), uint32(c.Socket), c.Vaults, c.Best, uint32(left), uint32(action), uint32(status)} {
		b.U32(byte(i+1), value)
	}
	body, _ := b.Bytes()
	n.write(wire.MsgChapter, body)
}

func (n *nxConn) cancelEscort() {
	if n.act.escortUntil != 0 {
		n.act.escortUntil = 0
		n.sendChapter(0, 0)
	}
}

func (n *nxConn) chapterAction(action byte, expected int64) {
	a := n.act
	if !atChapterStop(a, action) {
		n.sendChapter(action, 1)
		return
	}
	c := a.road.Chapter
	if int64(c.Revision) != expected {
		n.sendChapter(action, 2)
		return
	}
	switch action {
	case road.Carry:
		now := n.s.cap.Tick()
		if c.Steps&road.Scout != 0 || a.escortUntil > now {
			n.sendChapter(action, 3)
			return
		}
		a.escortUntil = now + 900
		n.sendChapter(action, 0)
		return
	case road.Deliver:
		if a.escortUntil <= n.s.cap.Tick() {
			n.sendChapter(action, 4)
			return
		}
	case road.Supper:
		if c.Steps&road.Bread == 0 {
			n.sendChapter(action, 3)
			return
		}
		a.hp, a.mp = a.maxHP, a.maxMP
		n.savePlace()
		n.noteLocked()
		n.writeSnapshot()
		n.sendChapter(action, 0)
		return
	}
	p, err := n.s.dir.ExpeditionAction(n.aid, a.cid, n.conn, action, expected)
	if err != nil {
		status := 3
		if errors.Is(err, nxstore.ErrSpace) {
			status = 5
		}
		if errors.Is(err, nxstore.ErrRoadConflict) {
			status = 2
		}
		n.sendChapter(action, status)
		return
	}
	if action == road.Deliver {
		a.escortUntil = 0
	}
	a.road, a.bagRev = p, p.BagRev
	if action == road.BuyRed || action == road.BuyBlue {
		n.writeSnapshot()
	}
	n.sendChapter(action, 0)
}
