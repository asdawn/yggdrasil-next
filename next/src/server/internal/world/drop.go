// drop.go — P1 掉落实体（kind=4）：击杀 roll、首拾保护、限时消失、拾取入包。
// 数值依据：drops.toml（04 号 §3 IR/独立 roll；02 号 §5 拾取保护）。
// 纪律：增删仍走 aoiTick（标记 Dead 后由视野 diff 广播 entity_del，≥2 tick 后物理回收）；
//
//	掉落实体 Model = items.id（客户端 registry 直接查表渲染，勿与职业/怪物 model 段混用）。
package world

import (
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/gen"
)

// 掉落实体错误码（0x2xxx 段续 P0 的 11~14）
const (
	ErrNotEnoughGold   uint16 = 15
	ErrShopUnknown     uint16 = 16
	ErrDropProtected   uint16 = 17
	ErrSeasonLocked    uint16 = 18
	ErrNeedMaterial    uint16 = 19
	ErrAlreadyLearned  uint16 = 20
	ErrSkillNotLearned uint16 = 21
)

const dropTTLS = 90 // 落地存续 90s（保护期后继续可拾，超时消失）

type DropData struct {
	itemID     int
	plus       int
	dur        int // P6 B6-3：随掉落一起走的**已损耗**耐久（否则丢地上再捡=免费修装）
	qty        int
	owner      uint32 // 首拾玩家 eid；0=公共（丢弃物）
	protUntil  int64  // 保护截止 tick
	partyID    uint32 // P3：击杀者当时所在队（0=无队）
	partyUntil int64  // P3：队伍共拾截止 tick
	ttlUntil   int64  // 消失 tick
	goneAt     int64  // >0 = 已标记 Dead 的 tick（物理回收延迟 2 tick 等 del 广播）
}

// spawnDrop 在 (x,y) 生成掉落实体（tick/命令 goroutine 内调用）。owner=nil → 公共掉落。
func (m *Map) spawnDrop(x, y float64, itemID, plus, dur, qty int, owner *Entity) *Entity {
	snap := m.spec.Get()
	it := snap.ItemByID(itemID)
	if it == nil || qty <= 0 {
		return nil
	}
	if it.Stack > 0 && qty > it.Stack {
		qty = it.Stack
	}
	t := int64(m.tickNo.Load())
	protect := int64(snap.Drops.Pickup.FirstS) * int64(hz(m))
	m.mu.Lock()
	eid := m.allocEID(KindDrop)
	m.mu.Unlock()
	name := it.Name
	if plus > 0 {
		name += "+" + itoa(plus)
	}
	sx, sy := m.freeSpotNear(x, y, 1.5)
	e := &Entity{
		EID: eid, Kind: KindDrop, Name: name, Model: uint16(itemID),
		// P5：掉落点强制可走（墙沿重采）——落进阻挡格里=永久捡不到的死账
		X: sx, Y: sy, Dir: 8,
		drop: &DropData{itemID: itemID, plus: plus, dur: dur, qty: qty, owner: 0,
			protUntil: t + protect, ttlUntil: t + dropTTLS*int64(hz(m))},
	}
	if owner != nil {
		e.drop.owner = owner.EID
		// P3 队伍掉落保护：killer 在队 → 队内成员在 party_s 窗口内均可拾
		if m.mgr != nil {
			if pid := m.mgr.PartyIDOf(owner.Name); pid != 0 {
				e.drop.partyID = pid
				e.drop.partyUntil = t + int64(snap.Drops.Pickup.PartyS)*int64(hz(m))
			}
		}
	} else {
		e.drop.protUntil = t // 公共掉落无保护
	}
	m.mu.Lock()
	m.entities[eid] = e
	m.order = append(m.order, eid)
	m.mu.Unlock()
	return e
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [8]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// removeDrop 标记消失（下 2 tick 物理回收；del 广播由 aoiTick 的 Dead 分支完成）。
func (m *Map) removeDrop(d *Entity) {
	if d.Kind != KindDrop || d.Dead {
		return
	}
	d.Dead = true
	d.drop.goneAt = int64(m.tickNo.Load())
}

// dropTick 超时清理 + 回收已标记实体。
func (m *Map) dropTick(t int64) {
	var doomed []*Entity
	m.mu.RLock()
	for _, id := range m.order {
		e := m.entities[id]
		if e == nil || e.Kind != KindDrop {
			continue
		}
		if e.drop.goneAt > 0 {
			if t >= e.drop.goneAt+2 {
				doomed = append(doomed, e)
			}
		} else if t > e.drop.ttlUntil {
			e.Dead = true
			e.drop.goneAt = t
		}
	}
	m.mu.RUnlock()
	m.removeEntities(doomed)
}

func (m *Map) removeEntities(es []*Entity) {
	if len(es) == 0 {
		return
	}
	m.mu.Lock()
	for _, e := range es {
		delete(m.entities, e.EID)
		for i, id := range m.order {
			if id == e.EID {
				m.order = append(m.order[:i], m.order[i+1:]...)
				break
			}
		}
	}
	m.mu.Unlock()
}

// tryPickup act=10：拾取掉落实体（距离 ≤2.5；首拾保护期内非主人拒绝）。
func (m *Map) tryPickup(p *Entity, dropEid uint32) {
	m.mu.RLock()
	d := m.entities[dropEid]
	m.mu.RUnlock()
	if d == nil || d.Kind != KindDrop || d.Dead {
		bagErr(p, ErrItemUnknown, "无此掉落")
		return
	}
	if dist(p, d) > 2.5 {
		bagErr(p, ErrItemUnknown, "距离过远")
		return
	}
	t := int64(m.tickNo.Load())
	if t < d.drop.protUntil && d.drop.owner != 0 && d.drop.owner != p.EID {
		if !(d.drop.partyID != 0 && m.mgr != nil &&
			m.mgr.PartyIDOf(p.Name) == d.drop.partyID && t < d.drop.partyUntil) {
			bagErr(p, ErrDropProtected, "首拾保护中")
			return
		}
	}
	if !m.addToBagDur(p, d.drop.itemID, d.drop.plus, d.drop.dur, d.drop.qty) {
		bagErr(p, ErrBagFull, "背包已满")
		return
	}
	m.removeDrop(d)
}

// rollDrops 击杀掉落（killer 为玩家时）：主装备池 IR + 独立材料 roll + 金币。
// 返回生成件数（GM/测试断言用）。
func (m *Map) rollDrops(mob, killer *Entity) int {
	snap := m.spec.Get()
	mspec := mob.mob.spec
	spawned := 0
	luckPct := snap.Drops.PostRoll.LuckPct
	pool := snap.EquipPoolDrop(mspec.Level)

	// P6 B6-6 区域 Boss 宝箱池（04 号 §3.1"必出 2 件 + 概率池 1 件"）：必出段在这里，
	// 概率段就是下面原有的 IR 主池 roll，两段相加才等于文档那一句话。
	// 世界 Boss 不走这条路：它的产出唯一经伤害榜的盒（见 boss.go:settleWorldBoss），
	// 否则"衡光羽唯一产地"这种稀缺承诺会被主池 random 漏掉。
	if mspec.Boss && !mspec.WorldBoss {
		for i := 0; i < snap.Drops.BossBox.RegionGuaranteed && len(pool) > 0; i++ {
			if d := m.dropNear(mob, pool[m.rng.Intn(len(pool))].ID, killer); d != nil {
				spawned++
			}
		}
	}

	// 主装备池：怪表 ir_permil（‰）× 精英/Boss 倍率
	ir := mspec.IRPermil
	if ir <= 0 {
		ir = 160
	}
	if mspec.Boss {
		ir = int(float64(ir) * max1(snap.Drops.Mult.BossDropMult))
	} else if mspec.Elite {
		ir = int(float64(ir) * max1(snap.Drops.Mult.EliteDropMult))
	}
	n := 1
	if luckPct > 0 && m.rng.Intn(100) < luckPct {
		n++
	}
	if m.rng.Intn(1000) < ir {
		for i := 0; i < n && len(pool) > 0; i++ {
			if d := m.dropNear(mob, pool[m.rng.Intn(len(pool))].ID, killer); d != nil {
				spawned++
			}
		}
	}

	// 独立材料 roll（与主池并行，万分比；精英专属行优先 elite_rate_wan）
	season := snap.Config.Season
	isEliteOrBoss := mspec.Elite || mspec.Boss
	for _, r := range snap.Drops.Roll {
		// C2-2：max_level 是真闸——任务料（兽牙）只该掉给低段玩家，高段再刷低图不再出。
		if r.Season > season || mspec.Level < r.MinLevel || (r.MaxLevel > 0 && mspec.Level > r.MaxLevel) {
			continue
		}
		p := r.RateWan
		if isEliteOrBoss && r.EliteRateWan > 0 {
			p = r.EliteRateWan
		}
		// P6 B6-5：boss_guaranteed 此前只写在表里没人读（"区域 Boss 必掉"是 04 号 §3.2 的原话）。
		// 只对 Boss 开必出，不让精英也免 roll，否则 elite_rate_wan 那条曲线白写。
		forced := r.BossGuaranteed && mspec.Boss
		if !forced {
			if p <= 0 || m.rng.Intn(10000) >= p {
				continue
			}
		}
		itemID := m.rollItemID(&r, killer)
		if itemID == 0 {
			continue
		}
		if d := m.dropNear(mob, itemID, killer); d != nil {
			spawned++
		}
	}
	return spawned
}

// dropNear 在实体脚下抖一格生成掉落，owner 拿首拾保护；挂机端（autopick）顺手拾取。
// rollDrops 与 rollBossBox 共用这一条，避免"盒里的东西不会被自动拾取"这种口径分叉。
func (m *Map) dropNear(e *Entity, itemID int, owner *Entity) *Entity {
	dx := (m.rng.Float64() - 0.5) * 1.5
	dy := (m.rng.Float64() - 0.5) * 1.5
	d := m.spawnDrop(e.X+dx, e.Y+dy, itemID, 0, 0, 1, owner)
	if d != nil && owner != nil && owner.autopick {
		m.tryPickup(owner, d.EID)
	}
	return d
}

// rollItemID roll 行 → 物品 id。特殊 key "skill_book" = 按领取人职业随机一本（01 号 §5 书价阶梯）。
func (m *Map) rollItemID(r *dataspec.DropRoll, who *Entity) int {
	snap := m.spec.Get()
	if r.Key == "skill_book" {
		cls := 0
		if who != nil && who.char != nil {
			cls = who.char.ClassID
		}
		books := snap.BooksForClass(cls)
		if len(books) == 0 {
			return 0
		}
		return books[m.rng.Intn(len(books))].ID
	}
	if it := snap.ItemByKey(r.Key); it != nil {
		return it.ID
	}
	return 0
}

// killGold 击杀金币（drops.toml [zen]：怪等级 × zen_per_level 区间随机）。
// 抽出来是因为世界 Boss 走单独结算分支（boss.go）也要发金币，两处各写一遍区间式
// 迟早一边改了另一边忘。
func (m *Map) killGold(spec *dataspec.Monster) int64 {
	snap := m.spec.Get()
	zmin, zmax := snap.Drops.Zen.PerLevelMin, snap.Drops.Zen.PerLevelMax
	if zmax < zmin {
		zmax = zmin
	}
	return int64(spec.Level) * int64(zmin+m.rng.Intn(zmax-zmin+1))
}

func max1(v float64) float64 {
	if v < 1 {
		return 1
	}
	return v
}

// dropInfoMsg 供测试断言/后续 UI（暂未接协议——掉落实体经 entity_add 下发）。
var _ = gen.MsgEntityAdd
