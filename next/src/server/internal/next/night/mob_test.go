package night

import "testing"

func TestMobDistributionAndRefresh(t *testing.T) {
	all := Populate()
	var farm, elite int
	var wolf MobActor
	for _, m := range all {
		if m.Zone == "grassland.farm" && m.Name == "乳狼" {
			farm++
			if m.Slot == 0 {
				wolf = m
			}
		}
		if m.Zone == "grassland.quarry" && m.Elite {
			elite++
			if m.Level != 25 || m.refresh() != 900 || m.sight() != 10000 {
				t.Fatalf("矿牛 %+v sight %d", m, m.sight())
			}
		}
	}
	if farm != 3 || wolf.X != 24 || wolf.Y != 32 || wolf.Level != 1 || wolf.Max != 80 {
		t.Fatalf("乳狼 n=%d %+v", farm, wolf)
	}
	if elite != 1 {
		t.Fatal("精英应只有第一槽")
	}
	wolf.Hurt(0, wolf.HP)
	if wolf.Drop != "hunt.grassland.farm" {
		t.Fatal(wolf.Drop)
	}
	wolf.Tick(239, 0, 0, 0, false, nil)
	if wolf.HP != 0 {
		t.Fatal("239 拍不应刷新")
	}
	wolf.Tick(240, 24, 32, 0, false, nil)
	if wolf.HP != 0 {
		t.Fatal("玩家贴着出生格不刷新")
	}
	wolf.Tick(240, 24, 36, 0, false, nil)
	if wolf.HP != wolf.Max || wolf.X != 24 {
		t.Fatalf("240 拍应回出生格 %+v", wolf)
	}
}

func TestFarmWolfPositions(t *testing.T) {
	check := func(mobs []MobActor, x, y, hx, hy int) {
		t.Helper()
		for _, m := range mobs {
			if m.Zone != "grassland.farm" || m.Name != "乳狼" || m.Slot != 2 {
				continue
			}
			if m.X != x || m.Y != y || m.BornX != x || m.BornY != y || m.HomeX != hx || m.HomeY != hy {
				t.Fatal("spawn", m)
			}
			m.X, m.Y = 24, 30
			m.Hurt(0, m.HP)
			m.Tick(240, 0, 0, 0, false, nil)
			if m.HP != m.Max || m.X != x || m.Y != y {
				t.Fatal("respawn", m)
			}
			return
		}
		t.Fatal("third wolf missing")
	}
	check(Populate(), 28, 36, 28, 36)
	check(PopulateField(func(key string, x, y int) bool { return key != "grassland" || x != 28 || y != 36 }), 26, 32, 24, 32)
}

func TestShoalProgression(t *testing.T) {
	// Keep the 99 and 106 alternatives and the 120 elite. A 105-109
	// character previously had only ranged water spirits within five levels.
	levels := map[int]int{}
	tiers := [4]int{}
	homes := map[[2]int]int{}
	for _, m := range Populate() {
		if m.Zone != "sands.shoal" {
			continue
		}
		levels[m.Level]++
		if !m.Elite {
			tiers[potTier(m.Level)]++
		}
		switch m.Name {
		case "鱼群":
			if m.Kind != 'S' || m.Elite || m.refresh() != 260 {
				t.Fatal("changed fish", m)
			}
			if m.Level == 110 {
				homes[[2]int{m.HomeX, m.HomeY}]++
			} else if m.Level != 115 {
				t.Fatal("unexpected school", m)
			}
		case "水灵":
			want := 106
			if m.HomeX == 167 && m.HomeY == 95 {
				want = 115
			}
			if m.Level != want || m.Kind != 'R' || m.Elite {
				t.Fatal("water spirit", m)
			}
		case "礁蟹":
			if m.Level != 99 || m.Elite {
				t.Fatal("reef crab", m)
			}
		case "巨蟹":
			if !m.Elite || m.Level != 120 {
				t.Fatal("giant crab", m)
			}
		default:
			t.Fatal("unexpected shoal mob", m)
		}
	}
	if levels[99] != 3 || levels[106] != 6 || levels[110] != 6 || levels[115] != 8 || levels[120] != 1 {
		t.Fatal(levels)
	}
	if tiers != ([4]int{0, 0, 9, 14}) {
		t.Fatal("potions", tiers)
	}
	if len(homes) != 1 || homes[[2]int{48, 50}] != 6 {
		t.Fatal(homes)
	}
}

func TestMobWindupAndPlayerSwing(t *testing.T) {
	var wolf MobActor
	for _, m := range Populate() {
		if m.Zone == "grassland.farm" && m.Slot == 0 && m.Name == "乳狼" {
			wolf = m
		}
	}
	var got int
	for now := 0; now <= 16; now++ {
		got = wolf.Tick(now, 24, 31, 0, false, nil)
	}
	if got != 24 || wolf.X != 24 {
		t.Fatalf("前摇后伤害 %d 位置 %d,%d", got, wolf.X, wolf.Y)
	}
	wolf.Tick(17, 8, 32, 0, true, nil)
	if wolf.Chasing || wolf.Wind != 0 {
		t.Fatal("安全格应清目标")
	}
	if !BasicReach(1, 1, 1) || BasicReach(1, 2, 0) || !BasicReach(3, 6, 0) || BasicReach(3, 7, 0) {
		t.Fatal("普攻距离")
	}
	var sw Swing
	if !sw.Start(100) || sw.HitAt() != 104 || sw.NextAt() != 120 || sw.Start(119) {
		t.Fatal("普攻间隔")
	}
	if nx, _, ok := Walk(2, 1, 1, 0, func(x, y int) bool { return x == 3 && y == 1 }); ok || nx != 2 {
		t.Fatal("墙")
	}
}

func TestFieldPopulationTuning(t *testing.T) {
	want := map[string][3]int{
		"鱼群": {18, 75, 85}, "水母": {12, 75, 85},
		"鳐群": {10, 75, 100}, "海蛇": {4, 75, 100}, "祭司": {8, 80, 100},
	}
	seen := map[string]int{}
	for _, m := range Populate() {
		row, ok := want[m.Name]
		if !ok {
			continue
		}
		seen[m.Name]++
		hp, armour, attack := Mob(m.Level)
		if m.HP != hp*row[1]/100 || m.Max != m.HP || m.Armor != armour || m.Atk != attack*row[2]/100 {
			t.Fatalf("bad field stats %+v", m)
		}
	}
	for name, row := range want {
		if seen[name] != row[0] {
			t.Fatalf("%s: population %d want %d", name, seen[name], row[0])
		}
	}
}
