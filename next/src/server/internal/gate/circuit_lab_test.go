package gate

import (
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"testing"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/repo"
)

// IDs match the creation screen. Card 11 and 1 share the sword skill tree.
var fieldCards = [...]int{11, 1, 2, 3, 4, 5, 90, 25}

type circuitNode struct {
	x, y, respawn int
	pack          []night.MobActor
}
type circuitGraph struct {
	zone  string
	nodes []circuitNode
	ticks [][]int
	level int
}

func circuitGraphs(t *testing.T, p *dataspec.NextPack) []circuitGraph {
	s := &NxServer{pack: p}
	s.primeMobs()
	var out []circuitGraph
	byZone := map[string]int{}
	for _, m := range s.mobs {
		if !night.OpenHunt(m.Zone) {
			continue
		}
		if _, ok := byZone[m.Zone]; !ok {
			byZone[m.Zone] = len(out)
			out = append(out, circuitGraph{zone: m.Zone, nodes: []circuitNode{{x: m.X/dataspec.FieldWidth*dataspec.FieldWidth + 8, y: 32}}})
		}
		v := &out[byZone[m.Zone]]
		if m.Slot == 0 {
			dead := m
			dead.Hurt(0, dead.HP)
			refresh := 0
			for dead.HP == 0 && refresh < 1200 {
				refresh++
				dead.Tick(refresh, -100, -100, 0, true, nil)
			}
			if dead.HP == 0 {
				t.Fatal("no spawn", m.Name)
			}
			v.nodes = append(v.nodes, circuitNode{x: m.X, y: m.Y, respawn: refresh})
		}
		n := &v.nodes[len(v.nodes)-1]
		n.pack = append(n.pack, m)
	}
	for k := range out {
		v := &out[k]
		key := parentOf(v.zone)
		original := p.Terrain[key]
		if original == nil {
			t.Fatal("missing terrain", key)
		}
		grid := *original
		grid.Blocked = append([]bool(nil), original.Blocked...)
		for y := 0; y < grid.H; y++ {
			for x := 0; x < grid.W; x++ {
				if _, gate := walkExit(key, x, y); gate || zoneAt(key, x, y) != v.zone {
					grid.Blocked[y*grid.W+x] = true
				}
			}
		}
		levels := []int{}
		for i := range v.nodes {
			node := &v.nodes[i]
			if i > 0 {
				levels = append(levels, node.pack[0].Level)
			}
			if grid.BlockedAt(node.x, node.y) {
				t.Fatalf("%s spawn node obstructed %d,%d", v.zone, node.x, node.y)
			}
			var ticks []int
			for _, next := range v.nodes {
				steps, ok := route(&grid, node.x, node.y, next.x, next.y, key)
				if !ok {
					t.Fatalf("disconnected %s (%d,%d) -> (%d,%d)", v.zone, node.x, node.y, next.x, next.y)
				}
				cost := 0
				for _, step := range steps {
					cost += step.cost
				}
				ticks = append(ticks, (cost+stepMilli-1)/stepMilli)
			}
			v.ticks = append(v.ticks, ticks)
		}
		sort.Ints(levels)
		v.level = levels[len(levels)/2]
	}
	return out
}

func TestCircuitLab(t *testing.T) {
	out := os.Getenv("BALANCE_OUT")
	if out == "" || os.Getenv("BALANCE_CIRCUITS") == "" {
		t.Skip("numerical terrain replay")
	}
	seeds, err := strconv.Atoi(os.Getenv("BALANCE_CIRCUITS"))
	if err != nil || seeds < 1 || seeds > 120 {
		t.Fatal("BALANCE_CIRCUITS must be 1..120")
	}
	// Pass a fixed raw value. Each zone still applies the real level cap.
	// Leave the historical untrained control unchanged by default.
	gear := 0
	if value := os.Getenv("BALANCE_GEAR"); value != "" {
		gear, err = strconv.Atoi(value)
		if err != nil || gear < 0 || gear > 3000 {
			t.Fatal("BALANCE_GEAR must be 0..3000")
		}
	}
	jobMasteryPoints := 0
	if value := os.Getenv("BALANCE_JOB"); value != "" {
		jobMasteryPoints, err = strconv.Atoi(value)
		if err != nil || jobMasteryPoints < 0 || jobMasteryPoints > 12000 {
			t.Fatal("BALANCE_JOB must be 0..12000")
		}
	}
	if err = os.MkdirAll(out, 0755); err != nil {
		t.Fatal(err)
	}
	p, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	maps := circuitGraphs(t, p)
	write := labCSV(t, "circuits", "zone", "groups", "zoneLevel", "character", "card", "seeds", "minutes", "visited", "packs", "kills", "deaths", "timeouts", "travelMin", "waitMin", "pickupMin", "xp", "coins", "sales", "potions", "repairs", "net", "netPerHour", "runes", "powder")
	refill := labCSV(t, "supplies", "zone", "zoneLevel", "card", "seeds", "minutes", "deaths", "timeouts", "coins", "sales", "potions", "repairs", "net", "small", "medium", "large")
	seedBase := 251091
	offhand := os.Getenv("BALANCE_OFFHAND") == "1"
	accessories := os.Getenv("BALANCE_ACCESSORIES") == "1"
	resale := os.Getenv("BALANCE_RESALE") == "1"
	if os.Getenv("BALANCE_CONFIRM") == "1" {
		seedBase = 1702741
	}
	type circuitMode struct {
		level int
		match bool
	}
	// Pin both sides of the 105–109 transition. Using just the zone median
	// would compare different character levels after a population change.
	shoal := os.Getenv("BALANCE_SHOAL_LEVELS") == "1"
	for _, g := range maps {
		modes := []circuitMode{{g.level, false}, {g.level + 40, false}, {g.level, true}}
		if shoal {
			if g.zone != "sands.shoal" {
				continue
			}
			modes = nil
			for _, lv := range []int{99, 105, 106, 108, 109, 110, 112, 115, 119, 120, 150} {
				modes = append(modes, circuitMode{level: lv})
			}
		}
		for _, mode := range modes {
			lv := mode.level
			if lv > 200 {
				continue
			}
			for _, card := range fieldCards {
				sum := expeditionLab{}
				packs, travel, wait, pickup := 0, 0, 0, 0
				visited := map[int]bool{}
				for seed := 0; seed < seeds; seed++ {
					e := labLoadout(p.Runes, card, lv, lv, 60, 0, 0, int64(seedBase+seed*29), offhand)
					e.a.zoneKey = g.zone
					e.a.training.Gear = gear
					e.a.training.Job = jobMasteryPoints
					if accessories && e.a.job != 90 {
						for slot, family := range [...]int{1061, 1061, 1062} {
							e.a.addAccessory(nxstore.Holding{Container: nxstore.BoxEquip, Slot: 8 + slot,
								Tpl: family*1000 + lv, Qty: 1, Grade: night.QGreen, MaxDur: 1000, Dur: 1000})
						}
						updateLimits(&e.a)
						e.a.hp, e.a.mp = e.a.maxHP, e.a.maxMP
					}
					if resale {
						e.afterLoot = priceExtraFieldDrops
					}
					e.matchDeficit = mode.match
					e.policy = seed % 3
					packTime := runCircuit(t, g, &e, 1, visited)
					if accessories && e.a.job != 90 {
						e.wear += 3 * 20 * repairUnit(lv) * e.downs
					}
					travel += packTime.travel
					pickup += packTime.pickup
					wait += packTime.wait
					packs += packTime.packs
					sum.now += e.now
					sum.kills += e.kills
					sum.downs += e.downs
					sum.aborts += e.aborts
					sum.xpEarned += e.xpEarned
					sum.coins += e.coins
					sum.sale += e.sale
					sum.buy += e.buy
					for k, n := range e.bought {
						sum.bought[k] += n
					}
					sum.wear += e.wear
					sum.shards += e.shards
					sum.powder += e.powder
				}
				net := sum.coins + sum.sale - sum.buy - sum.wear
				if mode.match {
					refill(g.zone, g.level, card, seeds, float64(sum.now)/1200, sum.downs, sum.aborts, sum.coins, sum.sale, sum.buy, sum.wear, net, sum.bought[0], sum.bought[1], sum.bought[2])
					continue
				}
				write(g.zone, len(g.nodes)-1, g.level, lv, card, seeds, float64(sum.now)/1200, len(visited), packs, sum.kills, sum.downs, sum.aborts, float64(travel)/1200, float64(wait)/1200, float64(pickup)/1200, sum.xpEarned, sum.coins, sum.sale, sum.buy, sum.wear, net, float64(net)*72000/float64(sum.now), sum.shards, sum.powder)
			}
		}
	}
}

// Keep both sides of a zone transition in the comparison. One row per
// hourly circuit lets us verify that the XP rule leaves other gains intact.
func TestTartarusRouteLab(t *testing.T) {
	out := os.Getenv("BALANCE_OUT")
	if out == "" || os.Getenv("BALANCE_TARTARUS") != "1" {
		t.Skip("numerical late-field terrain replay")
	}
	if err := os.MkdirAll(out, 0755); err != nil {
		t.Fatal(err)
	}
	write := labCSV(t, "tartarus", "focus", "zone", "level", "card", "seed", "ticks", "xp", "coins", "sale", "repair", "life", "mana", "net", "kills", "downs", "timeouts")
	p := atlasPack(t)
	oldFocus := labFocus
	defer func() { labFocus = oldFocus }()
	for _, g := range circuitGraphs(t, p) {
		if parentOf(g.zone) != "wasteland" {
			continue
		}
		for lv := max(140, g.level-14); lv <= min(199, g.level+14); lv++ {
			for _, focus := range []bool{false, true} {
				labFocus = focus
				for _, card := range fieldCards {
					for i := range 6 {
						seed := 9213301 + i*29
						e := labLoadout(p.Runes, card, lv, lv, 60, 0, 0, int64(seed), true)
						e.a.zoneKey, e.policy = g.zone, i%3
						e.afterLoot = priceExtraFieldDrops
						e.audit = &impactAudit{}
						runCircuit(t, g, &e, 1, map[int]bool{})
						write(focus, g.zone, lv, card, seed, e.now, e.xpEarned, e.coins, e.sale, e.wear,
							e.audit.spend[0], e.audit.spend[1], e.coins+e.sale-e.buy-e.wear, e.kills, e.downs, e.aborts)
					}
				}
			}
		}
	}
}

// Optional upper bound. Every eligible extra drop sells at full durability.
// Leave pickup time, worn equipment, weapon sales and potion stocks alone.
func priceExtraFieldDrops(e *expeditionLab, drops []night.Grant) {
	for _, g := range drops {
		if price, ok := fieldResale(nxstore.Holding{Container: nxstore.BoxBag, Tpl: g.Tpl, Bind: g.Bind,
			Grade: g.Grade, Plus: g.Plus, Qty: 1, Dur: 1000, MaxDur: 1000}); ok {
			e.sale += price
		}
	}
}

// Track respawn, movement, waiting and loot time across a continuous run.
type circuitTime struct {
	travel, pickup, wait, packs int
}

func runCircuit(t *testing.T, g circuitGraph, e *expeditionLab, hours int, visited map[int]bool) circuitTime {
	t.Helper()
	var travel, pickup, wait, packs int
	ready := make([]int, len(g.nodes))
	count := make([]int, len(g.nodes))
	at := 0
	for e.now < hours*72000 {
		best, index := math.MaxInt, -1
		for i := 1; i < len(g.nodes); i++ {
			if i == at {
				continue
			}
			d := g.ticks[at][i]
			arrival := max(d, ready[i]-e.now)
			cost := arrival + 80*count[i]
			if cost < best {
				best, index = cost, i
			}
		}
		if index < 1 {
			t.Fatal("no alternative", g.zone)
		}
		node := g.nodes[index]
		step := g.ticks[at][index]
		travel += step
		// Optional comparison only. A drink while walking does not cancel
		// movement, but the original stationary profile never attempts one.
		if e.audit != nil && e.audit.name == "walk" && step > 0 {
			e.supply()
		}
		e.now += step
		e.focusUntil(e.now, true)
		wait += max(0, ready[index]-e.now)
		e.now = max(e.now, ready[index])
		e.focusUntil(e.now, false)
		old, downs := e.kills, e.downs
		e.fight(node.pack, true)
		ready[index] = e.now + node.respawn
		count[index]++
		visited[index] = true
		packs++
		// Allow 1.5 seconds per defeated monster for collecting items.
		// Count collection as moving to drops, not a free precharge.
		pickup += (e.kills - old) * 30
		e.now += (e.kills - old) * 30
		at = index
		if e.downs > downs {
			at = 0
		}
	}
	return circuitTime{travel, pickup, wait, packs}
}

// A closed wallet projection, with actual circulating drops. The spending
// policy happens after combat so no new bonuses affect future kill rates.
func TestWalletLab(t *testing.T) {
	out := os.Getenv("BALANCE_OUT")
	if out == "" {
		t.Skip("set BALANCE_OUT for the economic stress test")
	}
	if err := os.MkdirAll(out, 0755); err != nil {
		t.Fatal(err)
	}
	p := atlasPack(t)
	write := labCSV(t, "wallet", "zone", "level", "card", "hours", "kills", "deaths", "timeouts", "coins", "sales", "potions", "repairs", "net", "life", "soul", "harmony", "runes", "powder", "pairA", "pairB", "pairs", "socketSpend", "balance", "maxPlus")
	const hours = 30
	for _, g := range circuitGraphs(t, p) {
		switch g.zone {
		case "grassland.quarry", "cave.horn", "wasteland.throne":
		default:
			continue
		}
		for _, card := range fieldCards {
			e := labSetup(p.Runes, card, g.level, g.level, 60, 0, 2187711)
			e.a.zoneKey = g.zone
			runCircuit(t, g, &e, hours, map[int]bool{})
			net := e.coins + e.sale - e.buy - e.wear
			a := map[int]int{1: 2, 2: 4, 3: 0, 4: 4, 5: 0, 90: 2}[e.a.job]
			base := (e.a.mainTemplate - 1000000) / 1000
			if _, ok := p.Runes.Fit(base, []int{2000031 + a, 2000032 + a}); !ok {
				t.Fatal("illegal rune pair", card)
			}
			fee := func(option int) int {
				v, ok := p.Runes.SocketCoin(option, e.a.mainTemplate%1000)
				if !ok || v <= 0 {
					t.Fatal("missing price", option)
				}
				return v
			}
			pairs, spend := 0, 0
			// No powder is spent on unfilled sockets. Clearing two filled
			// sockets for another pair consumes one additional powder.
			for n := 1; n <= min(hours, e.runeCounts[a], e.runeCounts[a+1]); n++ {
				quote := n*(fee(601)+fee(602)) + (n-1)*fee(603)
				if quote > net || 3*n-1 > e.powder {
					break
				}
				pairs, spend = n, quote
			}
			// One +0 item. Prices are in stones, not coins.
			plus := min(6, e.gems[0])
			if plus == 6 {
				plus += min(3, e.gems[1])
			}
			if plus == 9 {
				plus += min(6, e.gems[2])
			}
			write(g.zone, g.level, card, float64(e.now)/72000, e.kills, e.downs, e.aborts, e.coins, e.sale, e.buy, e.wear, net, e.gems[0], e.gems[1], e.gems[2], e.shards, e.powder, e.runeCounts[a], e.runeCounts[a+1], pairs, spend, net-spend, plus)
		}
	}
}
