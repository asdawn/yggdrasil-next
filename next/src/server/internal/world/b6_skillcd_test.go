// b6_skillcd_test.go — P6 B6-2 逐技能 delay/cooldown 验收（判据：两技能冷却曲线不同）。
//
// 手法沿用 b6_pvp_test.go：手搭一张**真实 dataspec 图**、自己拨 m.tickNo，把"拍序"变成可断言的量。
// 为什么不走 actor：CD 是 unix ms、硬直是 tick，走真线程时两者都得靠 sleep 对齐，
// 测出来的是线程调度而不是规则。跨图那条（跳图保 CD）例外——它必须过真 performJump 链路。
package world

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/gen"
)

// cdEnt 造一个"四槽全学会"的玩家（不然 act=2 先被 err21 技能未学习挡掉，测不到节奏）。
func cdEnt(t *testing.T, m *Map, name string, x, y float64) (*Entity, *noteSink) {
	t.Helper()
	e, snk := pvpEnt(t, m, name, 150, x, y)
	e.char.Skills = 0b1111
	return e, snk
}

// cdMob 在玩家脚边放一只打不死的怪。
// 为什么要"打不死"：怪一倒，后续 act=2 会在"无目标"处静默返回，
// 于是"第二槽有没有进 CD"就永远测不到——这是最容易假绿的点。
func cdMob(t *testing.T, m *Map, e *Entity) *Entity {
	t.Helper()
	snap := m.spec.Get()
	var pick *dataspec.Monster
	for i := range snap.Monsters.Monster {
		if mo := &snap.Monsters.Monster[i]; pick == nil || mo.HP > pick.HP {
			pick = mo
		}
	}
	if pick == nil {
		t.Fatal("monsters.toml 空表")
	}
	m.putMob(pick, e.X+1, e.Y, 0)
	for _, o := range m.entitiesSnapshot() {
		if o.Kind == KindMonster && o.Name == pick.Name {
			o.HP, o.MaxHP = 1<<24, 1<<24
			return o
		}
	}
	t.Fatalf("脚边怪未入表（%s）", pick.Name)
	return nil
}

// skillOf 取职业表第 slot 槽（1 基）。断言全部读表，不写死数字：改表即改期望。
func skillOf(t *testing.T, key string, slot int) dataspec.Skill {
	t.Helper()
	c := loadRepoSpec(t).Get().ClassByKey(key)
	if c == nil {
		t.Fatalf("classes.toml 缺职业 %s", key)
	}
	if slot < 1 || slot > len(c.Skills) {
		t.Fatalf("%s 只有 %d 个技能，取第 %d 槽", key, len(c.Skills), slot)
	}
	return c.Skills[slot-1]
}

// mapHasPlayer 按名字查（跳图会重分配 EID，比对 EID 既不稳也有竞态）。
func mapHasPlayer(m *Map, name string) bool {
	for _, o := range m.entitiesSnapshot() {
		if o.Kind == KindPlayer && o.Name == name {
			return true
		}
	}
	return false
}

// TestB62PerSlotCurvesDiffer 判据本体：同一次施法，两槽的 CD 与硬直各自按表走。
func TestB62PerSlotCurvesDiffer(t *testing.T) {
	m := pvpMap(t, "grassland")
	e, snk := cdEnt(t, m, "Curver", 40, 40)
	cdMob(t, m, e)
	s1 := skillOf(t, "warrior", 1) // 裂斩 cd 900 / delay 0
	s2 := skillOf(t, "warrior", 2) // 旋风扫 cd 2600 / delay 240
	if s1.CdMs == s2.CdMs {
		t.Fatalf("表里两槽 CD 同档（%d），逐技能节奏没落地", s1.CdMs)
	}

	m.tickNo.Store(0)
	mp0 := e.MP
	m.castSkill(e, 1, 0)
	if e.MP != mp0-s1.MP {
		t.Fatalf("裂斩没扣 MP：%d → %d", mp0, e.MP)
	}
	if e.cast != 0 {
		t.Errorf("瞬发技（delay=0）却产生公共硬直：e.cast=%d", e.cast)
	}
	for _, c := range snk.errCodes() {
		if c == gen.ErrSkillCool {
			t.Fatal("首次施法就被判冷却中")
		}
	}
	cds := snk.skillCds()
	if len(cds) != 1 || cds[0].Slot != 1 || cds[0].CdMs != uint32(s1.CdMs) {
		t.Fatalf("skill_cd 帧不对：%+v，want 槽1/cd %d", cds, s1.CdMs)
	}
	if d := e.cdUntil(1) - time.Now().UnixMilli(); d < int64(s1.CdMs)-150 || d > int64(s1.CdMs)+150 {
		t.Errorf("裂斩 CD 剩余 %dms，期望 ≈%d", d, s1.CdMs)
	}

	// 第二槽：CD 更长，且带可见硬直（240ms → 5 tick @20Hz）
	m.tickNo.Store(1)
	m.castSkill(e, 2, 0)
	d1 := e.cdUntil(1) - time.Now().UnixMilli()
	d2 := e.cdUntil(2) - time.Now().UnixMilli()
	if d2 <= d1 {
		t.Errorf("两槽冷却曲线相同（槽1=%dms 槽2=%dms），判据未达成", d1, d2)
	}
	if want := int64(s2.CdMs); d2 < want-150 || d2 > want+150 {
		t.Errorf("旋风扫 CD 剩余 %dms，期望 ≈%d", d2, want)
	}
	if e.cast != 1+5 {
		t.Errorf("旋风扫硬直终点 e.cast=%d，want 6（240ms@20Hz）", e.cast)
	}
	cds = snk.skillCds()
	if len(cds) != 2 || cds[1].Slot != 2 || cds[1].CdMs != uint32(s2.CdMs) {
		t.Fatalf("第二帧不对：%+v", cds)
	}
}

// TestB62HardcastBlocksOtherSlots 公共硬直挡别的槽，且只往后推平A、绝不把平A 提前。
func TestB62HardcastBlocksOtherSlots(t *testing.T) {
	m := pvpMap(t, "grassland")
	e, snk := cdEnt(t, m, "Harden", 40, 40)
	cdMob(t, m, e)
	s2 := skillOf(t, "warrior", 2)
	if s2.DelayMs != 240 {
		t.Fatalf("旋风扫 delay_ms=%d，表改了要同步期望", s2.DelayMs)
	}

	// 先把平A 推到很远：旧写法 `e.atkReady = e.cast` 会把它拉回 t+硬直（=用技能重置普攻）。
	m.tickNo.Store(0)
	e.atkReady = 100
	e.cast = 0
	e.setCdUntil(2, 0) // 本槽不在冷却，只留硬直这一道闸
	m.castSkill(e, 2, 0)
	if e.cast != 5 {
		t.Fatalf("硬直终点 e.cast=%d，want 5（240ms@20Hz）", e.cast)
	}
	if e.atkReady != 100 {
		t.Errorf("公共硬直把平A 从 100 改到 %d（技能不该加速普攻）", e.atkReady)
	}

	// 硬直期间点第 3 槽（本槽没冷却）→ 必须出声（err35）并说"施法硬直"
	snk.reset()
	mp := e.MP
	m.tickNo.Store(2)
	m.castSkill(e, 3, 0)
	if e.MP != mp {
		t.Errorf("被硬直挡下还扣了 MP：%d → %d", mp, e.MP)
	}
	texts := snk.errsTexts(gen.ErrSkillCool)
	if len(texts) != 1 {
		t.Fatalf("硬直未回 err35，收到错误码 %v", snk.errCodes())
	}
	if !strings.Contains(texts[0], "施法硬直中") {
		t.Errorf("err35 文案没说是硬直：%q", texts[0])
	}
	// 被挡时同步重推仍在转的槽（槽 2 刚进 CD），客户端遮罩才对得上
	seen := map[uint8]bool{}
	for _, c := range snk.skillCds() {
		seen[c.Slot] = true
	}
	if !seen[2] {
		t.Errorf("硬直回执没重推冷却中的槽：%+v", snk.skillCds())
	}

	// 硬直过后（tick 6 > e.cast 5）第 3 槽可以出手
	m.tickNo.Store(6)
	snk.reset()
	m.castSkill(e, 3, 0)
	for _, c := range snk.errCodes() {
		if c == gen.ErrSkillCool {
			t.Fatalf("硬直结束仍被挡：%q", strings.Join(snk.errsTexts(gen.ErrSkillCool), "|"))
		}
	}
	if e.cdUntil(3) <= time.Now().UnixMilli() {
		t.Errorf("第 3 槽出手后没进 CD：%d", e.cdUntil(3))
	}
}

// TestB62SlotCdDeniedIsVisible 本槽 CD 未好：err35 带槽号与剩余秒，并补一帧权威剩余。
func TestB62SlotCdDeniedIsVisible(t *testing.T) {
	m := pvpMap(t, "grassland")
	e, snk := cdEnt(t, m, "Denied", 40, 40)
	cdMob(t, m, e)
	s3 := skillOf(t, "warrior", 3)

	e.setCdUntil(3, time.Now().UnixMilli()+3000)
	mp := e.MP
	m.tickNo.Store(0)
	m.castSkill(e, 3, 0)
	if e.MP != mp {
		t.Errorf("被冷却挡下还扣 MP：%d → %d", mp, e.MP)
	}
	texts := snk.errsTexts(gen.ErrSkillCool)
	if len(texts) != 1 {
		t.Fatalf("未回 err35：%v", snk.errCodes())
	}
	if !strings.Contains(texts[0], "技能 3 冷却中") || !strings.Contains(texts[0], "3.0 秒") {
		t.Errorf("err35 文案缺槽号或剩余时间：%q", texts[0])
	}
	cds := snk.skillCds()
	if len(cds) != 1 || cds[0].Slot != 3 || cds[0].CdMs != uint32(s3.CdMs) {
		t.Fatalf("重推的冷却帧不对：%+v", cds)
	}
	if cds[0].RemainMs < 2800 || cds[0].RemainMs > 3000 {
		t.Errorf("重推剩余 %dms，应≈3000", cds[0].RemainMs)
	}
}

// TestB62LowTierCdScaled 掌机（tier=2）CD ×1.5，公共硬直不变（01 号 §5 只放大 CD）。
func TestB62LowTierCdScaled(t *testing.T) {
	m := pvpMap(t, "grassland")
	e, snk := cdEnt(t, m, "Handheld", 40, 40)
	cdMob(t, m, e)
	snk.tier = dataspec.TierLow
	s1 := skillOf(t, "warrior", 1)
	want := s1.CdMs * 150 / 100

	m.tickNo.Store(0)
	inActor(t, m, func(*Map) { m.castSkill(e, 1, 0) }) // C3 -race：施法进 actor 调，别在外面裸调
	cds := snk.skillCds()
	if len(cds) != 1 || cds[0].CdMs != uint32(want) {
		t.Fatalf("掌机档冷却帧 %+v，want cd %d（%d×1.5）", cds, want, s1.CdMs)
	}
	var remain int64
	var cast int64
	inActor(t, m, func(*Map) { remain = e.cdUntil(1) - time.Now().UnixMilli(); cast = e.cast })
	if remain < int64(want)-150 || remain > int64(want)+150 {
		t.Errorf("掌机 CD 剩余 %dms，want ≈%d", remain, want)
	}
	if cast != 0 {
		t.Errorf("掌机端公共硬直被放大了：e.cast=%d，want 0（delay 不随档位）", cast)
	}
}

// mobInRange 有没有"真能打得到"的活怪。判据必须与 pickFightTarget 同一条线（≤reachOf 严格值），
// 用 castSkill 后面那个 reachOf+1 的松线会假绿：怪在 2.5 格时索敌返回 nil，技能静默不放。
// P6 C3 -race 修：怪每拍都在动，量距必须进 actor 量（外面裸读 e.X/o.X 全是 DATA RACE）。
func mobInRange(m *Map, e *Entity) bool {
	var ok bool
	actorGet(m, func(*Map) {
		for _, o := range m.entitiesSnapshot() {
			if o.Kind == KindMonster && !o.Dead && dist(e, o) <= reachOf(e)-0.2 {
				ok = true
				return
			}
		}
	})
	return ok
}

// approachMob 朝最近的怪连走几步（spawnmob 用的是 freeSpotNear，落点可能超出 pickFightTarget 的
// 严格 reachOf 线，光靠它不放技能）。选目标在 actor 内做，Move 本身是异步投递不用包。
func approachMob(t *testing.T, m *Map, e *Entity) {
	t.Helper()
	for i := 0; i < 40 && !mobInRange(m, e); i++ {
		var dir uint8
		var found bool
		inActor(t, m, func(*Map) {
			var best *Entity
			bd := math.MaxFloat64
			for _, o := range m.entitiesSnapshot() {
				if o.Kind != KindMonster || o.Dead {
					continue
				}
				if d := dist(e, o); d < bd {
					bd, best = d, o
				}
			}
			if best != nil {
				found = true
				dir = octantTo(best.X-e.X, best.Y-e.Y)
			}
		})
		if !found {
			t.Fatal("grassland 上没有活怪")
		}
		m.Move(e.EID, dir)
		waitActorTick(t, m)
	}
}

func dumpMobs(m *Map, e *Entity) string {
	var s string
	actorGet(m, func(*Map) {
		var sb strings.Builder
		for _, o := range m.entitiesSnapshot() {
			if o.Kind != KindMonster {
				continue
			}
			sb.WriteString(fmt.Sprintf("%s@%.1f,%.1f d=%.2f dead=%v; ", o.Name, o.X, o.Y, dist(e, o), o.Dead))
		}
		s = sb.String()
	})
	return s
}

// TestB62JumpKeepsCdAndResetsHardcast 跳图：CD（ms）跨图保留并补发遮罩，tick 硬直必须清零。
func TestB62JumpKeepsCdAndResetsHardcast(t *testing.T) {
	s := loadRepoSpec(t)
	// AllowGM 必须开：GM 分发处 `if !m.allowGM { return }` 是**静默**返回，
	// 忘了开就会出现"level/heal/spawnmob 全没跑、技能因无目标而不发帧"这种查半天的假失败。
	mg := NewManager(ManagerOptions{Spec: s, Keys: []string{"grassland", "royalia"}, AllowGM: true})
	defer mg.StopAll()
	home := mg.Map("grassland")
	dest := mg.Map("royalia")
	snk := newNoteSink()
	e, err := home.EnterPlayer(snk, "cd-jump", 1)
	if err != nil {
		t.Fatalf("enter: %v", err)
	}
	if !waitWorld(t, func() bool { return len(home.entitiesSnapshot()) > 2 }) {
		t.Fatal("grassland 未刷出怪（没目标可放技能）")
	}
	gmSync(t, home, e.EID, "level 150;heal;spawnmob")
	if !waitWorld(t, func() bool { return mobInRange(home, e) }) {
		approachMob(t, home, e)
	}
	if !waitWorld(t, func() bool { return mobInRange(home, e) }) {
		t.Fatalf("走到怪边上仍打不到：%s", dumpMobs(home, e))
	}

	snk.reset()
	home.Action(e.EID, 2, 0, 1) // 裂斩（首技默认已学）：进 CD 900ms，无硬直
	if !waitWorld(t, func() bool { return len(snk.skillCds()) >= 1 }) {
		t.Fatalf("施法后没收到 skill_cd 帧，错误码 %v 怪位 %s", snk.errCodes(), dumpMobs(home, e))
	}
	var until int64
	inActor(t, home, func(*Map) { until = e.cdUntil(1) }) // C3 -race：实体字段进 actor 读
	if until <= time.Now().UnixMilli() {
		t.Fatalf("跳图前 CD 就没生效：%d", until)
	}
	inActor(t, home, func(*Map) { e.cast = int64(home.tickNo.Load()) + 400 }) // 模拟"旧图还剩一段长硬直"

	snk.reset()
	gmSync(t, home, e.EID, "goto royalia") // goto 放最后（异步摘实体，后面的指令会丢）
	if !waitWorld(t, func() bool { return mapHasPlayer(dest, e.Name) }) {
		t.Fatal("跳图后目标图没有该玩家")
	}
	var got, castLeft, atkLeft int64
	inActor(t, dest, func(*Map) { got = e.cdUntil(1); castLeft = e.cast; atkLeft = e.atkReady })
	if got != until {
		t.Errorf("跳图改了 CD 到期时刻：%d → %d（应原样保留）", until, got)
	}
	if castLeft != 0 || atkLeft != 0 {
		t.Errorf("跳图后残留旧图 tick：cast=%d atkReady=%d（每图 tickNo 独立起算，会把人锁在硬直里）", castLeft, atkLeft)
	}
	var pushed *gen.SkillCd
	for _, c := range snk.skillCds() {
		if c.Slot == 1 {
			pushed = c
		}
	}
	if pushed == nil {
		t.Fatalf("进场序列没补发冷却帧（HUD 会误显示「可以放」）：%+v", snk.skillCds())
	}
	if pushed.RemainMs == 0 {
		t.Errorf("补发的剩余为 0：%+v", pushed)
	}
}

// gmSync 同步跑一串 GM：postCritical 保证入队，再等 actor 真推进过这一拍。
// 不直接调 m.onGM —— 那会在测试线程读 m.entities，与 actor 数据竞争（-race 红）。
func gmSync(t *testing.T, m *Map, eid uint32, s string) {
	t.Helper()
	if err := m.postCritical(cmd{kind: cmdGm, eid: eid, gm: s}); err != nil {
		t.Fatalf("GM %q 投递失败：%v", s, err)
	}
	waitActorTick(t, m)
}

// waitActorTick 等 actor 往前走 2 拍（命令处理与 aoiTick 都已轮到）。
func waitActorTick(t *testing.T, m *Map) {
	t.Helper()
	want := m.tickNo.Load() + 2
	if !waitWorld(t, func() bool { return m.tickNo.Load() >= want }) {
		t.Fatalf("actor 3s 内没推进 2 拍（tickNo=%d）", m.tickNo.Load())
	}
}

// waitWorld 轮询判据（固定 sleep 在这种链路上必偶发假绿/假红）。
func waitWorld(t *testing.T, cond func() bool) bool {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}
