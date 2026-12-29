package gate

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"reliquia/server/internal/next/night"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func TestCrowdedPersonalWarning(t *testing.T) {
	for _, tc := range []struct {
		name   string
		tactic int
	}{{"silk", night.Silk}, {"dive", night.Dive}} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, players := mazeFixture(t)
			n, peer := players[0], players[1]
			if n.act.cid > peer.act.cid {
				n, peer = peer, n
			}
			var src night.MobActor
			for _, m := range s.mobs {
				if m.Tactic == tc.tactic {
					src = m
					break
				}
			}
			key := parentOf(src.Zone)
			x, y := src.X+4, src.Y
			if src.HP == 0 || !s.walkable(key, x, y) || campAt(key, x, y) {
				t.Fatal("missing attacker", src)
			}
			s.mobs = []night.MobActor{src}
			// Fill the nearby rows with stationary guards from other digs.
			// Only the original attacker will start a windup.
			for dx := -2; dx <= 2; dx++ {
				for dy := -2; dy <= 2; dy++ {
					if !s.walkable(key, x+dx, y+dy) || campAt(key, x+dx, y+dy) {
						continue
					}
					site := nxstore.DigSite{Map: key, X: x + dx, Y: y + dy}
					s.installEvent(nxstore.MazeEvent{ID: int64(len(s.mobs)), Site: site, Expires: time.Now().Unix() + 60})
					m := &s.mobs[len(s.mobs)-1]
					m.Next, m.Pause = 500, 500
				}
			}
			if len(s.mobs) <= mobPageLimit {
				t.Fatal("not crowded", len(s.mobs))
			}

			for _, p := range players {
				a := p.act
				a.mapKey, a.zoneKey, a.x, a.y = key, src.Zone, x, y
				a.level = src.Level
				updateLimits(a)
				a.hp = a.maxHP
			}
			hp := n.act.hp
			check := func(p *nxConn, want bool) {
				t.Helper()
				p.sendMobViewLocked()
				f := spawnFrame(t, p, wire.MsgMobView)
				fields, err := wire.Parse(f.Body)
				if err != nil || len(fields) != 4+mobPageLimit {
					t.Fatal(err, len(fields))
				}
				first, _ := wire.Str(fields[4])
				if strings.HasPrefix(first, "1,") != want {
					t.Fatal("attacker visibility", first, want)
				}
				if want {
					v := s.views[src.Zone]
					expected := v.rows[0] + v.tells[0] + fmt.Sprintf(",%d", v.hits[0])
					if first != expected {
						t.Fatal("changed wire row", first, expected)
					}
				}
			}
			s.freezeMobsLocked()
			check(n, false)
			check(peer, false)
			s.stepMobs()
			m := &s.mobs[0]
			if m.Wind <= 0 || s.windTarget[0] != n.act.cid {
				t.Fatal("target", m, s.windTarget)
			}
			t.Logf("zone=%s attacker=%s xy=(%d,%d) viewers=(%d,%d) rows=%d wind=%d", src.Zone, src.Name, src.X, src.Y, x, y, len(s.mobs), m.Wind)
			check(n, true)
			peer.sendMobViewLocked()
			if len(peer.out) != 0 {
				t.Fatal("bystander's unchanged page was resent")
			}
			if tc.tactic == night.Silk {
				// A moving silk target is still at risk after leaving the
				// original cell. A bystander standing on it is not.
				n.act.x++
				check(n, true)
			}
			for left := m.Wind; left > 1; left-- {
				s.stepMobs()
				if m.Wind != left-1 {
					t.Fatal("lost windup", left, m.Wind)
				}
			}
			check(n, true)
			probe := *m
			damage := probe.Tick(0, n.act.x, n.act.y, n.act.arm, false, nil)
			wantLoss := n.act.fieldDamage(damage, 0)
			s.stepMobs()
			t.Logf("target loss=%d bystander loss=%d", hp-n.act.hp, hp-peer.act.hp)
			if wantLoss <= 0 || hp-n.act.hp != wantLoss || peer.act.hp != hp || m.Wind != 0 {
				t.Fatal("single-target impact", n.act.hp, peer.act.hp, m.Wind)
			}
			if tc.tactic == night.Silk {
				// The distant attacker loses priority after landing.
				for len(n.out) > 0 {
					<-n.out
				}
				check(n, false)
			}
		})
	}
}

func TestPersonalWarningOrder(t *testing.T) {
	const zone = "cave.well"
	const viewer, peer = int64(1<<48 | 11), int64(1<<48 | 12)
	s := &NxServer{windTarget: map[int]int64{mobPageLimit: viewer}}
	for i := 0; i < mobPageLimit; i++ {
		s.mobs = append(s.mobs, night.MobActor{
			Name: "重击", Kind: 'B', Elite: true, Zone: zone, HP: 100, Max: 100,
			X: 51, Y: 49, AimX: 52, AimY: 49, Wind: i + 4,
		})
	}
	s.mobs = append(s.mobs, night.MobActor{
		Name: "织蛛", Kind: 'R', Tactic: night.Silk, Zone: zone, HP: 100, Max: 100,
		X: 48, Y: 49, AimX: 52, AimY: 49, Wind: 3,
	})
	check := func(v mobView, cid int64, wantPersonal bool) {
		t.Helper()
		page := v.selectPage(cid, 52, 49, new(mobPage))
		if len(page.rows) != mobPageLimit || strings.HasSuffix(page.rows[mobPageLimit-1], ",织蛛") != wantPersonal {
			t.Fatal("warning deadline", cid, page.rows)
		}
	}
	s.freezeMobsLocked()
	initial := s.views[zone]
	check(initial, viewer, true)
	check(initial, peer, false)
	check(initial, 0, false)
	// Same public row, different locked player. The old frozen page must
	// still use the previous target and the new one must use the next.
	s.windTarget[mobPageLimit] = peer
	s.freezeMobsLocked()
	current := s.views[zone]
	if current.revision == initial.revision || !initial.sameProjection(current) {
		t.Fatal("private priority changed a public row or did not refresh")
	}
	check(initial, viewer, true)
	check(current, viewer, false)
	check(current, peer, true)
	// A personal shot due after all 16 ground hits must wait.
	s.mobs[mobPageLimit].Wind = 25
	s.freezeMobsLocked()
	check(s.views[zone], peer, false)
}
