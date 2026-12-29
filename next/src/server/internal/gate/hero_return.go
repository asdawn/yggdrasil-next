package gate

import (
	"slices"

	"reliquia/server/internal/next/night"
	"reliquia/server/internal/wire"
)

const (
	heroReturnSkill = 9005
	starPinTicks    = 100
	returnReach     = 8000
)

// The pin belongs to a single connected life. A fresh 9002 landing
// replaces it and changes the movement origin even at the same cell.
type starPin struct {
	x, y, until int
	origin      uint32
}

// Return is confined to public hunting areas. No pin survives a
// recall, expedition, floor change or re-entry.
func (a *actor) canPin() bool {
	return a.heroField() && a.knows(heroReturnSkill)
}

func (a *actor) activePin(now int) bool {
	p := a.pin
	return p.until > now && p.origin == a.moveOrigin() && a.canPin() && zoneAt(a.mapKey, p.x, p.y) == a.zoneKey
}

func (a *actor) putPin(b *wire.Builder, now int) {
	if a.activePin(now) {
		b.U16(47, uint16(a.pin.x*4+2))
		b.U16(48, uint16(a.pin.y*4+2))
		b.U16(49, uint16(a.pin.until-now))
	}
}

func (a *actor) returningToPin() bool {
	return a.castStep && a.castSkill == heroReturnSkill
}

type returnCell struct{ x, y int }
type returnCrowd map[returnCell]bool

// Sample occupied cells outside the field lock. False means at least
// one stranger is there. Empty cells always take priority over allies.
func (s *NxServer) returnOccupants(a *actor) returnCrowd {
	peers := s.dir.SeenOnMap(a.cid, a.mapKey)
	if len(peers) == 0 {
		return nil
	}
	mates := s.parties.mates(a.cid)
	occupied := make(returnCrowd)
	for _, peer := range peers {
		cell := returnCell{peer.X, peer.Y}
		if peer.HP <= 0 || peer.Layer != 0 || cellDistanceSquared(a.pin.x, a.pin.y, cell.x, cell.y) > 4 {
			continue
		}
		if ally, known := occupied[cell]; !known || ally {
			occupied[cell] = slices.Contains(mates, peer.CID)
		}
	}
	return occupied
}

// A maze entrance can appear after the initial step. Check the current
// entrance set under fieldMu at both windup and release.
func (s *NxServer) pinSiteOpen(a *actor, x, y int) bool {
	for _, e := range s.mazes {
		if e.Plan != "" && e.Site.Map == a.mapKey && e.Site.X == x && e.Site.Y == y {
			return false
		}
	}
	return true
}

// Sorted by squared distance to the pin, then row and column.
var returnOffsets = [...]returnCell{
	{0, 0}, {0, -1}, {-1, 0}, {1, 0}, {0, 1},
	{-1, -1}, {1, -1}, {-1, 1}, {1, 1},
	{0, -2}, {-2, 0}, {2, 0}, {0, 2},
}

func (s *NxServer) planHeroReturn(a *actor, p actionPoint, commit int) (spellAim, bool) {
	pin := a.pin
	if !a.activePin(commit) || p.origin != pin.origin || int(p.xq) != pin.x*4+2 || int(p.yq) != pin.y*4+2 || a.x == pin.x && a.y == pin.y {
		return spellAim{}, false
	}
	occupied := s.returnOccupants(a)
	s.fieldMu.Lock()
	defer s.fieldMu.Unlock()
	var partner spellAim
	found := false
	for _, d := range returnOffsets {
		x, y := pin.x+d.x, pin.y+d.y
		ally, taken := occupied[returnCell{x, y}]
		if taken && (!ally || found) {
			continue
		}
		if !s.stepOpenLocked(a, x, y, returnReach) || !s.pinSiteOpen(a, x, y) {
			continue
		}
		aim := spellAim{night.DirTo(a.x, a.y, x, y), x, y}
		if !taken {
			return aim, true
		}
		partner, found = aim, true
	}
	return partner, found
}

func (s *NxServer) pinStillValid(a *actor) bool {
	if !a.activePin(a.castE) || cellDistanceSquared(a.pin.x, a.pin.y, a.castAim.x, a.castAim.y) > 4 {
		return false
	}
	ally, taken := s.returnOccupants(a)[returnCell{a.castAim.x, a.castAim.y}]
	return !taken || ally
}
