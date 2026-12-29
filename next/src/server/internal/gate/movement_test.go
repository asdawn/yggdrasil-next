package gate

import (
	"math"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/next/progress"
)

func TestFieldStraightAndCorners(t *testing.T) {
	g := &dataspec.TerrainGrid{W: 24, H: 24, Blocked: make([]bool, 24*24)}
	for _, d := range [][2]int{{8, 3}, {-8, -3}, {3, -8}, {-3, 8}, {1, 1}, {7, -7}, {0, 8}, {5, 0}} {
		x, y := d[0], d[1]
		path, ok := route(g, 10, 10, 10+x, 10+y, "royalia")
		n := cheb(0, 0, x, y)
		if !ok || len(path) != n || path[n-1].offset != 0 {
			t.Fatal("bad destination", d, path)
		}
		for i, s := range path {
			fx := float64(s.x-10) + float64(int8(s.offset))/128
			fy := float64(s.y-10) + float64(int8(s.offset>>8))/128
			if math.Abs(fx-float64(x*(i+1))/float64(n)) > 0.004 || math.Abs(fy-float64(y*(i+1))/float64(n)) > 0.004 {
				t.Fatal("stair step", d, i, s)
			}
			if math.Abs(float64(s.cost*n)-math.Hypot(float64(x), float64(y))*cellMilli) > float64(n)*0.51 {
				t.Fatal("speed", d, s)
			}
		}
	}
	g.Blocked[10*24+11] = true
	if _, ok := straight(g, "royalia", 10, 10, 11, 11, nil); ok {
		t.Fatal("cut past a fixture")
	}
	g.Blocked[11*24+10] = true
	g.Blocked[9*24+10] = true
	g.Blocked[10*24+9] = true
	if _, ok := route(g, 10, 10, 11, 11, "royalia"); ok {
		t.Fatal("escaped a closed corner")
	}
}

func TestLevelRefill(t *testing.T) {
	for _, job := range []int{1, 2, 3, contract.HeroJob} {
		a := actor{job: job, sex: 1, level: 1, hp: 3, mp: 2}
		if a.setTraining(progress.Training{Level: 1}) || a.hp != 3 || a.mp != 2 {
			t.Fatal("healed without level")
		}
		if !a.setTraining(progress.Training{Level: 3}) || a.hp != a.maxHP || a.mp != a.maxMP || a.hp <= 3 || a.mp <= 2 {
			t.Fatalf("job %d: %d/%d, %d/%d", job, a.hp, a.maxHP, a.mp, a.maxMP)
		}
	}
}
