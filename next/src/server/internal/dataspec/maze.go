package dataspec

import (
	"fmt"
	"strings"

	"github.com/BurntSushi/toml"
)

const (
	MazeWidth  = 64
	MazeHeight = 48
)

type Maze struct {
	Theme, Name, Boss string
	Mobs, Layout      []string
	Grid              *TerrainGrid `toml:"-"`
	Mask              string       `toml:"-"`
}

func (p *NextPack) decodeMazes(path string) error {
	var data struct {
		Maze   []Maze
		Temple Maze
	}
	if _, err := toml.Decode(string(p.FileBytes[path]), &data); err != nil {
		return err
	}
	if len(data.Maze) != 10 {
		return fmt.Errorf("%s: 迷宫必须有十种预制布局", path)
	}
	seen := map[string]bool{}
	all := append(data.Maze, data.Temple)
	for i := range all {
		m := &all[i]
		groups := 3
		if i == len(data.Maze) {
			groups = 0
		}
		if len(m.Layout) != 12 || len(m.Mobs) != groups || m.Theme == "" || m.Name == "" || m.Boss == "" {
			return fmt.Errorf("%s: 迷宫 %d 配置不完整", path, i)
		}
		for _, mob := range m.Mobs {
			if len(mob) < 2 || !strings.ContainsRune("MSWRB", rune(mob[len(mob)-1])) {
				return fmt.Errorf("%s: 怪物 %q 类型无效", m.Name, mob)
			}
		}
		m.Grid = &TerrainGrid{W: MazeWidth, H: MazeHeight, Blocked: make([]bool, MazeWidth*MazeHeight)}
		for y, row := range m.Layout {
			if len(row) != 16 || strings.Trim(row, "#.SB123") != "" || groups == 0 && strings.ContainsAny(row, "123") {
				return fmt.Errorf("%s: 迷宫行 %d 无效", m.Name, y)
			}
			for x, tile := range row {
				wall := tile == '#'
				if !wall && (x == 0 || y == 0 || x == 15 || y == 11) {
					return fmt.Errorf("%s: 边界未封闭", m.Name)
				}
				for dy := 0; dy < 4; dy++ {
					for dx := 0; dx < 4; dx++ {
						m.Grid.Blocked[(4*y+dy)*MazeWidth+4*x+dx] = wall
					}
				}
				if wall {
					m.Mask += "#"
				} else {
					m.Mask += "."
				}
			}
		}
		raw := strings.Join(m.Layout, "")
		if raw[17] != 'S' || raw[174] != 'B' || strings.Count(raw, "S") != 1 || strings.Count(raw, "B") != 1 || seen[m.Mask] {
			return fmt.Errorf("%s: 迷宫入口、首领位置或布局重复", m.Name)
		}
		seen[m.Mask] = true
		// Reject disconnected pockets, including spawn points behind sealed walls.
		queue := []int{17}
		visited := map[int]bool{17: true}
		for i := 0; i < len(queue); i++ {
			for _, d := range []int{-16, 16, -1, 1} {
				pos := queue[i] + d
				if !visited[pos] && m.Mask[pos] != '#' {
					visited[pos] = true
					queue = append(queue, pos)
				}
			}
		}
		if len(queue) != strings.Count(m.Mask, ".") {
			return fmt.Errorf("%s: 迷宫有不可达区域", m.Name)
		}
	}
	p.Mazes = all[:len(data.Maze)]
	p.Temple = all[len(data.Maze)]
	return nil
}
