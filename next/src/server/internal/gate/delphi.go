package gate

import "reliquia/server/internal/next/night"

// The old floor data is a bestiary. No private run, switches or timer.
func (s *NxServer) populateDelphi() {
	packs := [][2]int{{20, 27}, {21, 43}, {32, 17}, {35, 47}, {45, 22}, {49, 46}, {58, 18}, {61, 44}, {73, 17}, {75, 43}}
	used := map[[2]int]bool{}
	for i, p := range packs {
		f := atlas.Floors[i]
		for j := 0; j < 3; j++ {
			name := f.Anchors[j%len(f.Anchors)].Enemy
			if i == 9 && j > 0 {
				name = "岩灵"
			}
			kind := byte('M')
			switch name {
			case "投手", "镜术士", "廊弓", "风弓":
				kind = 'R'
			case "风犬", "鹰", "火蝠":
				kind = 'W'
			case "双卫", "塔心魔像", "炉卫":
				kind = 'B'
			}
			elite := j == 0 && (i == 2 || i == 5 || i == 8 || i == 9)
			cx, cy := p[0]+j*2-2, p[1]+j%2*2
		search:
			for radius := 0; radius <= 12; radius++ {
				for y := cy - radius; y <= cy+radius; y++ {
					for x := cx - radius; x <= cx+radius; x++ {
						pos := [2]int{x, y}
						if used[pos] || campAt("tower", x, y) || !s.walkable("tower", x, y) {
							continue
						}
						used[pos] = true
						s.mobs = append(s.mobs, night.Resident("tower.ruins", name, kind, f.Level, i*3+j, elite, x, y))
						break search
					}
				}
			}
		}
	}
}
