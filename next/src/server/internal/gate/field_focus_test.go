package gate

import (
	"testing"

	"reliquia/server/internal/next/night"
)

func TestFieldFocusAlternatives(t *testing.T) {
	s, _, players := mazeFixture(t)
	a, b := players[0].act, players[1].act
	for _, name := range []string{"corner", "leash", "wall", "equal", "lock", "retreat", "safe", "away"} {
		t.Run(name, func(t *testing.T) {
			// Search the actual farm terrain for a clear firing lane and a wall.
			open := func(x, y int) bool {
				return s.walkable("grassland", x, y) && !campAt("grassland", x, y) && zoneAt("grassland", x, y) == "grassland.farm"
			}
			x, y := 0, 0
			for iy := 8; iy < 55 && x == 0; iy++ {
				for ix := 24; ix < 72; ix++ {
					if !night.ClearRay(ix-12, iy, ix+7, iy, open) || !open(ix-12, iy) {
						continue
					}
					if name == "wall" {
						if s.walkable("grassland", ix, iy+1) || !open(ix, iy+2) {
							continue
						}
					} else if !night.ClearRay(ix, iy, ix+5, iy+5, open) {
						continue
					}
					x, y = ix, iy
					break
				}
			}
			if x == 0 {
				t.Fatal("no firing lane")
			}
			if name == "safe" {
				x, y = 16, 32
				if !open(x, y) || !night.ClearRay(x, y, x+7, y, open) {
					t.Fatal("camp firing lane blocked")
				}
			}
			s.mobs = []night.MobActor{{
				Kind: 'R', Zone: a.zoneKey, Name: "hunter", Level: 10, HP: 100, Max: 100, Atk: 30,
				X: x, Y: y, HomeX: x, HomeY: y, BornX: x, BornY: y,
			}}
			m := &s.mobs[0]
			a.hp, b.hp = 500, 500
			a.x, a.y = x+5, y+5
			b.x, b.y = x+7, y
			want := b.cid
			switch name {
			case "leash":
				m.HomeX, m.Chasing = x-12, true
				a.x, a.y, b.x = x+3, y, x-4
			case "wall":
				a.x, a.y = x, y+2
			case "equal":
				a.x, a.y = x-7, y
				want = min(a.cid, b.cid)
			case "lock", "retreat":
				a.x, a.y = x+4, y
				want = a.cid
			case "safe":
				a.x, a.y = 13, 32
			case "away":
				a.x, a.y = x+1, y
				a.zoneKey = "grassland.ravine"
				defer func() { a.zoneKey = "grassland.farm" }()
			}
			s.stepMobs()
			if m.Wind != 24 || s.windTarget[0] != want {
				t.Fatalf("source=%d,%d player1=%d,%d player2=%d,%d wind=%d target=%d want %d", x, y, a.x, a.y, b.x, b.y, m.Wind, s.windTarget[0], want)
			}
			t.Logf("origin (%d,%d) targets (%d,%d) / (%d,%d) locked (%d,%d)", x, y, a.x, a.y, b.x, b.y, m.AimX, m.AimY)
			if name != "lock" && name != "retreat" {
				return
			}
			b.x = x + 1
			if name == "retreat" {
				a.x, a.y = 8, 32
			}
			for i := 0; i < 24; i++ {
				s.stepMobs()
			}
			if b.hp != 500 || (a.hp < 500) != (name == "lock") {
				t.Fatal("in-flight shot switched victims", a.hp, b.hp)
			}
		})
	}
}
