package road

// Sub-tick contacts are ordered at 1/65536 of a dash segment, ties by
// stable ID. The bounded arena (< 1280 x 720) keeps squared values in int64.
const unit = 65536

func d2(a, b Point) int               { x, y := a.X-b.X, a.Y-b.Y; return x*x + y*y }
func lerp(a, b Point, t, n int) Point { return Point{a.X + (b.X-a.X)*t/n, a.Y + (b.Y-a.Y)*t/n} }
func LockRay(a, b Point) Point {
	dx, dy := b.X-a.X, b.Y-a.Y
	if dx == 0 && dy == 0 {
		dx = 1
	}
	scale := unit * 1280
	if dx > 0 {
		scale = min(scale, (1200-a.X)*unit/dx)
	}
	if dx < 0 {
		scale = min(scale, (a.X-80)*unit/-dx)
	}
	if dy > 0 {
		scale = min(scale, (530-a.Y)*unit/dy)
	}
	if dy < 0 {
		scale = min(scale, (a.Y-140)*unit/-dy)
	}
	return Point{a.X + dx*scale/unit, a.Y + dy*scale/unit}
}

// SweepDisc tests the entire movement, including tangency. Project the
// centre, then binary search the first point on the approaching half.
func SweepDisc(a, b, c Point, r int) (int, bool) {
	dx, dy := int64(b.X-a.X), int64(b.Y-a.Y)
	x, y := int64(c.X-a.X), int64(c.Y-a.Y)
	len2 := dx*dx + dy*dy
	if x*x+y*y <= int64(r*r) {
		return 0, true
	}
	dot := x*dx + y*dy
	if len2 == 0 || dot <= 0 {
		return 0, false
	}
	if dot >= len2 {
		if d2(b, c) > r*r {
			return 0, false
		}
	} else if cross := dx*y - dy*x; cross*cross > int64(r*r)*len2 {
		return 0, false
	}
	hi := min(int64(unit), (dot*unit+len2-1)/len2)
	lo := int64(0)
	for hi-lo > 1 {
		m := (lo + hi) / 2
		u, v := x*unit-dx*m, y*unit-dy*m
		if u*u+v*v <= int64(r*r)*unit*unit {
			hi = m
		} else {
			lo = m
		}
	}
	return int(hi), true
}

type Contact struct{ Time, ID int }

func ContactOrder(a, b Contact) bool { return a.Time < b.Time || a.Time == b.Time && a.ID < b.ID }
func FirstContact(a, b Point, r int, objects []Obstacle) (Contact, bool) {
	first := Contact{Time: unit + 1}
	for _, o := range objects {
		if o.HP <= 0 {
			continue
		}
		t, hit := SweepDisc(a, b, o.At, r+o.Radius)
		if c := (Contact{t, o.ID}); hit && ContactOrder(c, first) {
			first = c
		}
	}
	return first, first.Time <= unit
}
