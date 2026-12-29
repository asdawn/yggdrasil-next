package gate

import (
	"fmt"
	"strings"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/wire"
)

// Record one home per ordinary pack at startup. Don't suggest a moving
// rescue guard, a private encounter or a monster's current chase position.
type practiceSpot struct {
	zone, name  string
	level, x, y int
}

func (s *NxServer) practiceSpot(level int) practiceSpot {
	var best practiceSpot
	gap := 201
	for _, spot := range s.practiceSpots {
		diff := max(level-spot.level, spot.level-level)
		if diff < gap || diff == gap && spot.level < best.level {
			best, gap = spot, diff
		}
	}
	return best
}

type huntAdvice struct {
	zone         string
	streak, last int
	sent         bool
	boardSent    bool
	returned     bool
}

// The combat return counter includes maze and tower deaths. Keep the
// one-time camp advice tied to the first public hunt defeat instead.
func (n *nxConn) notifyHuntReturn(now int) {
	a := n.act
	if a.huntAdvice.returned || a.maze.ID != 0 || n.offered&contract.BitFieldUI == 0 || !night.OpenHunt(a.zoneKey) {
		return
	}
	a.huntAdvice.returned = true
	var hint string
	switch {
	case a.job == 4 && a.level < 5 && (a.zoneKey == "grassland.farm" || a.zoneKey == "grassland.ravine"):
		hint = "先去农田(24,32)打乳狼。遇狼群，锁定一只打到底。"
	case a.level >= 40 && a.shortDose && now < a.pots.HPUntil:
		hint = "中生命药回800点，和小瓶共用冷却。"
	}
	if hint != "" {
		n.write(wire.MsgText, textBody(a.scene, 0, "营地", hint))
	}
}

// The proof is often ready before level 10. Wait for a regular town visit
// instead of sending the player back mid-hunt. Only a board click claims it.
func (n *nxConn) notifyHuntBoard() {
	a := n.act
	if a.huntAdvice.boardSent || a.hunt.Book2 || !a.hunt.Ready() || n.offered&contract.BitParty == 0 {
		return
	}
	if _, ok := n.s.pack.BookTemplate(a.job, 2); !ok {
		return
	}
	msg := fmt.Sprintf("去委托看板(%d,%d)领第二技能书。", boardX, boardY)
	if a.level < 10 {
		msg += "10级解锁。"
	}
	a.huntAdvice.boardSent = true
	n.write(wire.MsgText, textBody(a.scene, 0, "猎证", msg))
}

func (n *nxConn) trackHuntLevel(hit landHit) {
	const required = contract.BitFieldUI | contract.BitTraining
	a := n.act
	h := &a.huntAdvice
	if !hit.killed || h.sent || n.offered&required != required {
		return
	}
	if a.climb != nil || a.maze.ID != 0 || a.level < 1 || a.level >= 200 || hit.level < 1 || hit.level > 200 ||
		!night.OpenHunt(a.zoneKey) || len(hit.hits) > 1 || progress.FieldXP(a.level, hit.level, hit.elite) > 0 {
		h.streak = 0
		return
	}
	if h.zone != a.zoneKey {
		h.zone = a.zoneKey
		h.streak = 0
	}
	h.last = hit.level
	h.streak++
}

func (n *nxConn) notifyHuntLevel(xp int) {
	a := n.act
	if xp > 0 {
		// At Lv24 the +25% XP window shifts from quarry bats to west
		// well spiders.
		if !a.wellHint && a.level >= 24 && a.level < 30 && a.zoneKey == "grassland.quarry" {
			a.wellHint = true
			n.write(wire.MsgText, textBody(a.scene, 0, "练级", "东口(572,32)去西井，(48,15)有27级幼蛛。"))
		}
		return
	}
	h := &a.huntAdvice
	if h.streak < 3 || h.sent || h.zone != a.zoneKey {
		return
	}
	spot := n.s.practiceSpot(a.level)
	z, ok := n.s.wildZone(spot.zone)
	if !ok || progress.FieldXP(a.level, spot.level, false) == 0 {
		return
	}
	name := z.Name
	if _, short, ok := strings.Cut(name, "·"); ok {
		name = short
	}
	h.sent = true
	msg := fmt.Sprintf("单杀%d级怪无经验。%s(%d,%d)有%d级%s。", h.last, name, spot.x, spot.y, spot.level, spot.name)
	n.write(wire.MsgText, textBody(a.scene, 0, "练级", msg))
}
