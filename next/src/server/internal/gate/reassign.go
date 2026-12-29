package gate

import (
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

const (
	reassignKind     byte = 11
	previewAxes      byte = 3
	confirmAxes      byte = 4
	mentorX, mentorY      = 38, 30 // W01 royalia.mentor
)

type statsToken struct {
	charRev, quote, revision int64
}

type axisPreview struct {
	plan                   nxstore.ReassignQuote
	origin                 uint32
	hp, mp, attack, armour int
}

func (n *nxConn) canReassign(a *actor) bool {
	const required = contract.BitItems | contract.BitCombat | contract.BitFieldUI
	return n.offered&required == required && a.mapKey == "royalia"
}

func (p *axisPreview) put(b *wire.Builder) {
	eff, pending, free := progress.Effective(p.plan.Target, p.plan.Level)
	for row, points := range []progress.Axes{p.plan.Target, eff, pending} {
		for i, v := range points {
			b.U16(byte(32+row*4+i), uint16(v))
		}
	}
	b.U16(44, uint16(free))
	b.U32(45, uint32(p.hp))
	b.U32(46, uint32(p.mp))
	b.U32(47, uint32(p.attack))
	b.U32(48, uint32(p.armour))
	b.U8(49, 0) // no field equipment currently requires an invested stat
	b.U16(50, uint16(p.plan.Have))
}

func projectAxes(a *actor, plan nxstore.ReassignQuote) axisPreview {
	next := *a
	next.invested = plan.Target
	updateLimits(&next)
	atk, _ := next.attack()
	return axisPreview{plan: plan, origin: a.moveOrigin(), hp: next.maxHP, mp: next.maxMP, attack: atk, armour: next.arm}
}

// The mentor uses the existing quote identity but only 5101 can commit the
// four exact displayed values. The normal shop path must not consume dew.
func (n *nxConn) reassign(mode byte, target progress.Axes, token statsToken) int {
	a := n.act
	if !n.canReassign(a) {
		return contract.CodeClosed
	}
	if n.roadID != 0 || a.climb != nil || a.maze.ID != 0 || a.hp <= 0 || a.layer != 0 || cheb(a.x, a.y, mentorX, mentorY) > 2 {
		return contract.CodeRange
	}
	if a.casting || len(a.segs) > 0 || len(a.embers) > 0 || int(n.s.cap.Tick()) < a.busyUntil {
		return contract.CodeBusy
	}
	if mode == confirmAxes && (a.quoteAxes == nil || a.quoteKind != reassignKind || token.quote != a.quote || token.revision != a.quoteRev || time.Now().UnixMilli() >= a.quoteUntil) {
		return contract.CodeQuote
	}
	if token.charRev != a.charRev {
		return contract.CodeRevision
	}
	if mode == previewAxes {
		if token.quote != 0 || token.revision != 0 {
			return contract.CodeFormat
		}
		plan, err := n.s.dir.QuoteReassignment(n.aid, a.cid, n.conn, target)
		if err != nil {
			return shopCode(err)
		}
		if plan.CharRev != a.charRev || plan.BagRev != a.bagRev || plan.Before != a.invested || plan.Level != a.level {
			return contract.CodeRevision
		}
		p := projectAxes(a, plan)
		a.quoteGuard, a.quoteAxes = nil, &p
		a.quoteReq, a.quoteItemRev, a.quoteWallet = 0, 0, a.walletRev
		a.quote++
		a.quoteRev, a.quoteKind, a.quoteObj = 1, reassignKind, nxstore.ReassignDew
		a.quoteQty, a.quoteTotal = 1, 0
		a.quoteUntil = time.Now().UnixMilli() + quoteWindow
		n.write(wire.MsgQuote, quoteBody(a, n.s.rules))
		return 0
	}
	p := a.quoteAxes
	if p.plan.Target != target {
		return contract.CodeDiffOp
	}
	if p.plan.CharRev != a.charRev || p.plan.BagRev != a.bagRev || p.plan.Before != a.invested || p.plan.Level != a.level || *p != projectAxes(a, p.plan) {
		return contract.CodeRevision
	}
	hp := min(a.hp, p.hp)
	bag, err := n.s.dir.CommitReassignment(n.aid, a.cid, n.conn, p.plan, hp, a.quoteUntil)
	if err != nil {
		return shopCode(err)
	}
	a.invested = target
	a.bagRev = bag
	a.charRev++
	a.hp, a.mp = hp, min(a.mp, p.mp)
	updateLimits(a)
	a.settledQuote, a.quoteUntil, a.quoteAxes = a.quote, 0, nil
	n.noteLocked()
	n.writeSnapshot()
	n.writeAxes()
	return 0
}
