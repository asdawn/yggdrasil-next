package night

import "testing"

func TestHardObstacleStopsPatrol(t *testing.T) {
	m := MobActor{Kind: 'M', HomeX: 42, HomeY: 32, X: 42, Y: 32, Acc: 1000}
	m.stepAt(0, 0, 0, func(x, y int) bool { return x == 41 && y == 32 })
	if m.X != 42 || m.ObstacleHits != 1 {
		t.Fatal("expected a blocked step")
	}
	m.Acc = 1000
	m.stepAt(1, 0, 0, nil)
	if m.X != 41 || m.ObstacleHits != 1 {
		t.Fatal("expected a clean step")
	}
}
