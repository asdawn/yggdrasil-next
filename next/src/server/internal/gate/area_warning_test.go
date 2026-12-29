package gate

import (
	"fmt"
	"strings"
	"testing"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/nxstore"
)

func TestCrowdedAreaWarnings(t *testing.T) {
	pack := atlasPack(t)
	for _, test := range []struct {
		name       string
		tactic, dx int
	}{
		{"web", night.Web, 4},
		{"guard", night.Pillar, 2},
		{"stones", night.Stones, 4},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := &NxServer{pack: pack, mazes: map[int64]*mazeEvent{}}
			s.primeMobs()
			var idx int
			for idx < len(s.mobs) && s.mobs[idx].Tactic != test.tactic {
				idx++
			}
			if idx >= len(s.mobs) {
				t.Fatal("missing field actor")
			}
			src := s.mobs[idx]
			key := parentOf(src.Zone)
			x, y := src.X+test.dx, src.Y
			blocked := func(i, j int) bool { return !s.walkable(key, i, j) || zoneAt(key, i, j) != src.Zone }
			// Only use walkable, accessible dig sites. Several players can
			// trigger independent events in the same clearing.
			var sites []nxstore.DigSite
			for i := x - 1; i <= x+1; i++ {
				for j := y - 1; j <= y+1; j++ {
					clear := true
					for dx := -1; dx <= 1; dx++ {
						for dy := -1; dy <= 1; dy++ {
							clear = clear && !blocked(i+dx, j+dy)
						}
					}
					if _, ok := route(s.terrain(key), x/dataspec.FieldWidth*dataspec.FieldWidth+8, 32, i, j, key); clear && ok {
						sites = append(sites, nxstore.DigSite{Map: key, X: i, Y: j})
					}
				}
			}
			if len(sites) == 0 || blocked(x, y) {
				t.Fatal("no nearby dig sites", src.Zone, x, y)
			}
			for i := 0; i < mobPageLimit+2; i++ {
				s.installEvent(nxstore.MazeEvent{ID: int64(i + 1), Site: sites[i%len(sites)]})
			}
			m := &s.mobs[idx]
			check := func(label string, px, py int, want bool) {
				t.Helper()
				s.freezeMobsLocked()
				v := s.views[m.Zone]
				if v.fits() {
					t.Fatal("expected an oversubscribed view")
				}
				page := v.nearby(px, py)
				if _, err := page.project(1, m.Zone, true, true); err != nil {
					t.Fatal(err)
				}
				prefix := fmt.Sprintf("%d,", idx+1)
				found := false
				for _, row := range page.rows {
					found = found || strings.HasPrefix(row, prefix)
				}
				if found != want {
					t.Errorf("%s %s at %d,%d visible %t, want %t", m.Name, label, px, py, found, want)
				}
			}
			check("idle", x, y, false)
			m.Tick(0, x, y, 0, false, blocked)
			if m.Wind == 0 {
				t.Fatal("no windup", m.Name)
			}
			check("windup", x, y, true)
			tick := 1
			for ; m.Wind > 0; tick++ {
				m.Tick(tick, x, y, 0, false, blocked)
			}
			px, py, last := x, y, 1
			var affected func(int, int) bool
			switch m.Tactic {
			case night.Web:
				px, py = x+1, y+1
				affected = m.Webbed
				check("outside", x+2, y, false)
			case night.Pillar:
				px, py = m.HomeX+3, m.HomeY
				affected = func(x, y int) bool { return m.PillarWave(x, y, 0) > 0 }
			case night.Stones:
				px, last = x+1, 20
				affected = func(x, y int) bool { return m.Rockfall(x, y, 0) > 0 }
				check("safe diagonal", x+1, y+1, false)
			}
			check("after", px, py, true)
			for ; m.After > last; tick++ {
				m.Tick(tick, x, y, 0, false, blocked)
			}
			check("final tick", px, py, true)
			if !affected(px, py) {
				t.Fatal("expected an active effect on the final tick", m.After)
			}
			// Compare all inner, outer and diagonal edges against the live
			// effect rules. In these fixtures only the source is winding.
			locks := s.views[m.Zone].locks
			if len(locks) != 1 {
				t.Fatal("expected one active effect", locks)
			}
			for i := src.X - 5; i <= src.X+8; i++ {
				for j := src.Y - 5; j <= src.Y+5; j++ {
					if affected(i, j) != locks[0].covers(i, j) {
						t.Fatal("area mismatch", i, j)
					}
				}
			}
			m.Tick(tick, x, y, 0, false, blocked)
			s.freezeMobsLocked()
			// A spider may walk close enough to stay visible by distance
			// alone. Its expired snare must no longer reserve a page slot.
			if locks := s.views[m.Zone].locks; len(locks) != 0 || affected(px, py) {
				t.Fatal("expired area still has priority", locks)
			}
		})
	}
}
