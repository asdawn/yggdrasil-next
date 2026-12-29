package night

import "testing"

func TestFieldCounters(t *testing.T) {
	all := Populate()
	specimen := func(kind int) MobActor {
		for _, m := range all {
			if m.Tactic == kind {
				return m
			}
		}
		t.Fatal("not spawned", kind)
		return MobActor{}
	}
	// Each trial starts the actual telegraph and resolves it after a move.
	resolve := func(m *MobActor, distance, offset int) int {
		x, y := m.X+distance, m.Y
		m.Tick(1, x, y, 0, false, nil)
		if m.Wind == 0 {
			t.Fatal("no warning", m)
		}
		dmg := 0
		for tick := 2; m.Wind > 0; tick++ {
			dmg += m.Tick(tick, x, y+offset, 0, false, nil)
		}
		return dmg
	}
	wolf := specimen(Flank)
	ally := wolf
	ally.X += 2
	if !wolf.Flanked(wolf.X+1, wolf.Y, []MobActor{ally}) || wolf.Flanked(wolf.X-1, wolf.Y, []MobActor{ally}) || resolve(&wolf, 1, 1) != 0 {
		t.Fatal("flank or sidestep")
	}
	stones := specimen(Stones)
	resolve(&stones, 4, 0)
	if stones.Rockfall(stones.X+4, stones.Y, 0) == 0 || stones.Rockfall(stones.X+5, stones.Y+1, 0) != 0 {
		t.Fatal("cross")
	}
	stones.After = 20
	if stones.Rockfall(stones.X+4, stones.Y, 0) == 0 {
		t.Fatal("second stone")
	}
	rat := specimen(Forage)
	rat.HP = 10
	if resolve(&rat, 1, 0) == 0 || rat.Incoming(0, 0, 5) != 10 {
		t.Fatal("stolen grain")
	}
	rat.Tick(30, rat.X, rat.Y, 0, false, nil)
	if rat.HP <= 10 || rat.After != 0 {
		t.Fatal("nest")
	}
	lizard := specimen(Scales)
	lizard.FaceX = 1
	if lizard.Incoming(lizard.X-2, lizard.Y, 8) != 2 || lizard.Incoming(lizard.X+2, lizard.Y, 8) != 8 {
		t.Fatal("scales")
	}
	if resolve(&lizard, 1, 3) != 0 || lizard.Incoming(0, 0, 8) != 16 {
		t.Fatal("missed bite")
	}
	bat := specimen(Dive)
	if resolve(&bat, 4, 1) != 0 || bat.X != bat.BornX+4 || bat.Incoming(0, 0, 4) != 8 {
		t.Fatal("dive", bat)
	}
	web := specimen(Web)
	if resolve(&web, 3, 2) != 0 || !web.Webbed(web.X+3, web.Y) || web.Webbed(web.X+3, web.Y+2) {
		t.Fatal("web")
	}
	silk, close := specimen(Silk), specimen(Silk)
	if resolve(&silk, 4, 0) == 0 || resolve(&close, 1, 0) != 0 {
		t.Fatal("slack silk")
	}
	guard := specimen(Pillar)
	if guard.Incoming(0, 0, 8) != 2 || resolve(&guard, 2, 3) != 0 {
		t.Fatal("pillar")
	}
	guard.X += 4
	if guard.Incoming(0, 0, 8) != 8 {
		t.Fatal("pillar leash")
	}
}
