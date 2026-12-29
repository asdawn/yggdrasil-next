// b66_spawn_test.go — P6 B6-6 刷怪与怪量（world 侧验收）。
//
// dataspec/spawn_test.go 管"表能不能载入"，本文件管"载入之后 world 真的按表办事"：
// ① 布点带真生效（密度=Σcount、落点可走、不压出生安全圈、重生秒按唯一口径）；
// ② 世界 Boss 的三条结算口径（伤害账→份额经验→伤害榜发盒→清账/公告）；
// ③ 区域 Boss 必出件数、GM boss 拉怪；
// ④ 与两端契约的对账：ai 枚举 == mobSpeed 键集，刷怪表里的每只怪在客户端都有原皮。
// 最后一条是本批最容易"漏一半"的地方：表加了 19 只怪，客户端 MON_KEYS 没跟，
// 玩家看到的就是 19 个菱形色块——而这既不报错也不进任何断言，只能靠这种跨端对账拦住。
package world

import (
	"fmt"
	"io"
	"log"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/gen"
	"reliquia/server/internal/testrepo"
)

// b66SeededMap 真表 + 真地形 + 真布点（不起 actor；与 NewMap 的建图顺序同源：terrain → seedMobs）。
func b66SeededMap(t *testing.T, key string) *Map {
	t.Helper()
	s := loadRepoSpec(t)
	snap := s.Get()
	mp := snap.MapByKey(key)
	if mp == nil {
		t.Fatalf("maps.toml 缺图 %s", key)
	}
	m := &Map{
		ID: uint16(mp.ID), Key: key, W: float64(mp.W), H: float64(mp.H),
		Birth:    [2]float64{float64(mp.BirthX), float64(mp.BirthY)},
		spec:     s,
		entities: map[uint32]*Entity{},
		rng:      rand.New(rand.NewSource(7)),
		log:      log.New(io.Discard, "", 0), // seedMobs 要写日志，nil 会炸
	}
	m.terr = buildTerrain(snap, key, int(m.W), int(m.H))
	m.seedMobs()
	return m
}

// rowByMonster 布点行索引（怪 key → 行），断言"每只怪都待在自己那一行"。
func rowByMonster(snap *dataspec.Snapshot, key string) map[string]dataspec.Spawn {
	out := map[string]dataspec.Spawn{}
	for _, sp := range snap.SpawnsFor(key) {
		out[sp.Monster] = sp
	}
	return out
}

// TestB66BandPlacement 布点带落地：密度、几何、可走、安全圈、重生秒、物种齐全，四张开放图全过。
// 全部零容忍（真表实测 0 违规）：可走率 ≥99.5%，bandPoint 要连采 32 次才可能退到带外，
// 概率低到"一旦红了就一定是有人改了带或改了地形"，留容忍度只会把真错藏起来。
func TestB66BandPlacement(t *testing.T) {
	snap := loadRepoSpec(t).Get()
	meta := snap.Spawns.Meta
	for _, key := range []string{"grassland", "cave", "frostvalley", "elfwood"} {
		m := b66SeededMap(t, key)
		rows := rowByMonster(snap, key)
		wantTotal := 0
		for _, sp := range rows {
			wantTotal += sp.Count
		}
		seen := map[string]int{}
		cell := map[[2]int]string{}
		alive := 0
		for _, o := range m.entitiesSnapshot() {
			if o.Kind != KindMonster {
				continue
			}
			alive++
			sp, ok := rows[o.mob.spec.Key]
			if !ok {
				t.Errorf("%s: 布点表里没有怪 %q（seedMobs 刷了无主怪）", key, o.mob.spec.Key)
				continue
			}
			seen[o.mob.spec.Key]++
			if !m.walkable(o.X, o.Y) {
				t.Errorf("%s: %s 落在阻挡格 (%.2f,%.2f)", key, o.mob.spec.Key, o.X, o.Y)
			}
			if o.X <= 1 || o.Y <= 1 || o.X >= m.W-1 || o.Y >= m.H-1 {
				t.Errorf("%s: %s 落在图外/贴边 (%.2f,%.2f)", key, o.mob.spec.Key, o.X, o.Y)
			}
			d := math.Hypot(o.X-m.Birth[0], o.Y-m.Birth[1])
			if d < float64(meta.SafeRadius)-1 {
				t.Errorf("%s: %s 压进出生安全圈 d=%.2f < %d", key, o.mob.spec.Key, d, meta.SafeRadius)
			}
			if d < float64(sp.BandMin)-1 || d > float64(sp.BandMax)+1 {
				t.Errorf("%s: %s 落在布点带外 d=%.2f ∉ [%d,%d]（band 列等于没读）",
					key, o.mob.spec.Key, d, sp.BandMin, sp.BandMax)
			}
			// 同格同物种 = 视觉上的一只怪叠成一根柱子（row_max_count 挡的是行数，挡不了落点重合）
			c := [2]int{int(math.Round(o.X)), int(math.Round(o.Y))}
			if prev, dup := cell[c]; dup && prev == o.mob.spec.Key {
				t.Errorf("%s: %s 在格 %v 叠了两只（布点带太窄或退让路径有问题）", key, o.mob.spec.Key, c)
			}
			cell[c] = o.mob.spec.Key
			// 重生秒：世界行只认 [world_boss].respawn_hours，其余行认表值或元表缺省
			want := sp.RespawnS
			if sp.World {
				want = snap.Config.WorldBoss.RespawnS()
			} else if want == 0 {
				want = meta.RespawnDefault
			}
			if o.mob.respawnS != want {
				t.Errorf("%s: %s respawnS=%d want %d", key, o.mob.spec.Key, o.mob.respawnS, want)
			}
			if sp.World && o.mob.dmg == nil {
				t.Errorf("%s: 世界 Boss 没分配伤害账（发盒/分经验都靠它）", key)
			}
		}
		if alive != wantTotal {
			t.Errorf("%s 常驻 %d 只，布点表承诺 %d 只", key, alive, wantTotal)
		}
		if alive < meta.MapMinMobs || alive > meta.MapMaxMobs {
			t.Errorf("%s 常驻 %d 不在 %d..%d", key, alive, meta.MapMinMobs, meta.MapMaxMobs)
		}
		if len(seen) != len(rows) {
			t.Errorf("%s 物种覆盖 %d/%d 行（有行没刷出怪）", key, len(seen), len(rows))
		}
	}
}

// TestB66SpawnRespawnSSources 重生秒四个分支（含"手搓快照没跑 Normalize"的兜底，
// 漏一条就是线上"重生 0 秒"或"永远不刷新"）。
func TestB66SpawnRespawnSSources(t *testing.T) {
	snap := loadRepoSpec(t).Get()
	if got := spawnRespawnS(dataspec.Spawn{World: true}, snap); got != 7200 {
		t.Errorf("world respawnS=%d want 7200（[world_boss].respawn_hours×3600）", got)
	}
	if got := spawnRespawnS(dataspec.Spawn{RespawnS: 120}, snap); got != 120 {
		t.Errorf("行值未生效：%d", got)
	}
	if got := spawnRespawnS(dataspec.Spawn{}, snap); got != snap.Spawns.Meta.RespawnDefault {
		t.Errorf("缺省未走 spawn_meta：%d", got)
	}
	bare := &dataspec.Snapshot{Config: &dataspec.Config{}, Spawns: &dataspec.Spawns{}}
	if got := spawnRespawnS(dataspec.Spawn{}, bare); got != dataspec.DefaultSpawnRespawnS {
		t.Errorf("空快照应回常量：%d", got)
	}
	if got := spawnRespawnS(dataspec.Spawn{World: true}, bare); got != dataspec.DefaultSpawnRespawnS {
		t.Errorf("空 world_boss 配置应回常量而不是 0 秒：%d", got)
	}
}

// TestB66WorldDamageLedgerFromHits 伤害账必须来自真实命中：累计值 == 掉血，且只记玩家来源。
func TestB66WorldDamageLedgerFromHits(t *testing.T) {
	snap := loadRepoSpec(t).Get()
	m := pvpMap(t, "frostvalley")
	wb := m.putMob(snap.MonsterByKey("hoarcolossus"), 150, 150, snap.Config.WorldBoss.RespawnS())
	// 满级才砍得出稳定命中：40 级打 Lv78 世界 Boss 十刀九空，账本会"看起来是空的"
	a, _ := pvpEnt(t, m, "Ledger", snap.Config.LevelCap, 150, 150)
	b, _ := pvpEnt(t, m, "Second", snap.Config.LevelCap, 151, 150)
	for i := 0; i < 400; i++ {
		m.applyHit(a, wb, 1.0, 0, int64(i+1))
		m.applyHit(b, wb, 1.0, 0, int64(i+1))
	}
	if wb.mob.dmgTotal != int64(wb.MaxHP-wb.HP) {
		t.Fatalf("伤害账 %d ≠ 掉血 %d（miss/闪避进了账，或扣血处漏记）",
			wb.mob.dmgTotal, wb.MaxHP-wb.HP)
	}
	if wb.mob.dmg[a.EID] <= 0 || wb.mob.dmg[b.EID] <= 0 {
		t.Fatalf("两人都有伤害才对：%v", wb.mob.dmg)
	}
	if wb.mob.dmg[a.EID]+wb.mob.dmg[b.EID] != wb.mob.dmgTotal {
		t.Errorf("账本加不平：%v total=%d", wb.mob.dmg, wb.mob.dmgTotal)
	}
	// 普通怪不建账（几十只怪一本空表纯烧内存）
	normal := m.putMob(snap.MonsterByKey("frostwolf"), 140, 140, 15)
	m.applyHit(a, normal, 1.0, 0, 99)
	if normal.mob.dmg != nil {
		t.Errorf("普通怪不该分配伤害账")
	}
}

// TestB66WorldBossSettleByDamage 结算本体：份额经验、伤害榜发盒、尾刀余数、清账。
// 玩家一律按等级上限建，否则 addExp 会在测试里升级并扣经验，份额等式就没法闭合。
func TestB66WorldBossSettleByDamage(t *testing.T) {
	snap := loadRepoSpec(t).Get()
	cap := snap.Config.LevelCap
	m := pvpMap(t, "frostvalley")
	wb := m.putMob(snap.MonsterByKey("hoarcolossus"), 150, 150, 7200)
	mult := snap.Config.ExpMult.WorldBossParty
	if mult < 1 {
		t.Fatalf("[exp_mult].world_boss_party=%v（表侧已校验 ≥1）", mult)
	}
	a, _ := pvpEnt(t, m, "Top", cap, 150, 150)
	b, _ := pvpEnt(t, m, "Mid", cap, 150, 151)
	c, _ := pvpEnt(t, m, "Low", cap, 149, 150)
	killer, _ := pvpEnt(t, m, "Tail", cap, 151, 151)
	for _, p := range []*Entity{a, b, c, killer} {
		p.HP = p.MaxHP
	}
	wb.mob.recordDamage(a.EID, 5000)
	wb.mob.recordDamage(b.EID, 3000)
	wb.mob.recordDamage(c.EID, 1000)
	wb.mob.recordDamage(killer.EID, 100) // 尾刀但贡献垫底：拿盒（榜内）+ 余数
	before := map[uint32]int64{a.EID: a.char.Exp, b.EID: b.char.Exp, c.EID: c.char.Exp, killer.EID: killer.char.Exp}
	pool := int64(float64(MobKillExp(wb.mob.spec, killer.Level, snap.Config,
		snap.Config.ExpMult.Elite, false)) * mult)

	boxes, parts := m.settleWorldBoss(wb, killer)
	if parts != 4 {
		t.Fatalf("参战 %d 人，应 4", parts)
	}
	shares := map[uint32]int64{
		a.EID:      pool * 5000 / 9100,
		b.EID:      pool * 3000 / 9100,
		c.EID:      pool * 1000 / 9100,
		killer.EID: pool * 100 / 9100,
	}
	var gotSum, floorSum int64
	for eid, w := range shares {
		p := m.entities[eid]
		got := p.char.Exp - before[eid]
		gotSum += got
		floorSum += w
		if eid == killer.EID {
			continue // 尾刀还吃全场取整余数，单独在下面判
		}
		if got != w {
			t.Errorf("%s 份额经验 %d ≠ ⌊pool×伤害/总伤⌋=%d（pool=%d）", p.Name, got, w, pool)
		}
	}
	if got := killer.char.Exp - before[killer.EID]; got != pool-(floorSum-shares[killer.EID]) {
		t.Errorf("尾刀应=自己份额+他人余数：%d vs %d", got, pool-(floorSum-shares[killer.EID]))
	}
	if gotSum != pool {
		t.Errorf("总账不闭合：发出 %d ≠ pool %d（经验凭空增减）", gotSum, pool)
	}
	rank := snap.Config.WorldBoss.LootRankTop
	if rank > 4 {
		rank = 4
	}
	if boxes < rank {
		t.Errorf("发盒 %d < 榜内 %d（盒内容来自 [boss_box]，掉不出=表里装备池空）", boxes, rank)
	}
	if len(wb.mob.dmg) != 0 || wb.mob.dmgTotal != 0 {
		t.Errorf("结算后没清账：%v total=%d（下一轮 2h 会继承上一轮的榜）", wb.mob.dmg, wb.mob.dmgTotal)
	}
	// 盒是"发给人的"：掉落实体的首拾主人必须落在参战者里
	owners := map[uint32]bool{}
	for _, o := range m.entitiesSnapshot() {
		if o.Kind == KindDrop && o.drop != nil {
			owners[o.drop.owner] = true
		}
	}
	for eid := range owners {
		if before[eid] == 0 && eid != a.EID && eid != b.EID && eid != c.EID && eid != killer.EID {
			t.Errorf("掉落发给了非参战者 eid=%d", eid)
		}
	}
	if len(owners) == 0 {
		t.Error("一件都没掉（items 装备池 / boss_box_rate_wan 是不是被裁剪了？）")
	}
}

// TestB66WorldBossKillPath killEntity 必须走单独分支：经验=pool（无人记账时尾刀独吞），
// 且不走普通怪的主池 roll（否则"衡光羽唯一产地"会被 random 漏掉）。
func TestB66WorldBossKillPath(t *testing.T) {
	snap := loadRepoSpec(t).Get()
	m := pvpMap(t, "frostvalley")
	wb := m.putMob(snap.MonsterByKey("hoarcolossus"), 150, 150, 7200)
	killer, snk := pvpEnt(t, m, "Solo", snap.Config.LevelCap, 150, 151)
	wb.HP = 1 // 一刀封顶，剩下由 killEntity 结算
	before := killer.char.Exp
	gold := killer.char.Gold
	m.killEntity(wb, killer)
	if !wb.Dead {
		t.Fatal("世界 Boss 没死")
	}
	want := int64(float64(MobKillExp(wb.mob.spec, killer.Level, snap.Config,
		snap.Config.ExpMult.Elite, false)) * snap.Config.ExpMult.WorldBossParty)
	if got := killer.char.Exp - before; got != want {
		t.Errorf("无人记账时尾刀应独吞 pool：%d vs %d", got, want)
	}
	if killer.char.Gold <= gold {
		t.Error("击杀金币没走 killGold")
	}
	if killer.char.Kills == 0 {
		t.Error("世界 Boss 没计入击杀数（任务/转职计数会漏）")
	}
	texts, _ := snk.got(gen.MsgNotice)
	if len(texts) > 0 {
		t.Errorf("单图测试 mgr=nil，不该有公告：%v", texts)
	}
}

// TestB66WorldBossNoticeAndRevive 有 Manager 时：现身/击杀公告全服可达；
// 复活走 mobAI 的自然刷新分支（满血 + 清账），respawnS 就地改小以覆盖"到点刷新"那条判定。
func TestB66WorldBossNoticeAndRevive(t *testing.T) {
	s := loadRepoSpec(t)
	mg := NewManager(ManagerOptions{Spec: s, Keys: []string{"frostvalley"}, AllowGM: true})
	defer mg.StopAll()
	m := mg.Map("frostvalley")
	sink := newNoteSink()
	e, err := m.EnterPlayer(sink, "Witness", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !waitWorld(t, func() bool { return len(m.entitiesSnapshot()) > 20 }) {
		t.Fatal("frostvalley 未刷出怪")
	}
	var wb *Entity
	for _, o := range m.entitiesSnapshot() {
		if o.Kind == KindMonster && o.mob != nil && o.mob.spec.WorldBoss {
			wb = o
		}
	}
	if wb == nil {
		t.Fatal("frostvalley 没有世界 Boss 布点（spawns.toml world=true 行丢了？）")
	}
	// "已现身"是建图时广播的，只发给当时在线的人——测试进图时早已错过这一拍，
	// 所以直接调这条函数验文案与出口（而不是伪造一个"进图前就在"的玩家）。
	sink.reset()
	m.announceWorldBoss(wb, "已现身")
	if !noticeHas(sink, "世界 Boss") || !noticeHas(sink, "已现身") {
		t.Errorf("现身公告文案/出口不对：%v", noticeTexts(sink))
	}
	if !noticeHas(sink, "伤害前") {
		t.Errorf("公告没带上榜人数（世界 Boss 的玩法入口就是这句话）：%v", noticeTexts(sink))
	}
	// "N 格外"= 它到入图落点的距离，必须落在本行的布点带里。曾经直接印 homeY（Y 坐标），
	// 玩家读到的"44 格外"其实是纵坐标——公告是世界 Boss 唯一的玩法入口，方向口径错了等于误导。
	texts := noticeTexts(sink)
	ms := bandDistRe.FindStringSubmatch(strings.Join(texts, "\n"))
	if ms == nil {
		t.Fatalf("公告里没有\"N 格外\"：%v", texts)
	}
	d, _ := strconv.Atoi(ms[1])
	row := rowByMonster(s.Get(), "frostvalley")["hoarcolossus"]
	if d < row.BandMin || d > row.BandMax {
		t.Errorf("公告说 %d 格外，布点带是 %d~%d 格：%v", d, row.BandMin, row.BandMax, texts)
	}
	// GM boss：拉到脚边（截图/压测都靠它）
	sink.reset()
	gmSync(t, m, e.EID, "boss")
	var dwb float64
	inActor(t, m, func(*Map) { dwb = dist(e, wb) }) // C3 -race：量距/改血都进 actor
	if dwb > 6 {
		t.Fatalf("GM boss 没把它拉到脚边：d=%.2f", dwb)
	}
	inActor(t, m, func(*Map) {
		wb.mob.recordDamage(e.EID, 12345)
		wb.HP = 1
	})
	gmSync(t, m, e.EID, "killnearest") // 世界 Boss 已在脚边，最近的就是它
	if !waitWorld(t, func() bool { return noticeHas(sink, "击败") }) {
		t.Fatalf("击杀公告没到：%v", noticeTexts(sink))
	}
	var dmgN int
	inActor(t, m, func(*Map) { dmgN = len(wb.mob.dmg) })
	if dmgN != 0 {
		t.Errorf("击杀后没清账：还剩 %d 条", dmgN)
	}
	// 复活：respawnS 改 1 秒，等自然刷新分支（不靠 GM 复活，那条只测"就地满血"）
	inActor(t, m, func(*Map) { wb.mob.respawnS = 1 })
	var alive bool
	var deadAt int64
	if !waitWorld(t, func() bool {
		actorGet(m, func(*Map) { alive = !wb.Dead && wb.HP == wb.MaxHP; deadAt = wb.mob.deadAt })
		return alive
	}) {
		t.Fatalf("世界 Boss 到点没刷新（deadAt=%d respawnS=1 tick=%d）", deadAt, m.tickNo.Load())
	}
	if !noticeHas(sink, "已刷新") {
		t.Errorf("刷新公告缺失：%v", noticeTexts(sink))
	}
}

func noticeHas(s *noteSink, want string) bool {
	for _, t := range noticeTexts(s) {
		if strings.Contains(t, want) {
			return true
		}
	}
	return false
}

// noticeTexts 取全部公告正文（noteSink.got 还带 style/secs 两列，这里用不上）。
func noticeTexts(s *noteSink) []string {
	texts, _ := s.got(gen.MsgNotice)
	return texts
}

// TestB66RegionBossGuaranteedDrops 区域 Boss 必出段（04 号 §3.1"必出 2 件 + 概率池 1 件"）。
// 世界 Boss 反过来：不掉主池，只掉盒——两个分支都得钉住，否则改一边没人知道。
func TestB66RegionBossGuaranteedDrops(t *testing.T) {
	snap := loadRepoSpec(t).Get()
	m := pvpMap(t, "cave")
	killer, _ := pvpEnt(t, m, "Boxer", 60, 100, 100)
	queen := m.putMob(snap.MonsterByKey("spiderqueen"), 100, 105, 300)
	n := m.rollDrops(queen, killer)
	if n < snap.Drops.BossBox.RegionGuaranteed {
		t.Fatalf("区域 Boss 掉 %d 件 < region_guaranteed %d", n, snap.Drops.BossBox.RegionGuaranteed)
	}
	drops := 0
	for _, o := range m.entitiesSnapshot() {
		if o.Kind == KindDrop && !o.Dead {
			drops++
			if o.drop.owner != killer.EID {
				t.Errorf("掉落实体没挂首拾人：owner=%d", o.drop.owner)
			}
		}
	}
	if drops < snap.Drops.BossBox.RegionGuaranteed {
		t.Errorf("实体 %d < 必出 %d（掉地上被墙吞了？）", drops, snap.Drops.BossBox.RegionGuaranteed)
	}
	// 世界 Boss 不走主池：盒装备件数 = [boss_box].world_items（材料另走 roll，故只断下限）
	wb := m.putMob(snap.MonsterByKey("hoarcolossus"), 120, 120, 7200)
	if got := m.rollBossBox(wb, killer); got < snap.Drops.BossBox.WorldItems {
		t.Errorf("世界 Boss 盒 %d 件 < world_items %d", got, snap.Drops.BossBox.WorldItems)
	}
}

// TestB66AIEnumMatchesMobSpeed monsters.toml 的 ai 枚举与 world 的速度表必须同集合。
// 校验器只挡"表里写错"，挡不住"代码加了一档忘了发表"——那种怪会静默走 2.0 兜底速度。
func TestB66AIEnumMatchesMobSpeed(t *testing.T) {
	for ai := range dataspec.MonsterAIKinds {
		if _, ok := mobSpeed[ai]; !ok {
			t.Errorf("枚举有 %q，mobSpeed 没有（走 2.0 兜底=行为与表不符）", ai)
		}
	}
	for ai := range mobSpeed {
		if !dataspec.MonsterAIKinds[ai] {
			t.Errorf("mobSpeed 有 %q，表枚举没这一档（载入期会被判非法 ai）", ai)
		}
	}
}

var (
	monKeysRe  = regexp.MustCompile(`(?s)const MON_KEYS := \{(.*?)\n\}`)
	pairRe     = regexp.MustCompile(`(\d+):\s*"([a-z0-9_]+)"`)
	scaleRe    = regexp.MustCompile(`(?s)const MOB_SCALE := \{(.*?)\n\}`)
	colorsRe   = regexp.MustCompile(`(?s)var _mob_colors := \{(.*?)\n\}`)
	numRe      = regexp.MustCompile(`(\d+):\s*\d`)
	colRe      = regexp.MustCompile(`(?m)^\s*(\d+):\s*Color8`)
	bandDistRe = regexp.MustCompile(`图 (\d+) 格外`)
)

// TestB66ClientMonKeysCoverSpawns 跨端契约：已开图的布点物种在客户端都有贴图，且图真在仓库里。
// 47/47 全量 + 尺寸契约由 TestC14bEveryMobHasOwnArt 把；本测试管两件事：布点怪不缺图、
// 以及 _mob_colors（贴图丢失时的占位退路）全员覆盖。
// 只吃真实表 + 客户端映射表（不起 Godot）——headless 冒烟测的是"这一帧画出来了"，
// 而本批的风险是"表加了怪、客户端没加"，那在 PASS15 里表现为占位色块而不是失败。
func TestB66ClientMonKeysCoverSpawns(t *testing.T) {
	root := testrepo.Client(t)
	src, err := os.ReadFile(filepath.Join(root, "src", "godot", "world", "entity_view.gd"))
	if err != nil {
		t.Fatalf("读客户端映射表：%v", err)
	}
	blocks := monKeysRe.FindSubmatch(src)
	if blocks == nil {
		t.Fatal("entity_view.gd 里找不到 MON_KEYS（改名了？测试与客户端得一起改）")
	}
	skins := map[int]string{}
	for _, m := range pairRe.FindAllSubmatch(blocks[1], -1) {
		var id int
		fmt.Sscanf(string(m[1]), "%d", &id)
		skins[id] = string(m[2])
	}
	sb := scaleRe.FindSubmatch(src)
	if sb == nil {
		t.Fatal("找不到 MOB_SCALE（体量表；C1-4b 起是 const MOB_SCALE，旧 var _mob_scale 已废）")
	}
	scales := map[int]bool{}
	for _, m := range numRe.FindAllSubmatch(sb[1], -1) {
		var id int
		fmt.Sscanf(string(m[1]), "%d", &id)
		scales[id] = true
	}
	snap := loadRepoSpec(t).Get()
	cb := colorsRe.FindSubmatch(src)
	if cb == nil {
		t.Fatal("找不到 _mob_colors（贴图加载失败时的占位菱形要用它当本体色）")
	}
	tinted := map[int]bool{}
	for _, m := range colRe.FindAllSubmatch(cb[1], -1) {
		var id int
		fmt.Sscanf(string(m[1]), "%d", &id)
		tinted[id] = true
	}
	spawned := map[string]bool{}
	for _, sp := range snap.Spawns.Spawn {
		spawned[sp.Monster] = true
	}
	for _, mo := range snap.Monsters.Monster {
		if !spawned[mo.Key] {
			continue // 未开图的怪允许"先有数没皮"，出 terrain 那批必须补
		}
		skin, ok := skins[mo.ID]
		if !ok {
			t.Errorf("怪 %d %s（Lv%d）客户端无 MON_KEYS 映射 → 画成菱形占位", mo.ID, mo.Key, mo.Level)
			continue
		}
		if _, err := os.Stat(filepath.Join(root, "src", "godot", "assets", "sprites", "mon_"+skin+".png")); err != nil {
			t.Errorf("怪 %d 指向的原皮不存在：mon_%s.png", mo.ID, skin)
		}
		if (mo.Elite || mo.Boss) && !scales[mo.ID] {
			t.Errorf("精英/boss %d %s 没进 _mob_scale（和同级普通怪一个体型，玩家分不清该不该跑）",
				mo.ID, mo.Key)
		}
		// C1-4b 起一怪一图，色相不再是区分手段；_mob_colors 只剩"贴图没加载上 → 占位菱形"
		// 这一条退路要用，缺色就等于退路也没有。
		if !tinted[mo.ID] {
			t.Errorf("怪 %d %s 没进 _mob_colors（贴图一旦丢失就退化成默认土色块）", mo.ID, mo.Key)
		}
	}
	// 映射表里的 id 必须是真怪：写错一位数字=一只永远刷不出来的怪占了个皮位
	roster := map[int]bool{}
	for _, mo := range snap.Monsters.Monster {
		roster[mo.ID] = true
	}
	for id := range skins {
		if !roster[id] {
			t.Errorf("MON_KEYS 有 id %d，monsters.toml 里没有（映射表过期）", id)
		}
	}
	if len(skins) < len(spawned) {
		t.Errorf("MON_KEYS %d 条 < 布点物种 %d 个", len(skins), len(spawned))
	}
}

var _ = rand.New
