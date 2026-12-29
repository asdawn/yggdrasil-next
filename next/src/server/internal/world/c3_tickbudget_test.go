// c3_tickbudget_test.go — C3 补测：Map.tick **逐段耗时表**（TODO「tick 预算分解基准」的交付物）。
//
// /stats 只有整拍 P99——"草原卡了"说不出**哪一段**卡。本测试按 run() 的分段顺序
// （cmds→pumpQueue→step→mobAI→combat→mobSkill→dot→pkDecay→buff→drop→susp→aoi→sync→save）
// 逐段计时，复现压测口径：每图 25 人（200÷8 图）+ 真表满布点怪 + 每拍 8 条混合指令。
// 用**手搓图 + 直调分段**而不是起 8 个 actor：actor 的 sleep 会把空闲混进读数，
// 直调才是纯工作量；且与 -race 兼容（无并发读写）。
// 断言只钉"灾难线"（均值 ≤ 半帧预算 25ms，机器再慢也不该破），数字本身出成
// test/load/tick_budget.md 供 TODO 归档——慢段是谁，看表不猜。
package world

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"reliquia/server/internal/repo"
)

// benchSink 黑洞下行：只计数不解码（noteSink 的解码会把 sync 段测成"编+解"两段成本）。
type benchSink struct{ n int }

func (s *benchSink) Send(uint16, []byte) { s.n++ }
func (s *benchSink) Tier() uint8         { return 0 }
func (s *benchSink) SetMap(*Map)         {}
func (s *benchSink) SetEID(uint32)       {}

var c3BudgetMaps = []string{"royalia", "grassland", "cave", "frostvalley", "elfwood", "tower", "sands", "wasteland"}

// c3BudgetMap 真表图 + 布点 + NPC/传送口 + 25 名压测口径玩家（围在怪堆附近，让 mobAI 真追真打）。
func c3BudgetMap(t *testing.T, key string, players int) (*Map, []*Entity, []uint32) {
	t.Helper()
	m := b66SeededMap(t, key)
	m.susp = map[string]*Entity{}
	m.byCred = map[string]*Entity{}
	m.seedNPCs()
	m.seedPortals()

	var mobEIDs []uint32
	var mobPos [][2]float64
	for _, eid := range m.order {
		if e := m.entities[eid]; e != nil && e.Kind == KindMonster && !e.Dead {
			mobEIDs = append(mobEIDs, eid)
			mobPos = append(mobPos, [2]float64{e.X, e.Y})
		}
	}
	rnd := rand.New(rand.NewSource(11))
	snap := m.spec.Get()
	cls := classByKey(t, snap, "warrior")
	es := make([]*Entity, 0, players)
	for i := 0; i < players; i++ {
		e := newPlayerEnt(cls, m.spec)
		name := fmt.Sprintf("Bench%d", i)
		e.Name, e.char.Name = name, name
		e.char.Level = 80
		e.EID = m.allocEID(KindPlayer)
		e.sink = &benchSink{}
		e.recalc(m)
		e.HP, e.MP = e.MaxHP, e.MaxMP
		// 落在随机怪附近 ±6 格（找不到怪就出生点）：仇恨/追击/近战都在射程内才测得出 combat
		x, y := m.Birth[0], m.Birth[1]
		if len(mobPos) > 0 {
			p := mobPos[rnd.Intn(len(mobPos))]
			for tries := 0; tries < 24; tries++ {
				nx, ny := p[0]+float64(rnd.Intn(13)-6), p[1]+float64(rnd.Intn(13)-6)
				if m.walkable(nx, ny) {
					x, y = nx, ny
					break
				}
			}
		}
		e.X, e.Y = x, y
		m.mu.Lock()
		m.entities[e.EID] = e
		m.order = append(m.order, e.EID)
		m.byCred[normCredSafe(name)] = e
		m.mu.Unlock()
		es = append(es, e)
	}
	return m, es, mobEIDs
}

// normCredSafe 与 store.NormCred 同口径的最小版（测试只放 ASCII 名，够用）。
func normCredSafe(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

var c3SegOrder = []string{"cmds", "pumpQueue", "step", "mobAI", "combatTick", "mobSkillTick",
	"dotTick", "pkDecayTick", "buffTick", "dropTick", "suspTick", "aoiTick", "broadcastSync", "saveDirty"}

const (
	c3WarmTicks = 20
	c3RunTicks  = 200
	c3Players   = 25
)

// TestC3TickBudgetBreakdown 出表 + 灾难线断言。GO_TEST 快（8 图 × 220 拍，秒级）。
func TestC3TickBudgetBreakdown(t *testing.T) {
	type row struct {
		key        string
		seg        []time.Duration
		segMax     []time.Duration // 每段单次最贵一拍（毛刺定位：均值健康但峰值 20ms+ 时看谁在抖）
		total      time.Duration
		maxTick    time.Duration
		maxTickSeg string
		mobs, plys int
	}
	rows := make([]row, 0, len(c3BudgetMaps))
	for _, key := range c3BudgetMaps {
		m, es, mobEIDs := c3BudgetMap(t, key, c3Players)
		acc := make(map[string]time.Duration, len(c3SegOrder))
		mx := make([]time.Duration, len(c3SegOrder))
		rnd := rand.New(rand.NewSource(23))
		var total, maxTick time.Duration
		r := row{key: key, plys: len(es), mobs: len(mobEIDs), seg: make([]time.Duration, len(c3SegOrder))}
		measure := func(name string, f func()) {
			t0 := time.Now()
			f()
			d := time.Since(t0)
			acc[name] += d
			for i, n := range c3SegOrder {
				if n == name && d > mx[i] {
					mx[i] = d
				}
			}
		}
		for tk := int64(1); tk <= c3WarmTicks+c3RunTicks; tk++ {
			t0 := time.Now()
			m.tickNo.Store(uint64(tk))
			// ① 指令批：每拍 8 条，移动/攻击 5:3（与挂机+练级混合流近似）
			measure("cmds", func() {
				for i := 0; i < 8; i++ {
					e := es[rnd.Intn(len(es))]
					if rnd.Intn(8) < 5 || len(mobEIDs) == 0 {
						m.handle(cmd{kind: cmdMove, eid: e.EID, dir: uint8(rnd.Intn(8))})
					} else {
						m.handle(cmd{kind: cmdAction, eid: e.EID, act: 1, target: mobEIDs[rnd.Intn(len(mobEIDs))]})
					}
				}
			})
			measure("pumpQueue", m.pumpQueue)
			measure("step", m.step)
			measure("mobAI", func() { m.mobAI(tk) })
			measure("combatTick", func() { m.combatTick(tk) })
			measure("mobSkillTick", func() { m.mobSkillTick(tk) })
			measure("dotTick", func() { m.dotTick(tk) })
			measure("pkDecayTick", func() { m.pkDecayTick(tk) })
			measure("buffTick", func() { m.buffTick(tk) })
			measure("dropTick", func() { m.dropTick(tk) })
			measure("suspTick", m.suspTick)
			measure("aoiTick", m.aoiTick)
			measure("broadcastSync", m.broadcastSync)
			if tk%100 == 0 { // 与 run() 同频：5s@20Hz 一次脏存档
				measure("saveDirty", m.saveDirty)
			}
			if tk > c3WarmTicks {
				d := time.Since(t0)
				total += d
				if d > maxTick {
					maxTick = d
				}
			}
		}
		for i, name := range c3SegOrder {
			r.seg[i] = acc[name] / time.Duration(c3RunTicks)
		}
		r.total = total / time.Duration(c3RunTicks)
		r.maxTick = maxTick
		r.segMax = mx
		best := time.Duration(-1)
		for i, d := range mx {
			if d > best {
				best = d
				r.maxTickSeg = fmt.Sprintf("%s=%.0fus", c3SegOrder[i], float64(d.Microseconds()))
			}
		}
		rows = append(rows, r)
		m.mu.Lock()
		m.order = nil
		m.mu.Unlock()
	}

	// ---- 出表（µs/拍，均摊）----
	var sb strings.Builder
	sb.WriteString("# Map.tick 预算分解（C3 基准，25 玩家/图 + 真表布点，20Hz 直调分段）\n\n")
	sb.WriteString("| map | 怪 | " + strings.Join(c3SegOrder, " | ") + " | 合计/拍 | 峰值单拍 | 毛刺段(单次最贵) |\n")
	sb.WriteString("|---|---:|" + strings.Repeat("---:|", len(c3SegOrder)+3) + "\n")
	for _, r := range rows {
		fmt.Fprintf(&sb, "| %s | %d |", r.key, r.mobs)
		for _, d := range r.seg {
			fmt.Fprintf(&sb, " %.0f |", float64(d.Microseconds()))
		}
		fmt.Fprintf(&sb, " **%.0f** | %.0f | %s |\n", float64(r.total.Microseconds()), float64(r.maxTick.Microseconds()), r.maxTickSeg)
	}
	dir := filepath.Join(repo.Root(), "src", "test", "load")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "tick_budget.md")
	if err := os.WriteFile(out, []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Log("各段均摊(µs/拍) 详表已写 " + filepath.FromSlash("test/load/tick_budget.md"))
	for _, r := range rows {
		parts := make([]string, 0, len(c3SegOrder))
		for i, d := range r.seg {
			if d > 0 {
				parts = append(parts, fmt.Sprintf("%s=%.0f", c3SegOrder[i], float64(d.Microseconds())))
			}
		}
		t.Logf("%-12s 合计=%6.0fus 峰值=%6.0fus 毛刺段=%s | %s", r.key,
			float64(r.total.Microseconds()), float64(r.maxTick.Microseconds()), r.maxTickSeg, strings.Join(parts, " "))
	}

	// ---- 灾难线：均值不得超过半帧预算（50ms/2）。真机慢是另一回事（F0 裸机项），这里拦的是算法级退化 ----
	for _, r := range rows {
		if r.total > 25*time.Millisecond {
			t.Errorf("图 %s 均值 %.2fms > 25ms 灾难线，分段：%v", r.key, float64(r.total.Microseconds())/1000, r.seg)
		}
	}
	// 表本身自洽：分段之和应与整拍均值同量级（直调不含 sleep，允许 ±40% 计时噪声）
	for _, r := range rows {
		var sum time.Duration
		for _, d := range r.seg {
			sum += d
		}
		if sum > r.total*14/10 || sum*10 < r.total*6 {
			t.Errorf("图 %s 分段和 %v 与整拍 %v 背离，分段有漏计/重计", r.key, sum, r.total)
		}
	}
}

// TestC3TickBudgetTopSegSanity 语义钉：最贵段应是"工作量诚实"的段（sync/mobAI/aoi/combat 之一），
// 若 pkDecay/buff/drop 这类空转段登顶，说明有 O(n²) 或每拍全量重建混进来了。
func TestC3TickBudgetTopSegSanity(t *testing.T) {
	if testing.Short() {
		t.Skip("short")
	}
	m, _, _ := c3BudgetMap(t, "grassland", c3Players)
	acc := map[string]time.Duration{}
	tk := int64(0)
	for round := 0; round < 120; round++ {
		tk++
		for _, pair := range []struct {
			name string
			f    func()
		}{
			{"step", m.step}, {"mobAI", func() { m.mobAI(tk) }}, {"combatTick", func() { m.combatTick(tk) }},
			{"aoiTick", m.aoiTick}, {"broadcastSync", m.broadcastSync},
			{"pkDecayTick", func() { m.pkDecayTick(tk) }}, {"buffTick", func() { m.buffTick(tk) }},
			{"dropTick", func() { m.dropTick(tk) }}, {"suspTick", m.suspTick},
		} {
			t0 := time.Now()
			pair.f()
			acc[pair.name] += time.Since(t0)
		}
	}
	names := make([]string, 0, len(acc))
	for n := range acc {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool { return acc[names[i]] > acc[names[j]] })
	t.Logf("grassland 段耗时降序：%s", strings.Join(names, " > "))
	switch names[0] {
	case "broadcastSync", "mobAI", "aoiTick", "combatTick", "step":
	default:
		t.Errorf("最贵段是 %s，空转类段登顶=疑似每拍全量重建", names[0])
	}
}
