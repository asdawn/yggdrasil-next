package night

import "strings"

var fieldSlots = map[string]map[int]string{}
var openZone = map[string]bool{"royalia.center": true, "sylvan.center": true, "arcana.center": true, "tower.camp": true, "tower.ruins": true}

func init() {
	for _, row := range zoneRows() {
		key, _, _ := strings.Cut(row.key, ".")
		if fieldSlots[key] == nil {
			fieldSlots[key] = map[int]string{}
		}
		fieldSlots[key][row.slot] = row.key
		openZone[row.key] = true
	}
}

func FieldZone(key string, slot int) string { return fieldSlots[key][slot] }
func Enter(zone string) (ok, clear bool)    { return openZone[zone], false }
func Listed(key string) bool                { return openZone[key] || fieldSlots[key] != nil }

// ReturnTown 未登记拒绝。脱战已登记免费，战斗中要另付。
func ReturnTown(registered, fighting, paid bool) string {
	if !registered {
		return "未登记"
	}
	if fighting && !paid {
		return "仍在战斗"
	}
	return ""
}

// Blocked 表示两点之间的直线踩到墙。
func Blocked(wall map[[2]int]bool, from, to [2]int) bool {
	x0, y0 := from[0], from[1]
	x1, y1 := to[0], to[1]
	dx, dy := x1-x0, y1-y0
	steps := abs(dx)
	if abs(dy) > steps {
		steps = abs(dy)
	}
	if steps == 0 {
		return wall[from]
	}
	for i := 0; i <= steps; i++ {
		x := x0 + dx*i/steps
		y := y0 + dy*i/steps
		if wall[[2]int{x, y}] {
			return true
		}
	}
	return false
}

// Spawn 是安全出生格。怪不站在这格上。
func Spawn(zone string) (x, y int, ok bool) {
	return 1, 1, openZone[zone]
}

// Step 在农田向东走到 (3,1) 会被墙挡住。其他开放区按步数走。
func Step(zone string, x, y, dx, dy int) (int, int, bool) {
	if !openZone[zone] {
		return x, y, false
	}
	nx, ny := x+dx, y+dy
	if zone == "grassland.farm" && nx == 3 && ny == 1 {
		return x, y, false
	}
	return nx, ny, true
}

// MobAt 表示该格有怪。出生格始终没有。
func MobAt(zone string, x, y int) bool {
	sx, sy, ok := Spawn(zone)
	if !ok || (x == sx && y == sy) {
		return false
	}
	switch zone {
	case "grassland.farm":
		return x == 6 && y == 1
	case "grassland.ravine":
		return x == 5 && y == 1
	case "grassland.quarry":
		return x == 4 && y == 3
	default:
		return false
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
