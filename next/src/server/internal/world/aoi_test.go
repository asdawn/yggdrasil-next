// aoi_test.go — P5 B5 验收：按档位裁剪 AOI 订阅集（服务端详细设计 §3.2 上限 200/120/24）。
// 动机：掌机实体池 POOL_CAP=24，spawnmob 密集图曾把 fw_sim 打成 overflow（回放 replay_p5.bin）；
// 裁剪优先级=类型（Boss>玩家/锁定>精英>普通怪>NPC/传送口>掉落）+ 距离。
package world

import (
	"fmt"
	"testing"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/gen"
)

// recSink 记录下发的测试 sink（tier 可配），只关心 msg_id 序列。
type recSink struct {
	tier  uint8
	adds  []uint32 // entity_add 的 eid（按下发顺序）
	dels  []uint32
	syncs []uint32 // entity_sync 的 eid
	maps  int
}

func (s *recSink) Send(msgID uint16, body []byte) {
	switch msgID {
	case gen.MsgEntityAdd:
		s.adds = append(s.adds, uint32(decodeU32(body, 1)))
	case gen.MsgEntityDel:
		s.dels = append(s.dels, uint32(decodeU32(body, 1)))
	case gen.MsgEntitySync:
		s.syncs = append(s.syncs, uint32(decodeU32(body, 1)))
	}
}
func (s *recSink) Tier() uint8   { return s.tier }
func (s *recSink) SetMap(*Map)   { s.maps++ }
func (s *recSink) SetEID(uint32) {}

// decodeU32 从 TLV 体里取指定 tag 的 u32（只为测试省事，不复用 gen 解码器）
func decodeU32(body []byte, tag byte) uint64 {
	i := 0
	for i+1 < len(body) {
		t, l := body[i], int(body[i+1])
		i += 2
		if i+l > len(body) {
			return 0
		}
		if t == tag && l == 4 {
			return uint64(body[i]) | uint64(body[i+1])<<8 | uint64(body[i+2])<<16 | uint64(body[i+3])<<24
		}
		i += l
	}
	return 0
}

// crowdMap 造一张图：中心玩家 + n 只普通怪（由近及远排开）+ 一只远处 Boss。
func crowdMap(t *testing.T, n int) (*Map, *Entity, *recSink, uint32) {
	t.Helper()
	m := testMap(t) // 无阻挡，纯测订阅裁剪
	p := &Entity{EID: 1, Kind: KindPlayer, X: 128, Y: 128, HP: 300, MaxHP: 300, Level: 40, Dir: 8}
	fs := &recSink{tier: 2} // 掌机 Low 档：验证与 firmware POOL_CAP=24 对齐
	p.sink = fs
	m.entities[p.EID] = p
	m.order = []uint32{p.EID}
	// 怪沿 +X 由近及远：EID 100+i 距玩家 i+1 格（半径 15 内的才候选，故铺在同侧）
	for i := 0; i < n; i++ {
		eid := uint32(100 + i)
		e := &Entity{EID: eid, Kind: KindMonster, Name: fmt.Sprintf("m%d", i),
			X: 128 + float64(i%14+1), Y: 128 + float64(i/14), HP: 50, MaxHP: 50, Dir: 8,
			mob: &MobData{spec: &dataspec.Monster{ID: 1001, Key: "rockhorn", AI: "melee"}}}
		m.entities[eid] = e
		m.order = append(m.order, eid)
	}
	boss := &Entity{EID: 900, Kind: KindMonster, Name: "boss", X: 128 + 14, Y: 128 + 12,
		HP: 9000, MaxHP: 9000, Dir: 8,
		mob: &MobData{spec: &dataspec.Monster{ID: 3005, Key: "doomlegion", AI: "boss", Boss: true}}}
	m.entities[boss.EID] = boss
	m.order = append(m.order, boss.EID)
	return m, p, fs, boss.EID
}

// TestAOISubCapLowTier Low 档（tier=2）订阅不超 POOL_CAP=24，且 Boss 优先保留。
func TestAOISubCapLowTier(t *testing.T) {
	m, p, fs, boss := crowdMap(t, 40)
	if got := m.tierSubCap(2); got != dataspec.DefaultTierCap(2) {
		t.Fatalf("Low 档上限 %d，期望缺省 %d（config [tier_max] 未配时应兜底）", got, dataspec.DefaultTierCap(2))
	}
	m.aoiTick()
	if len(p.vis) != 24 {
		t.Fatalf("Low 档订阅=%d，应裁到 24", len(p.vis))
	}
	if len(fs.adds) != 24 {
		t.Fatalf("entity_add 下发=%d，应 24 条", len(fs.adds))
	}
	if !p.vis[boss] {
		t.Fatal("远处 Boss 被裁剪：优先级应高于普通怪（§3.2 Boss>玩家>精英>普通）")
	}
	// 保留集合应是 Boss + 最近的普通怪：恰好掉 17 只
	dropped := 0
	for i := 100; i < 140; i++ {
		if !p.vis[uint32(i)] {
			dropped++
		}
	}
	if dropped != 17 {
		t.Fatalf("被裁剪的普通怪=%d，期望 17（41 候选 − 24 订阅，Boss 必留）", dropped)
	}
	t.Logf("P5 AOI：Low 档 41 候选 → 订阅 24（Boss 保留，掉 17 只远怪）")
}

// TestAOISubCapTiers High/Mid 档按表取 200/120，不受 Low 影响。
func TestAOISubCapTiers(t *testing.T) {
	m, p, fs, _ := crowdMap(t, 40)
	p.sink = &recSink{tier: 0}
	m.aoiTick()
	if len(p.vis) != 41 {
		t.Fatalf("High 档订阅=%d，期望全量 41（<200 不裁剪）", len(p.vis))
	}
	// 中配档：把上限压到 30 验证按表裁剪（改快照配置，等价于 config.toml [tier_max].mid）
	s := m.spec.Get()
	s.Config.TierMax.Mid = 30
	p2 := &Entity{EID: 2, Kind: KindPlayer, X: 128, Y: 128, HP: 100, MaxHP: 100}
	p2.sink = &recSink{tier: 1}
	m.entities[p2.EID] = p2
	m.order = append(m.order, p2.EID)
	m.aoiTick()
	if len(p2.vis) != 30 {
		t.Fatalf("Mid 档订阅=%d，期望 30", len(p2.vis))
	}
	_ = fs
	if got := m.tierSubCap(0); got != 200 {
		t.Fatalf("High 档上限=%d，期望缺省 200", got)
	}
}

// TestAOIPriorityKeepsCombatTargets 锁定"我的目标/正在打我的怪不被裁"：
// 先满订阅，再锁定一只远怪 → 该怪进入订阅、某只无战意近怪被挤出并补发 entity_del。
func TestAOIPriorityKeepsCombatTargets(t *testing.T) {
	m, p, fs, _ := crowdMap(t, 40)
	m.aoiTick()
	before := len(p.vis)
	// 挑一只当前未被订阅的怪作为锁定目标
	var tgt uint32
	for i := 100; i < 140; i++ {
		if !p.vis[uint32(i)] {
			tgt = uint32(i)
			break
		}
	}
	if tgt == 0 {
		t.Fatal("用例未产生被裁剪的怪，无法验证优先级")
	}
	p.fightTgt = tgt
	nAdds := len(fs.adds)
	m.aoiTick()
	if !p.vis[tgt] {
		t.Fatalf("锁定目标 %d 仍未进入订阅集", tgt)
	}
	if len(fs.adds) <= nAdds {
		t.Fatal("锁定目标后未补发 entity_add")
	}
	if len(fs.dels) == 0 {
		t.Fatal("挤出远怪时应发 entity_del（客户端要清视图）")
	}
	if len(p.vis) != before {
		t.Fatalf("订阅总数应稳定在 %d，实得 %d", before, len(p.vis))
	}
}
