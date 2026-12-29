package night

import "testing"

func TestPackPincerAndRetreat(t *testing.T) {
	var wolf MobActor
	for _, m := range Populate() {
		if m.Name == "野狼" {
			wolf = m
			break
		}
	}
	x, y := wolf.X+1, wolf.Y
	wolf.Tick(1, x, y, 0, false, nil)
	wing := wolf
	wing.Wind, wing.Slot, wing.Y = 0, 1, y+1
	wing.Acc = 999
	pack := []MobActor{wolf}
	wing.PlanFlank(x, y, pack, func(int, int) bool { return true })
	if wing.After != 0 {
		t.Fatal("blocked flank")
	}
	wing.PlanFlank(x, y, pack, nil)
	if wing.After != 2 || wing.AimX != x+1 {
		t.Fatal("no coordination", wing)
	}
	for i := 2; i <= 16; i++ {
		wing.PlanFlank(x, y, pack, nil)
		wing.Tick(i, x, y, 0, false, nil)
	}
	if !wolf.Flanked(x, y, []MobActor{wing}) || wing.Wind <= 0 {
		t.Fatal("no pincer", wing)
	}
	wolf.HP = wolf.Max / 3
	wolf.Wind = 1
	wolf.Tick(20, x, y+1, 0, false, nil)
	if wolf.After != 30 || wolf.AimX != wolf.HomeX || wolf.AimY != wolf.HomeY {
		t.Fatal("wounded wolf must disengage", wolf)
	}
	wolf.Wind, wolf.After, wolf.Elite = 1, 0, true
	wolf.Tick(21, x+3, y+3, 0, false, nil)
	if wolf.Incoming(x, y, 5) != 10 || wolf.Pause != 24 {
		t.Fatal("alpha recovery")
	}
}

func TestGuardPulseAndKiting(t *testing.T) {
	var pillar, stone MobActor
	for _, m := range Populate() {
		if m.Tactic == Pillar {
			pillar = m
		}
		if m.Tactic == Stones {
			stone = m
		}
	}
	x, y := pillar.HomeX, pillar.HomeY
	pillar.Tick(1, x+2, y, 0, false, nil)
	for i := 2; i <= 33; i++ {
		pillar.Tick(i, x+2, y, 0, false, nil)
	}
	if pillar.After != 25 {
		t.Fatal("missing pulse", pillar)
	}
	for i := 34; i <= 57; i++ {
		pillar.Tick(i, x+2, y, 0, false, nil)
		for r := 0; r <= 4; r++ {
			hit := pillar.PillarWave(x+r, y+r, 0) > 0
			if hit != (i == 57 && (r == 2 || r == 3)) {
				t.Fatal("ring", i, r)
			}
		}
	}
	pillar.HP = 0
	if pillar.PillarWave(x+2, y, 0) != 0 {
		t.Fatal("dead guard")
	}
	pillar.HP, pillar.X, pillar.Wind, pillar.After = 10, x+4, 1, 0
	pillar.Tick(100, x+5, y, 0, false, nil)
	if pillar.After != 0 {
		t.Fatal("no pulse away from pillar")
	}
	stone.After, stone.Next, stone.Acc = 40, 50, 999
	x, y = stone.X, stone.Y
	stone.Tick(1, x+1, y, 0, false, nil)
	if stone.X != x-1 || stone.Y != y {
		t.Fatal("thrower stood still", stone)
	}
}
