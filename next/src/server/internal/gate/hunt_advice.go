package gate

import (
	"fmt"
	"slices"
	"strings"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/wire"
)

// Record one home per ordinary pack at startup. Don't suggest a moving
// rescue guard, a private encounter or a monster's current chase position.
type practiceSpot struct {
	zone, name  string
	level, x, y int
}

func (s *NxServer) practiceSpot(level int, from string) practiceSpot {
	var best practiceSpot
	gap := 201
	for _, spot := range s.practiceSpots {
		diff := max(level-spot.level, spot.level-level)
		localTie := spot.level == best.level && parentOf(spot.zone) == from && parentOf(best.zone) != from
		if diff < gap || diff == gap && (spot.level < best.level || localTie) {
			best, gap = spot, diff
		}
	}
	return best
}

// One coordinate per public field, in walking order. Keep the route
// consistent with the low-level warning at the shoal shortcut.
func practiceExits(from, to string, level int) []crossing {
	if from == to {
		return nil
	}
	parent := map[string]crossing{from: {}}
	queue := []string{from}
	for i := 0; i < len(queue); i++ {
		key := queue[i]
		for _, g := range crossings {
			dest := g.dest.toMap
			if g.from != key || dataspec.Town(dest) || shoalTooHigh(key, dest, level) {
				continue
			}
			if _, seen := parent[dest]; seen {
				continue
			}
			parent[dest] = g
			if dest == to {
				var path []crossing
				for k := to; k != from; k = parent[k].from {
					path = append(path, parent[k])
				}
				slices.Reverse(path)
				return path
			}
			queue = append(queue, dest)
		}
	}
	return nil
}

func practiceDirections(path []crossing) string {
	switch len(path) {
	case 0:
		return ""
	case 1:
		return fmt.Sprintf("先走本图出口(%d,%d)。", path[0].x, path[0].y)
	}
	points := make([]string, len(path))
	for i, g := range path {
		// Give the first coordinate and every side exit. Standard east
		// and west exits on later maps can use their shorter names.
		w, _, ok := dataspec.PublicMapSize(g.from)
		switch {
		case i > 0 && g.y == 32 && g.x == 3:
			points[i] = "西口"
		case i > 0 && g.y == 32 && ok && g.x == w-4:
			points[i] = "东口"
		default:
			points[i] = fmt.Sprintf("%d,%d", g.x, g.y)
		}
	}
	return "出口 " + strings.Join(points, "→") + "。"
}

type huntAdvice struct {
	zone         string
	streak, last int
	sent         bool
	boardSent    bool
	wellSent     bool
	gallerySent  bool
	hornSent     bool
	snowSent     bool
	grottoSent   bool
	groveSent    bool
	blightSent   bool
	shoalSent    bool
	coralSent    bool
	guardianSent bool
	outerSent    bool
	lavaSent     bool
	prisonSent   bool
	citadelSent  bool
	throneSent   bool
	wolvesSent   bool
	mediumSent   bool
	returned     bool
	detours      byte
}

// Only suggest a second destination after accepting the player's own
// eastbound request. Changing the path or pausing here would override it.
func (n *nxConn) adviseDetour(tx, ty int) {
	a := n.act
	if n.offered&contract.BitFieldUI == 0 || a.climb != nil || a.maze.ID != 0 || a.layer != 0 {
		return
	}
	base := a.x / dataspec.FieldWidth * dataspec.FieldWidth
	x, y := base+144, 96
	from, action, run, walk := "从西营", "点", 25, 41
	var bit byte
	var enemy, nextZone string
	var pull int
	switch a.zoneKey {
	case "cave.horn":
		bit, enemy = 1, "牛首卫士"
	case "frostvalley.grotto":
		bit, enemy = 2, "冰晶女王"
	case "sands.temple":
		bit, enemy = 4, "深海守卫"
	case "frostvalley.foot":
		// Above the last zone's Lv75 cap, skip this long detour.
		if a.level > 75 {
			return
		}
		bit, enemy, nextZone = 8, "路霸", "雪原"
		x, y = 72, 80
	case "wasteland.lava":
		bit, enemy, nextZone = 16, "混沌领主", "地下监牢"
		x, pull, run, walk = 272, 207, 27, 43
	case "wasteland.prison", "wasteland.citadel":
		// Running straight past these two elites costs far less life
		// than walking. Only suggest the longer route at walking speed.
		if !a.walking {
			return
		}
		x, pull = base+128, base+16
		if a.zoneKey == "wasteland.prison" {
			bit, enemy, nextZone, walk = 32, "刑官", "中央要塞", 43
		} else {
			bit, enemy, nextZone, walk = 64, "骑将", "王座厅", 40
		}
	default:
		return
	}
	if a.huntAdvice.detours&bit != 0 {
		return
	}
	// A tested pull point can share a bypass with the western camp.
	// From deeper in the pack, doubling back may cost more life.
	if cheb(a.x, a.y, base+8, 32) > 5 && (pull == 0 || cheb(a.x, a.y, pull, 32) > 5) {
		return
	}
	if pull != 0 {
		from = ""
	}
	if nextZone != "" {
		if ty != 32 {
			return
		}
		switch tx {
		case base + dataspec.EastCamp:
		case base + dataspec.FieldWidth + 8:
			// The next zone is outside the current 192-cell chart.
			action = "选" + nextZone + "西营"
		default:
			return
		}
	} else if ty != 32 || (tx != base+dataspec.EastCamp && tx != base+186) {
		// East camp, the last stop before the crossing, or the crossing itself.
		if _, ok := walkExit(a.mapKey, tx, ty); !ok || tx != base+188 {
			return
		}
	}
	if !n.s.walkable(a.mapKey, x, y) || n.s.digNearDetour(a.mapKey, x, y) {
		return
	}
	pace := fmt.Sprintf("跑步多约%d秒", run)
	if a.walking {
		pace = fmt.Sprintf("慢走多约%d秒", walk)
	}
	msg := fmt.Sprintf("直路经过%s出没处。%s先点(%d,%d)，到了再%s(%d,%d)。%s。", enemy, from, x, y, action, tx, ty, pace)
	a.huntAdvice.detours |= bit
	n.write(wire.MsgText, textBody(a.scene, 0, "路标", msg))
}

// Check a single upcoming tile after each real step. This handles a long
// walk across a zone boundary without scanning the whole route or warning
// about a turn the player has already cancelled.
func (n *nxConn) notifyWolfPack() {
	a := n.act
	if a.job != 4 || a.level < 1 || a.level >= 5 || a.huntAdvice.wolvesSent || a.huntAdvice.returned ||
		len(a.path) == 0 || n.offered&contract.BitFieldUI == 0 || a.maze.ID != 0 || a.climb != nil ||
		a.layer != 0 || (a.zoneKey != "grassland.farm" && a.zoneKey != "grassland.ravine") {
		return
	}
	step := a.path[min(14, len(a.path))-1]
	if campAt(a.mapKey, step.x, step.y) || zoneAt(a.mapKey, step.x, step.y) != a.zoneKey {
		return
	}
	s := n.s
	blocked := func(x, y int) bool {
		return zoneAt(a.mapKey, x, y) != a.zoneKey || !s.walkable(a.mapKey, x, y)
	}
	count := 0
	s.fieldMu.Lock()
	for _, i := range s.zoneMobs[a.zoneKey] {
		m := &s.mobs[i]
		if m.HP > 0 && m.Name == "野狼" && !m.Elite && !m.Returning && !m.Engaged() && m.CanFocus(step.x, step.y, blocked) {
			count++
		}
	}
	s.fieldMu.Unlock()
	if count >= 4 {
		a.huntAdvice.wolvesSent = true
		n.write(wire.MsgText, textBody(a.scene, 0, "路标", "前方有四只野狼。锁定一只打到底，或先去农田(24,32)打乳狼。"))
	}
}

// Leave clearance for both dig guards and clickable entrance pins.
func (s *NxServer) digNearDetour(key string, x, y int) bool {
	s.fieldMu.Lock()
	defer s.fieldMu.Unlock()
	for _, e := range s.mazes {
		if e.Site.Map == key && cheb(e.Site.X, e.Site.Y, x, y) <= 12 {
			return true
		}
	}
	return false
}

// Give the player a chance to prepare before the next pull. Only
// compare doses if the full medium dose would have fit before drinking.
func (n *nxConn) notifyShoalDose(missing int) {
	a := n.act
	if a.huntAdvice.mediumSent || a.zoneKey != "sands.shoal" || a.level < 75 || a.level > 90 ||
		a.maze.ID != 0 || a.climb != nil {
		return
	}
	medium, _ := night.PotionOf(potHP + 1)
	if missing < medium.Restore {
		return
	}
	small, _ := night.PotionOf(potHP)
	hint := fmt.Sprintf("这瓶回%d点。中生命药回%d点，比小瓶贵%d AQUA。生命药共用5秒冷却。", small.Restore, medium.Restore, medium.Price-small.Price)
	a.huntAdvice.mediumSent = true
	n.write(wire.MsgText, textBody(a.scene, 0, "补给", hint))
}

// The combat return counter includes maze and tower deaths. Keep the
// one-time camp advice tied to the first public hunt defeat instead.
func (n *nxConn) notifyHuntReturn(now, overkill int) {
	a := n.act
	if a.huntAdvice.returned || a.maze.ID != 0 || n.offered&contract.BitFieldUI == 0 || !night.OpenHunt(a.zoneKey) {
		return
	}
	a.huntAdvice.returned = true
	var hint string
	switch {
	case !a.huntAdvice.wolvesSent && a.job == 4 && a.level < 5 && (a.zoneKey == "grassland.farm" || a.zoneKey == "grassland.ravine"):
		hint = "先去农田(24,32)打乳狼。遇狼群，锁定一只打到底。"
	case a.level >= 110 && a.bigDoseGain > overkill && now < a.pots.HPUntil:
		medium, _ := night.PotionOf(potHP + 1)
		large, _ := night.PotionOf(potHP + 2)
		hint = fmt.Sprintf("缺血超%d可试大生命药，回%d点，比中瓶多花%d AQUA。生命药共用5秒冷却。", medium.Restore, large.Restore, large.Price-medium.Price)
	case a.level >= 40 && a.shortDose && !a.huntAdvice.mediumSent && now < a.pots.HPUntil:
		a.huntAdvice.mediumSent = true
		hint = "中生命药回800点，和小瓶共用冷却。"
	}
	if hint != "" {
		n.write(wire.MsgText, textBody(a.scene, 0, "营地", hint))
	}
}

// The proof is often ready before level 10. Wait for a regular town visit
// instead of sending the player back mid-hunt. Only a board click claims it.
func (n *nxConn) notifyHuntBoard() {
	a := n.act
	if a.huntAdvice.boardSent || a.hunt.Book2 || !a.hunt.Ready() || n.offered&contract.BitParty == 0 {
		return
	}
	if _, ok := n.s.pack.BookTemplate(a.job, 2); !ok {
		return
	}
	msg := fmt.Sprintf("去委托看板(%d,%d)领第二技能书。", boardX, boardY)
	if a.level < 10 {
		msg += "10级解锁。"
	}
	a.huntAdvice.boardSent = true
	n.write(wire.MsgText, textBody(a.scene, 0, "猎证", msg))
}

func (n *nxConn) trackHuntLevel(hit landHit) {
	const required = contract.BitFieldUI | contract.BitTraining
	a := n.act
	h := &a.huntAdvice
	if !hit.killed || h.sent || n.offered&required != required {
		return
	}
	if a.climb != nil || a.maze.ID != 0 || a.level < 1 || a.level >= 200 || hit.level < 1 || hit.level > 200 ||
		!night.OpenHunt(a.zoneKey) || len(hit.hits) > 1 || progress.FieldXP(a.level, hit.level, hit.elite) > 0 {
		h.streak = 0
		return
	}
	if h.zone != a.zoneKey {
		h.zone = a.zoneKey
		h.streak = 0
	}
	h.last = hit.level
	h.streak++
}

func (n *nxConn) notifyHuntLevel(xp int) {
	a := n.act
	h := &a.huntAdvice
	if xp > 0 {
		var msg string
		switch {
		// At Lv24 the +25% XP window shifts from quarry bats to well spiders.
		case !h.wellSent && a.level >= 24 && a.level < 30 && a.zoneKey == "grassland.quarry":
			h.wellSent = true
			msg = "东口(572,32)去西井，(48,15)有27级幼蛛。"
		// At Lv38 the Lv27 spiders pay half XP. Start with two wall
		// spiders before suggesting the larger pack for area attacks.
		case !h.gallerySent && a.level >= 38 && a.level <= 42 && a.zoneKey == "cave.well":
			h.gallerySent = true
			msg = "往东到回廊营地(200,32)。先打壁蛛(240,51)，群攻试盲蝠(240,13)。"
		// The gallery's Lv36 packs give half XP at Lv47. The horn
		// hall's Lv45 packs still pay full XP through Lv50.
		case !h.hornSent && a.level >= 47 && a.level <= 50 && a.zoneKey == "cave.gallery":
			h.hornSent = true
			msg = "想更快升级，可往东到牛首厅营地(392,32)。打弓卫(432,50)或甲虫(432,14)，绕开牛首卫士。"
		// From Lv56 the Lv45 packs pay half XP. The Lv58 snow guards
		// still pay full XP. Share one reminder across the two approaches.
		case !h.snowSent && a.level >= 56 && a.level <= 60 && (a.zoneKey == "cave.horn" || a.zoneKey == "frostvalley.foot"):
			h.snowSent = true
			if a.zoneKey == "cave.horn" {
				msg = "想更快升级，绕开牛首卫士走东口(572,32)。过山脚往东，到雪原打58级雪卫(240,48)。"
			} else {
				msg = "想更快升级，可往东到雪原营地(200,32)。58级雪卫(240,48)有机会掉寒地披风。"
			}
		// Lv58 guards give half base XP at Lv69. The two nearby Lv68
		// packs are reachable from west camp without crossing the queen.
		case !h.grottoSent && a.level >= 69 && a.level <= 72 && a.zoneKey == "frostvalley.drift":
			h.grottoSent = true
			msg = "雪卫只给一半经验。往东到冰窟西营(392,32)，打雪灵(432,50)或冰卫(432,14)，绕开冰晶女王。"
		// Keep the fifth skill in reach before sending the player east.
		// Hero skills are independent of the outpost proof.
		case !h.groveSent && a.level >= 78 && a.level <= 82 && a.zoneKey == "elfwood.post":
			h.groveSent = true
			if a.job != contract.HeroJob && a.advances&16 == 0 {
				msg = "先击败哨所破门兽(72,32)，80级可用第五招。往东到古树林西营(200,32)练级。"
			} else {
				msg = "想更快升级，可往东到古树林西营(200,32)。树人(240,50)有机会掉林羽材。"
			}
		case !h.groveSent && a.level >= 80 && a.level <= 82 && a.zoneKey == "elfwood.grove" &&
			a.job != contract.HeroJob && a.advances&16 == 0:
			h.groveSent = true
			msg = "第五招还需哨所凭证。往西回哨所外围，击败破门兽(72,32)。"
		// At Lv89 treants pay half XP. The Lv92 pack still pays full
		// XP, and both suggested groups are west of the elite.
		case !h.blightSent && a.level >= 89 && a.level <= 93 && a.zoneKey == "elfwood.grove":
			h.blightSent = true
			msg = "树人经验减半。往东到腐化林地西营(392,32)，打92级腐木(432,13)或85级毒蕨(432,51)。"
		// From Lv101 the shoal's central fish pack is within nine
		// levels. The entrance crabs still pay full XP through Lv104.
		case !h.shoalSent && a.level >= 101 && a.level <= 104 && a.zoneKey == "elfwood.blight":
			h.shoalSent = true
			msg = "想更快升级，补满血走东口(572,32)，再走高塔营地东口(92,32)。到浅海打礁蟹(24,32)。"
		// At Lv119 the Lv124 packs in Coral enter the full XP band.
		// The shoal still offers a dedicated Tide roll on giant crabs.
		case !h.coralSent && a.level >= 119 && a.level <= 123 && a.zoneKey == "sands.shoal":
			h.coralSent = true
			msg = "补满血往东到珊瑚城区西营(200,32)，打118级鱼群(216,32)升级。找潮息可打浅海巨蟹。"
		// The two proofs can be earned in either order. Stop at x=635:
		// walking even one cell farther can pull the patrolling general too.
		case !h.guardianSent && a.level >= 138 && a.level <= 145 && a.job != contract.HeroJob &&
			(a.zoneKey == "sands.rift" || a.zoneKey == "sands.temple") && a.advances&48 != 48:
			h.guardianSent = true
			switch a.advances & 48 {
			case 0:
				msg = "第六招需140级、哨所破门兽和深海守卫。在沉没神殿(635,32)等守卫，上下走一格躲陨石。"
			case 16:
				msg = "第六招需140级。到沉没神殿西营(584,32)，在(635,32)等深海守卫，上下走一格躲陨石。"
			case 32:
				msg = "已击败深海守卫。140级第六招还需击败阿卡狄亚哨所外围的破门兽(72,32)。"
			}
		// At Lv151 the temple's Lv140 packs drop to half XP. Keep
		// ordinary players here if they still need the guardian proof.
		case !h.outerSent && a.zoneKey == "sands.temple" && a.level >= 151 && a.level <= 154 &&
			(a.job == contract.HeroJob || a.advances&32 != 0):
			h.outerSent = true
			msg = "想更快升级，备好血药走东口(764,32)去塔尔塔罗斯外营。跑到(39,13)等147级战犬。"
		// The Lv155 hounds are close to the next camp. Only recommend
		// the detour near the previous tip's western ambush point.
		case !h.lavaSent && a.zoneKey == "wasteland.camp" && a.level >= 155 && a.level <= 161:
			h.lavaSent = true
			msg = "想更快升级，补满血带上大生命药，选熔岩区西营。到(207,32)等155级焰犬。"
			if cheb(a.x, a.y, 39, 13) <= 2 && n.s.walkable(a.mapKey, 38, 30) && !n.s.digNearDetour(a.mapKey, 38, 30) {
				msg = "补满血，带大生命药。先点(38,30)再选熔岩区西营，到(207,32)等155级焰犬。"
			}
		// At Lv171 the common Lv160 lava packs start giving half XP.
		// The prison yields more XP but still less net coin through Lv175.
		case !h.prisonSent && a.zoneKey == "wasteland.lava" && a.level >= 171 && a.level <= 175:
			h.prisonSent = true
			msg = "想更快升级，带血药去地下监牢西营。到(400,32)等165级狱卒。想攒钱可留在熔岩区。"
		case !h.citadelSent && a.zoneKey == "wasteland.prison" && a.level >= 181 && a.level <= 190:
			h.citadelSent = true
			msg = "想更快升级，补满血跑到中央要塞西营。在(592,32)等180级盾卫。慢走小心刑官。"
		case !h.throneSent && a.zoneKey == "wasteland.citadel" && a.level >= 191 && a.level < 200:
			h.throneSent = true
			msg = "冲200级可补满血跑到王座厅西营。在(784,32)等195级黑卫。慢走小心骑将。"
		}
		if msg != "" {
			n.write(wire.MsgText, textBody(a.scene, 0, "练级", msg))
		}
		return
	}
	if h.streak < 3 || h.sent || h.zone != a.zoneKey {
		return
	}
	spot := n.s.practiceSpot(a.level, a.mapKey)
	z, ok := n.s.wildZone(spot.zone)
	if !ok || progress.FieldXP(a.level, spot.level, false) == 0 {
		return
	}
	name := z.Name
	if _, short, ok := strings.Cut(name, "·"); ok {
		name = short
	}
	h.sent = true
	path := practiceExits(a.mapKey, z.Parent, a.level)
	msg := fmt.Sprintf("单杀%d级怪无经验。%s%s(%d,%d)有%d级%s。", h.last, practiceDirections(path), name, spot.x, spot.y, spot.level, spot.name)
	n.write(wire.MsgText, textBody(a.scene, 0, "练级", msg))
}
