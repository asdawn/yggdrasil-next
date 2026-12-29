package gate

import (
	"testing"

	"reliquia/server/internal/next/night"
)

func TestRangedDiagonalEngagement(t *testing.T) {
	s := &NxServer{pack: atlasPack(t)}
	s.primeMobs()
	var tower, hunters, bosses, failed int
	check := func(src night.MobActor, blocked func(int, int) bool) int {
		t.Helper()
		count := 0
		for _, sx := range []int{-1, 1} {
			for _, sy := range []int{-1, 1} {
				m := src
				x, y := m.X+5*sx, m.Y+5*sy
				open := func(x, y int) bool { return !blocked(x, y) }
				if !open(x, y) || !open(m.X+sx, m.Y) || !clearRay(m.X, m.Y, x, y, open) || !clearRay(m.X+sx, m.Y, x, y, open) {
					continue
				}
				// At (5,5) the player is visible but just outside seven
				// cells. At (4,5) the same shot is already in range.
				near := m
				near.Tick(0, x-sx, y, 0, false, blocked)
				if near.Wind == 0 {
					continue
				}
				hold := src
				hold.Next = 100
				for tick := 0; tick < 25; tick++ {
					hold.Tick(tick, x-sx, y, 0, false, blocked)
				}
				if hold.X != src.X || hold.Y != src.Y || hold.Wind != 0 {
					t.Fatal("in-range archer did not hold during cooldown", src.Zone, src.Name)
				}
				count++
				for tick := 0; tick < 200 && m.Wind == 0; tick++ {
					m.Tick(tick, x, y, 0, false, blocked)
				}
				if m.Wind == 0 || m.X != src.X+sx || m.Y != src.Y || m.AimX != x || m.AimY != y {
					if failed == 0 {
						t.Errorf("%s %s at %d,%d cannot engage diagonal player %d,%d: stopped at %d,%d wind %d", m.Zone, m.Name, src.X, src.Y, x, y, m.X, m.Y, m.Wind)
					}
					failed++
				}
			}
		}
		return count
	}
	r := towerRun{number: 7, ready: true}
	r.wave()
	for _, m := range r.mobs {
		if m.Name == "风弓" {
			tower += check(m, r.floor().grid.BlockedAt)
		}
	}
	for _, m := range s.mobs {
		if m.Kind != 'R' || m.Tactic != 0 && !m.WorldBoss {
			continue
		}
		key := parentOf(m.Zone)
		n := check(m, func(x, y int) bool { return zoneAt(key, x, y) != m.Zone || !s.walkable(key, x, y) || campAt(key, x, y) })
		if m.WorldBoss {
			bosses += n
		} else {
			hunters += n
		}
	}
	if tower == 0 || hunters == 0 || bosses == 0 {
		t.Fatal("insufficient maps", tower, hunters, bosses)
	}
	t.Log("clear diagonal sightlines", tower, hunters, bosses, "failed", failed)
}
