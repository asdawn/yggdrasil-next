package gate

import (
	"fmt"
	"math/rand/v2"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

const (
	chartDropBP = 200
	discoveryBP = 2000
	collapseBP  = 7000
)

var worldTime = time.FixedZone("UTC+8", 8*3600)

func deadline(now time.Time, weekly bool) int64 {
	local := now.In(worldTime)
	days := 1
	if weekly {
		days = 7 - (int(local.Weekday())+6)%7
	}
	return time.Date(local.Year(), local.Month(), local.Day()+days, 0, 0, 0, 0, worldTime).Unix()
}

func (s *NxServer) wildZone(key string) (dataspec.NextZone, bool) {
	if s.pack != nil && night.OpenHunt(key) {
		for _, z := range s.pack.Zones {
			if z.Key == key && z.Hi > 0 {
				return z, true
			}
		}
	}
	return dataspec.NextZone{}, false
}

// Sample a walkable clearing in the same hunting zone. Verify the path from
// the camp against the actual collision grid, including static fixtures.
func (s *NxServer) digSite(zone string) (nxstore.DigSite, bool) {
	z, ok := s.wildZone(zone)
	if !ok {
		return nxstore.DigSite{}, false
	}
	base := z.Slot * dataspec.FieldWidth
	grid := s.terrain(z.Parent)
	const width = dataspec.FieldWidth - 36
	for _, index := range rand.Perm(width * (dataspec.FieldHeight - 20)) {
		x, y := base+18+index%width, 10+index/width
		if _, gate := gateTo(z.Parent, x, y); gate || zoneAt(z.Parent, x, y) != zone {
			continue
		}
		clear := true
		for dx := -1; dx <= 1; dx++ {
			for dy := -1; dy <= 1; dy++ {
				if !s.walkable(z.Parent, x+dx, y+dy) {
					clear = false
				}
			}
		}
		if !clear {
			continue
		}
		if _, ok := route(grid, base+8, 32, x, y, z.Parent); ok {
			return nxstore.DigSite{Map: z.Parent, X: x, Y: y}, true
		}
	}
	return nxstore.DigSite{}, false
}

func (n *nxConn) dropChart(eid uint32, tick int, mx, my int, side *killSide) {
	n.dropChartFor(eid, tick, mx, my, side, nil)
}

func (n *nxConn) dropChartFor(eid uint32, tick, mx, my int, side *killSide, claim *huntClaim) {
	a := n.act
	cid := a.cid
	if claim != nil {
		cid = claim.owner
	}
	if n.offered&contract.BitMaze == 0 || night.Basis(cid, eid, tick, "field.chart") >= chartDropBP {
		return
	}
	zone := a.zoneKey
	if a.maze.ID != 0 {
		p := a.maze.Site
		zone = zoneAt(p.Map, p.X, p.Y)
	}
	if a.climb != nil {
		zone = "elfwood.blight"
	}
	site, ok := n.s.digSite(zone)
	if !ok {
		return
	}
	if a.climb != nil {
		rev, stored, err := n.s.dir.PickDrop(n.aid, a.cid, n.conn, nxstore.FieldDrop{Tpl: nxstore.FieldChart, Bind: nxstore.BindStarter, Site: site, TowerReward: true})
		if err != nil {
			n.write(wire.MsgReject, rejectBody(0, nil, shopCode(err), 0, 0))
			return
		}
		a.bagRev = rev
		if stored {
			n.notice("行囊已满，野外藏宝图已保存至背包的暂存页。")
		} else {
			n.notice("获得野外藏宝图，查看行囊中的坐标。")
		}
		return
	}
	it := groundItem{Tpl: nxstore.FieldChart, Bind: 1, Site: site, X: mx, Y: my, MapKey: a.mapKey, Owner: a.cid, Party: n.s.parties.partyOf(a.cid)}
	it.protect(claim)
	side.drops = append(side.drops, n.placeLoot(it, int64(tick)))
}

func (a *actor) rollDig(chart nxstore.Holding, zoneMax int, now time.Time, roll func(int) int) nxstore.DigReward {
	n := roll(night.B)
	if n < discoveryBP {
		e := nxstore.MazeEvent{ID: chart.IID, Site: chart.Site}
		if roll(night.B) >= collapseBP {
			deck := []byte("0123456789")
			depth := 1 + roll(len(deck))
			for i := 0; i < depth; i++ {
				j := i + roll(len(deck)-i)
				deck[i], deck[j] = deck[j], deck[i]
			}
			e.Plan = string(deck[:depth])
		}
		e.Expires = deadline(now, e.Plan != "")
		return nxstore.DigReward{Event: e}
	}
	switch {
	case n < 4000:
		k := 31 + roll(5)
		// A chart belongs to its digger. Match the usable hand at the
		// time of digging, with the same named-bow rule as field loot.
		if family := a.replacementFamily(); family != 0 {
			k = family
		} else if a.job >= 1 && a.job <= 6 {
			k = [...]int{0, 1, 3, 2, 4, 5, 6}[a.job]
		}
		return nxstore.DigReward{Tpl: night.Gear(k, max(1, min(a.level, zoneMax, 200))), Grade: 2 + roll(3)}
	case n < 6000:
		return nxstore.DigReward{Tpl: []int{nxstore.GemLife, nxstore.GemSoul, nxstore.GemHarmony}[roll(3)]}
	case n < 8000:
		return nxstore.DigReward{Tpl: 2000031 + roll(6)}
	default:
		return nxstore.DigReward{Tpl: nxstore.GoldCoin}
	}
}

func (n *nxConn) notice(msg string) {
	n.write(wire.MsgText, textBody(n.act.scene, 0, "寻宝", msg))
}

// Return world announcements to the caller for delivery after releasing n.mu.
func (n *nxConn) useTreasure(verb byte, box int64, slot int, iid, rev int64) string {
	a := n.act
	reject := func(code int) string { n.write(wire.MsgReject, rejectBody(0, nil, code, 0, 0)); return "" }
	if n.offered&contract.BitMaze == 0 || n.roadID != 0 || a.hp <= 0 || box != nxstore.BoxBag {
		return reject(contract.CodePhase)
	}
	if verb == 17 {
		coin, wrev, bag, err := n.s.dir.ExchangeGold(n.aid, a.cid, n.conn, iid, rev, slot)
		if err != nil {
			return reject(shopCode(err))
		}
		a.coins, a.walletRev, a.bagRev = coin, wrev, bag
		n.writeSnapshot()
		n.notice("金币 ×1 已兑换为 1000 AQUA")
		return ""
	}
	h, ok := n.holding(iid)
	if !ok || h.Tpl != nxstore.FieldChart || h.Container != nxstore.BoxBag || h.Slot != slot || h.Rev != rev {
		return reject(contract.CodeRevision)
	}
	p := h.Site
	z, ok := n.s.wildZone(zoneAt(p.Map, p.X, p.Y))
	if !ok || a.climb != nil || a.layer != 0 || a.mapKey != p.Map || a.x != p.X || a.y != p.Y || !n.s.walkable(p.Map, p.X, p.Y) {
		return reject(contract.CodeRange)
	}
	reward := a.rollDig(h, z.Hi, time.Now(), rand.IntN)
	bag, stored, err := n.s.dir.Dig(n.aid, a.cid, n.conn, h, reward)
	if err != nil {
		return reject(shopCode(err))
	}
	a.bagRev = bag
	if reward.Event.ID != 0 {
		n.s.fieldMu.Lock()
		n.s.installEvent(reward.Event)
		n.s.fieldMu.Unlock()
	}
	n.writeSnapshot()
	if reward.Tpl != 0 {
		for _, item := range n.s.pack.Items {
			if item.ID == reward.Tpl {
				msg := "挖到了" + item.Name + " ×1"
				if stored {
					msg += "，已送至暂存，满页时排队显示。"
				}
				n.notice(msg)
				break
			}
		}
		return ""
	}
	if reward.Event.Plan == "" {
		return fmt.Sprintf("%s（%d）在%s不小心挖塌了迷宫，愤怒的BOSS正在四处游荡！", a.name, a.cid, z.Name)
	}
	return fmt.Sprintf("%s（%d）在%s（%d，%d）发现了 %d 层迷宫，入口开放至下周一零点。", a.name, a.cid, z.Name, p.X, p.Y, len(reward.Event.Plan))
}
