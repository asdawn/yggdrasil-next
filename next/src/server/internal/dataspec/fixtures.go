package dataspec

import (
	"fmt"
	"strings"
)

// Paint once at pack load. Player routes, monster movement and travel all use BlockedAt.
func (p *NextPack) decodeFixtures(path string) error {
	for _, g := range p.Terrain {
		g.occupied = make([]bool, len(g.Blocked))
	}
	for line, raw := range strings.Split(string(p.FileBytes[path]), "\n") {
		row := strings.TrimSpace(raw)
		if row == "" || strings.HasPrefix(row, "#") {
			continue
		}
		var key, kind string
		var x, y, radius, depth int
		var size float64
		_, err := fmt.Sscan(row, &key, &kind, &x, &y, &radius, &depth, &size)
		g := p.Terrain[key]
		if err != nil || len(strings.Fields(row)) != 7 || g == nil || radius < 0 || radius > g.W ||
			depth < 1 || depth > g.H || x < radius || x >= g.W-radius || y < 0 || y > g.H-depth || size < 0 {
			return fmt.Errorf("%s line %d: invalid footprint %q", path, line+1, row)
		}
		for j := y; j < y+depth; j++ {
			for i := x - radius; i <= x+radius; i++ {
				if kind == "gate" && i == x { // Opening between the two stone piers.
					continue
				}
				g.occupied[j*g.W+i] = true
			}
		}
	}
	// The two story vendors use the fixed positions in fixtures, not their old patrols.
	for _, m := range p.Merchants {
		if m.Key != "royalia.potion" && m.Key != "royalia.smith" {
			g := p.Terrain[m.Map]
			g.occupied[m.Path[1]*g.W+m.Path[0]] = true
		}
	}
	for _, m := range p.Atlas {
		if p.Terrain[m.Key].BlockedAt(m.BirthX, m.BirthY) {
			return fmt.Errorf("%s: blocked spawn on %s", path, m.Key)
		}
	}
	return nil
}
