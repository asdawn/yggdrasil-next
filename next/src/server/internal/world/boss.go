// boss.go — P6 B6-6 世界 Boss：伤害账、按份额分经验、伤害榜发盒、全服公告。
//
// 为什么必须在这一批做而不是"B7 再说"：config.toml 的 [world_boss] 三个键从写进表那天起
// 就没有任何消费者（B6 审计已列为死配置），而 monsters.toml 的世界 Boss 一旦被刷出来，
// 结算就退化成"普通怪打法"——谁补刀谁独吞，2 小时刷新毫无意义，04 号 §3.1 承诺的
// "伤害前 10 名各 1 盒 + 尾刀 1 盒"完全不存在。补上这条，世界 Boss 才配叫社交事件。
//
// 三条口径（都写死在本文件，表只给数）：
//   - 经验：基准经验 × [exp_mult].world_boss_party，按**伤害份额**分配，不按人头，
//     也不吃普通怪那条"同队 50% 分享"。理由：世界 Boss 的价值在于"参与"，
//     补刀在 10 人混战里是随机事件，按补刀发等于按彩票发。
//   - 掉落：伤害榜前 [world_boss].loot_rank_top 名各 1 盒 + 尾刀 1 盒；盒内容见
//     drops.toml [boss_box]，材料走 [[roll]].boss_box_rate_wan（技能书 30%）。
//     世界 Boss **不走普通主池 roll**：产出唯一经盒，才能守住"衡光羽唯一产地"这种稀缺承诺。
//   - 公告：现身/刷新/被击杀都全服广播（style 2 大公告）。没有公告的世界 Boss
//     在 256×256 的图里等于不存在。
package world

import (
	"fmt"
	"math"
	"sort"
)

// announceWorldBoss 全服公告。m.mgr 在单图测试里是 nil（Notice 走 Manager 的出口目录），守卫掉。
func (m *Map) announceWorldBoss(e *Entity, verb string) {
	if m.mgr == nil || e == nil || e.mob == nil || !e.mob.spec.WorldBoss {
		return
	}
	snap := m.spec.Get()
	name := m.Key
	if mp := snap.MapByKey(m.Key); mp != nil && mp.Name != "" {
		name = mp.Name
	}
	m.mgr.Notice(fmt.Sprintf("世界 Boss「%s」%s：%s 图 %d 格外，伤害前 %d 名各得一盒",
		e.Name, verb, name, m.bossBandDist(e), snap.Config.WorldBoss.LootRankTop), 2, 12)
}

// bossBandDist 公告里的"几格外"= 它到本图入图落点的距离（格）。
// 曾经直接印 homeY（Y 坐标），玩家读到的"44 格外"其实是纵坐标——世界 Boss 的
// 玩法入口就是这条公告，距离口径错了等于告诉人"往图的下边走"。
func (m *Map) bossBandDist(e *Entity) int {
	return int(math.Round(math.Hypot(e.mob.homeX-m.Birth[0], e.mob.homeY-m.Birth[1])))
}

// rollBossBox 在 Boss 脚下掉一盒：[boss_box].world_items 件装备池 + 带 boss_box_rate_wan
// 的材料 roll（同样吃 season/min_level 闸，不让低级世界 Boss 提前掉赛季限定料）。
// owner 决定首拾保护归属（02 号 §5：首拾 5s / 队伍 10s），所以盒是"发给人的"而不是满地乱掉。
func (m *Map) rollBossBox(boss, owner *Entity) int {
	if boss == nil || boss.mob == nil || owner == nil {
		return 0
	}
	snap := m.spec.Get()
	lv := boss.mob.spec.Level
	n := 0
	if pool := snap.EquipPoolDrop(lv); len(pool) > 0 {
		for i := 0; i < snap.Drops.BossBox.WorldItems; i++ {
			if d := m.dropNear(boss, pool[m.rng.Intn(len(pool))].ID, owner); d != nil {
				n++
			}
		}
	}
	season := snap.Config.Season
	for _, r := range snap.Drops.Roll {
		// C2-2：max_level 与击杀掉落同口径（boss 盒也按 boss 等级过滤任务料）。
		if r.BossBoxRateWan <= 0 || r.Season > season || lv < r.MinLevel || (r.MaxLevel > 0 && lv > r.MaxLevel) {
			continue
		}
		if m.rng.Intn(10000) >= r.BossBoxRateWan {
			continue
		}
		itemID := m.rollItemID(&r, owner)
		if itemID == 0 {
			continue
		}
		if d := m.dropNear(boss, itemID, owner); d != nil {
			n++
		}
	}
	return n
}

// settleWorldBoss 世界 Boss 死亡结算（killEntity 里走这一条，跳过普通怪的经验与掉落路径）。
// 返回 (发盒数, 参与人数) 供测试与断言；份额取整误差归尾刀者（不然 10 人分 1 点经验会凭空蒸发）。
func (m *Map) settleWorldBoss(boss, killer *Entity) (int, int) {
	snap := m.spec.Get()
	cfg := snap.Config
	md := boss.mob
	if md == nil || !md.spec.WorldBoss {
		return 0, 0
	}
	// 基准经验用尾刀者的等级算（压级/新手红利沿用 MobKillExp 的既有口径），再乘参与倍率。
	base := MobKillExp(md.spec, killer.Level, cfg, cfg.ExpMult.Elite,
		killer.Level <= cfg.ExpFormula.NewbieBuffLevel)
	mult := cfg.ExpMult.WorldBossParty
	if mult < 1 {
		mult = 1
	}
	pool := int64(float64(base) * mult)

	type part struct {
		eid uint32
		dmg int64
	}
	parts := make([]part, 0, len(md.dmg))
	for eid, d := range md.dmg {
		if p := m.entities[eid]; p != nil && p.Kind == KindPlayer && d > 0 {
			parts = append(parts, part{eid, d})
		}
	}
	// 同伤害按 eid 定序：结算必须可复现（协议一致性锚，随机 map 序会让两次跑分不同）
	sort.Slice(parts, func(i, j int) bool {
		if parts[i].dmg != parts[j].dmg {
			return parts[i].dmg > parts[j].dmg
		}
		return parts[i].eid < parts[j].eid
	})

	boxes := 0
	rank := cfg.WorldBoss.LootRankTop
	if rank < 1 {
		rank = 1
	}
	total := md.dmgTotal // 公告里还要用（下面清账）
	killerGot := false
	if len(parts) == 0 || total <= 0 {
		// 没人记账（GM 直接置死、或纯环境伤害致死）：尾刀者独吞份额，盒照发尾刀一盒。
		m.addExp(killer, pool)
		if m.rollBossBox(boss, killer) > 0 {
			boxes++
		}
	} else {
		given := int64(0)
		for i, p := range parts {
			e := m.entities[p.eid]
			share := pool * p.dmg / total
			if share > 0 {
				m.addExp(e, share)
				given += share
			}
			if i < rank {
				if m.rollBossBox(boss, e) > 0 {
					boxes++
				}
			}
			if p.eid == killer.EID {
				killerGot = true
			}
		}
		if rest := pool - given; rest > 0 {
			m.addExp(killer, rest) // 取整余数给尾刀者，否则 10 人分账会凭空蒸发几点经验
		}
		if !killerGot {
			if m.rollBossBox(boss, killer) > 0 {
				boxes++
			}
		}
	}
	// 清账（下一轮 2h 从零开始）+ 公告
	for k := range md.dmg {
		delete(md.dmg, k)
	}
	md.dmgTotal = 0

	if m.mgr != nil {
		name := m.Key
		if mp := snap.MapByKey(m.Key); mp != nil && mp.Name != "" {
			name = mp.Name
		}
		lead := "—"
		pct := 0
		if len(parts) > 0 {
			if e := m.entities[parts[0].eid]; e != nil {
				lead = e.Name
			}
			pct = int(parts[0].dmg * 100 / max64(total, 1))
		}
		m.mgr.Notice(fmt.Sprintf("世界 Boss「%s」在%s被 %s 击败！伤害第一 %s（%d%%），共 %d 人参战分盒 %d 份",
			md.spec.Name, name, killer.Name, lead, pct, len(parts), boxes), 2, 12)
	}
	return boxes, len(parts)
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
