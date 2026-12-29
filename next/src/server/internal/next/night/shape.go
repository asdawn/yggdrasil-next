package night

// 范围形状纯函数（C03 §1「形状/人数」与 §5 几何口径）：圆按中心距离平方，
// 线按非负前向投影再垂距平方，排序距离升序、同距 EID 升序，先截人数再判命中。
// 全整数运算，不用浮点；同一输入重复得到同一结果。1 格=1000。

const (
	KindArc    = 3 // 朝向目标的前半圆
	KindPoint  = 0 // 点/1 单体
	KindCircle = 1 // 圆r/n：R1 半径，以本人为心
	KindLine   = 2 // 线l,w/n：R1 长、R2 半宽，沿 dir 前向闭矩形
)

// Shape 是一招的范围形状。Kind=KindPoint 时其余字段无意义。
type Shape struct {
	Kind int
	R1   int
	R2   int
	Cap  int
}

func (s Skill) Shape() Shape { return Shape{Kind: s.Kind, R1: s.R1, R2: s.R2, Cap: s.Cap} }

// Cand 是一个候选目标。X/Y 与范围中心同坐标系（千分之一格）。
type Cand struct {
	Eid      uint32
	Selected bool
	X        int
	Y        int
}

// 八向单位向量，0 起北顺时针：N NE E SE S SW W NW（北 +y 东 +x，C03 §5）。
var dirVec = [8][2]int{{0, 1}, {1, 1}, {1, 0}, {1, -1}, {0, -1}, {-1, -1}, {-1, 0}, {-1, 1}}

// DirTo 把位移映到八向序号；同点回退 0（北）。
func DirTo(ax, ay, x, y int) int {
	dx, dy := x-ax, y-ay
	if dx == 0 && dy == 0 {
		return 0
	}
	axx, ayy := dx, dy
	if axx < 0 {
		axx = -axx
	}
	if ayy < 0 {
		ayy = -ayy
	}
	switch {
	case axx > ayy*2:
		if dx > 0 {
			return 2
		}
		return 6
	case ayy > axx*2:
		if dy > 0 {
			return 0
		}
		return 4
	case dx > 0:
		if dy > 0 {
			return 1
		}
		return 3
	default:
		if dy > 0 {
			return 7
		}
		return 5
	}
}

// Pick 从候选里选形状命中集：过滤→距离升序（同距 EID 升序）→截 Cap。
// Cap<1 的形状招按 1 人处理；KindPoint 不走这里（单体由调用方取最近）。
func (sh Shape) Pick(ax, ay, dir int, cands []Cand) []Cand {
	if dir < 0 || dir > 7 {
		dir = 0
	}
	return sh.PickAlong(ax, ay, dirVec[dir][0], dirVec[dir][1], cands)
}

// PickAlong accepts an unnormalised direction in grid cells. Project
// milliscale candidates onto the actual ray without rounding the angle.
// A zero-length direction retains the north-facing default.
func (sh Shape) PickAlong(ax, ay, ux, uy int, cands []Cand) []Cand {
	if ux == 0 && uy == 0 {
		uy = 1
	}
	limit := min(len(cands), max(1, sh.Cap))
	vx, vy := int64(ux), int64(uy)
	den := vx*vx + vy*vy
	// Select only among units still inside the area at this impact. A
	// piercing ray cannot skip an intervening unit to reach its endpoint.
	before := func(a, b Cand) bool {
		if sh.Kind != KindLine && a.Selected != b.Selected {
			return a.Selected
		}
		adx, ady := int64(a.X-ax), int64(a.Y-ay)
		bdx, bdy := int64(b.X-ax), int64(b.Y-ay)
		if sh.Kind == KindLine {
			if pa, pb := adx*vx+ady*vy, bdx*vx+bdy*vy; pa != pb {
				return pa < pb
			}
		}
		// With equal projections sorting by squared radius is equivalent
		// to sorting by squared perpendicular distance.
		da, db := adx*adx+ady*ady, bdx*bdx+bdy*bdy
		return da < db || da == db && a.Eid < b.Eid
	}
	var out []Cand
	for _, c := range cands {
		dx, dy := c.X-ax, c.Y-ay
		switch sh.Kind {
		case KindCircle, KindArc:
			r2 := int64(dx)*int64(dx) + int64(dy)*int64(dy)
			if r2 > int64(sh.R1)*int64(sh.R1) || sh.Kind == KindArc && dx*ux+dy*uy < 0 {
				continue
			}
		case KindLine:
			proj := int64(dx)*vx + int64(dy)*vy
			if proj < 0 || proj*proj > int64(sh.R1)*int64(sh.R1)*den {
				continue
			}
			cross := int64(dx)*vy - int64(dy)*vx
			if cross*cross > int64(sh.R2)*int64(sh.R2)*den {
				continue
			}
		default:
			continue
		}
		// Keep the best hits in order, so later candidates compete
		// with the last entry without growing a discarded tail.
		if out == nil {
			out = make([]Cand, 0, limit)
		}
		i := len(out)
		if i == limit {
			if !before(c, out[i-1]) {
				continue
			}
			i--
		} else {
			out = append(out, Cand{})
		}
		for i > 0 && before(c, out[i-1]) {
			out[i] = out[i-1]
			i--
		}
		out[i] = c
	}
	return out
}
