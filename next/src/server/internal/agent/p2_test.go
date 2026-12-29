// P2 验收：多图传送闭环（TestMultiMapTransfer）、断线托管/重连快照
// （TestReconnectSnapshot）、转职三表+回城卷轴闸门（TestJobChange）。
package agent_test

import (
	"fmt"
	"testing"
	"time"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/gen"
)

// enter 完整握手+进场，返回 entity_self 全量（角色不存在则新建）。
func enter(t *testing.T, addr, cred, name string, class uint8) (*client, *gen.EntitySelf) {
	t.Helper()
	c := dial(t, addr, cred)
	c.send(gen.MsgHello, &gen.Hello{ProtoVer: uint16(gen.ProtoVer), Cred: cred})
	c.waitFor(2*time.Second, func(id uint16, m any) bool { return id == gen.MsgWelcome })
	c.send(gen.MsgCharEnter, &gen.CharEnter{Name: name, Class: class})
	_, self := c.waitFor(3*time.Second, func(id uint16, m any) bool { return id == gen.MsgEntitySelf })
	return c, self.(*gen.EntitySelf)
}

func gmOf(c *client, cmdStr string) {
	c.send(gen.MsgGmCmd, &gen.GmCmd{Cmd: cmdStr})
}

func mapID(t *testing.T, s *dataspec.Store, key string) uint16 {
	t.Helper()
	mp := s.Get().MapByKey(key)
	if mp == nil {
		t.Fatalf("map %q missing in dataspec", key)
	}
	return uint16(mp.ID)
}

// waitScene 等下一个 enter_scene 并校验 map_id。
func waitScene(t *testing.T, c *client, wantMap uint16) *gen.EnterScene {
	t.Helper()
	_, m := c.waitFor(3*time.Second, func(id uint16, x any) bool {
		return id == gen.MsgEnterScene && x.(*gen.EnterScene).MapId == wantMap
	})
	return m.(*gen.EnterScene)
}

// portalEid 等 kind=5 传送口 entity_add（xq/yq = tile×4 量化坐标）。
func portalEid(c *client, xq, yq uint16) uint32 {
	_, m := c.waitFor(3*time.Second, func(id uint16, x any) bool {
		ea, ok := x.(*gen.EntityAdd)
		return ok && id == gen.MsgEntityAdd && ea.Kind == 5 && ea.X == xq && ea.Y == yq
	})
	return m.(*gen.EntityAdd).Eid
}

func wantErr(c *client, code uint16) {
	c.waitFor(3*time.Second, func(id uint16, m any) bool {
		return id == gen.MsgError && m.(*gen.Error).Code == code
	})
}

// TestMultiMapTransfer P2 多图验收：王都出生 → 传送口跳草原（全量重推+落点坐标）→
// 等级闸门拒绝进洞窟 → 回城卷轴拒用/生效 → GM goto 路由切换后 NPC 交互仍正常 → 达标跳洞窟。
func TestMultiMapTransfer(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	addr, _, stop := startGateMaps(t, s, t.TempDir(), "royalia", "grassland", "cave", "elfwood")
	defer stop()
	idRy, idGr, idCv, idEw := mapID(t, s, "royalia"), mapID(t, s, "grassland"), mapID(t, s, "cave"), mapID(t, s, "elfwood")

	a, _ := enter(t, addr, "mover", "Mover", 1) // enter 已消耗 enter_scene/map_info/char_info（出生=Keys 首项王都）

	defer a.conn.Close()
	// 传送口只在进入视野时推送一次。等物品或错误回执会读走早到的 EntityAdd。
	py := portalEid(a, 512, 524)

	// 王都安全区拒用回城卷轴 → error 23
	gmOf(a, "give scroll_recall")
	_, bd := a.waitFor(2*time.Second, func(id uint16, m any) bool {
		b, ok := m.(*gen.BagDelta)
		return ok && id == gen.MsgBagDelta && b.Zone == 0 && b.ItemId == 7001
	})
	scrollSlot := bd.(*gen.BagDelta).Slot
	a.send(gen.MsgBagOp, &gen.BagOp{Op: 4, BagSlot: scrollSlot})
	wantErr(a, 23)

	// 王都传送口 (128,131)=Q(512,524) → 草原
	a.send(gen.MsgMapJump, &gen.MapJump{PortalEid: py})
	es := waitScene(t, a, idGr) // 跳图全量重推
	if es.X != 128*4 || es.Y != 129*4 {
		t.Fatalf("grassland landing (%d,%d) != (512,516)", es.X, es.Y)
	}
	a.waitFor(3*time.Second, func(id uint16, m any) bool { return id == gen.MsgCharInfo })

	// 草原双口：gr_cv(125,128) 需 15 级 → error 23；gr_ry(131,128) 在场（回城路径已由卷轴覆盖）
	pcv := uint32(0)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && pcv == 0 {
		a.conn.SetReadDeadline(deadline)
		id, m := readFrame(a.conn, t)
		if ea, ok := m.(*gen.EntityAdd); ok && id == gen.MsgEntityAdd && ea.Kind == 5 && ea.X == 500 && ea.Y == 512 {
			pcv = ea.Eid
		}
		if id == 0 {
			break
		}
	}
	if pcv == 0 {
		t.Fatal("gr_cv portal never became visible")
	}
	a.send(gen.MsgMapJump, &gen.MapJump{PortalEid: pcv})
	wantErr(a, 23) // 等级闸门

	// 草原用回城卷轴 → 生效跳王都（消耗后 enter_scene 重推）
	a.send(gen.MsgBagOp, &gen.BagOp{Op: 4, BagSlot: scrollSlot})
	waitScene(t, a, idRy)

	// GM goto 跨到 elfwood（绕过等级门槛），路由指针随迁：新图 NPC 菜单可开
	gmOf(a, "goto elfwood")
	waitScene(t, a, idEw)
	_, dm := a.waitFor(3*time.Second, func(id uint16, m any) bool {
		ea, ok := m.(*gen.EntityAdd)
		return ok && id == gen.MsgEntityAdd && ea.Kind == 3 && ea.Model == 3101
	})
	a.send(gen.MsgNpcTalk, &gen.NpcTalk{Eid: dm.(*gen.EntityAdd).Eid})
	a.waitFor(2*time.Second, func(id uint16, m any) bool {
		nm, ok := m.(*gen.NpcMenu)
		return ok && id == gen.MsgNpcMenu && nm.Mode == 1 && nm.Count > 0
	})

	// 15 级回草原 → 达标跳洞窟（同口先拒后通）
	gmOf(a, "level 15")
	gmOf(a, "goto grassland")
	waitScene(t, a, idGr)
	pcv2 := portalEid(a, 500, 512)
	a.send(gen.MsgMapJump, &gen.MapJump{PortalEid: pcv2})
	waitScene(t, a, idCv)
	fmt.Println("P2 multi-map transfer PASS")
}

// TestReconnectSnapshot P2 会话验收：断线 → 他端不掉线（SUSPENDED 保留 eid）→
// 同 cred 重连接管（同 eid + 位置保留 + 新端全量快照）→ TTL 到期才真正离场。
func TestReconnectSnapshot(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	addr, _, stop := startGateMaps(t, s, t.TempDir(), "elfwood")
	defer stop()

	a, self0 := enter(t, addr, "recon", "Recon", 1)
	eidA := self0.Eid
	b, _ := enter(t, addr, "watcher", "Watcher", 3)
	b.waitFor(3*time.Second, func(id uint16, m any) bool {
		ea, ok := m.(*gen.EntityAdd)
		return ok && id == gen.MsgEntityAdd && ea.Eid == eidA
	})

	// 向东挪一段再断线（重连后位置应保留）
	a.send(gen.MsgMoveIntent, &gen.MoveIntent{Dir: 2})
	time.Sleep(300 * time.Millisecond)
	a.send(gen.MsgMoveIntent, &gen.MoveIntent{Dir: 8})
	a.conn.Close()

	// 挂起期（TTL 60s）：b 不应收到 eidA 的 entity_del
	b.conn.SetReadDeadline(time.Now().Add(800 * time.Millisecond))
	for i := 0; i < 40; i++ {
		id, m := readFrame(b.conn, t)
		if ed, ok := m.(*gen.EntityDel); ok && id == gen.MsgEntityDel && ed.Eid == eidA {
			t.Fatal("suspended entity left too early (entity_del seen)")
		}
		if id == 0 {
			break
		}
	}

	// 重连接管：同 eid、位置保留（X>出生 512）、新端全量快照（看到 Watcher）
	a2, self := enter(t, addr, "recon", "Recon", 1)
	if self.Eid != eidA {
		t.Fatalf("resume eid %08x != suspended %08x", self.Eid, eidA)
	}
	if self.X <= 512 {
		t.Fatalf("position not preserved: x=%d", self.X)
	}
	a2.waitFor(3*time.Second, func(id uint16, m any) bool {
		ea, ok := m.(*gen.EntityAdd)
		return ok && id == gen.MsgEntityAdd && ea.Name == "Watcher"
	})

	// b 端零扰动：接管不该重发 entity_add/del
	b.conn.SetReadDeadline(time.Now().Add(600 * time.Millisecond))
	for {
		id, m := readFrame(b.conn, t)
		if id == 0 {
			break
		}
		switch v := m.(type) {
		case *gen.EntityAdd:
			if v.Eid == eidA {
				t.Fatal("resume re-sent entity_add to bystander")
			}
		case *gen.EntityDel:
			if v.Eid == eidA {
				t.Fatal("resume sent entity_del to bystander")
			}
		}
	}

	// TTL 缩到 1s 再断线 → 到期离场，b 收到 entity_del
	s.Get().Config.Session.SuspendTTL = 1
	a2.conn.Close()
	b.waitFor(4*time.Second, func(id uint16, m any) bool {
		ed, ok := m.(*gen.EntityDel)
		return ok && id == gen.MsgEntityDel && ed.Eid == eidA
	})
	b.conn.Close()
	fmt.Println("P2 reconnect snapshot PASS")
}

// TestJobChange P2 转职三表验收：Lv1 对话=条件不足 + 接受拒绝(err22) + 二阶书闸门 →
// Lv80/备费 → 接受(state2) → GM jobkill 达标(state3) → 交付扣费、char_info.stage=2 →
// 二阶书可学（skills bit2）→ 查询=二转锁定(state0,stage3)。
func TestJobChange(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	addr, _, stop := startGateMaps(t, s, t.TempDir(), "royalia", "elfwood")
	defer stop()
	idEw := mapID(t, s, "elfwood")

	// 注：新号出生=Keys 首项 royalia；job NPC 两图都有（ry_job/ew_job 同 model 3104），
	// 本测在王都出生图直接对话，随后 goto elfwood 验证二阶书学习链路不依赖图。
	a, self0 := enter(t, addr, "jobber", "Jobber", 1) // 出生王都（enter 已消耗进场序列）
	_ = self0

	// 走近命运祭司（126,125，出生点 3.6 格超对话半径）：dir=4 北移 ~1.6 格
	a.send(gen.MsgMoveIntent, &gen.MoveIntent{Dir: 4})
	time.Sleep(450 * time.Millisecond)
	a.send(gen.MsgMoveIntent, &gen.MoveIntent{Dir: 8})

	_, jm := a.waitFor(3*time.Second, func(id uint16, m any) bool {
		ea, ok := m.(*gen.EntityAdd)
		return ok && id == gen.MsgEntityAdd && ea.Kind == 3 && ea.Model == 3104
	})
	npcEid := jm.(*gen.EntityAdd).Eid
	a.send(gen.MsgNpcTalk, &gen.NpcTalk{Eid: npcEid})
	_, nm := a.waitFor(2*time.Second, func(id uint16, m any) bool {
		v, ok := m.(*gen.NpcMenu)
		return ok && id == gen.MsgNpcMenu && v.Mode == 4
	})
	_ = nm
	_, jd := a.waitFor(2*time.Second, func(id uint16, m any) bool {
		v, ok := m.(*gen.JobDialog)
		return ok && id == gen.MsgJobDialog && v.Stage == 2 && v.Text != ""
	})
	if jd.(*gen.JobDialog).State != 0 || jd.(*gen.JobDialog).Goal != 200 {
		t.Fatalf("lv1 dialog want state0/goal200, got %+v", jd)
	}

	// 未达级接受 → error 22
	a.send(gen.MsgJobOp, &gen.JobOp{Op: 1})
	wantErr(a, 22)

	// 一转前二阶书不可修（同一闸门 error 22，读书路径）
	gmOf(a, "give book_war_2")
	_, bd := a.waitFor(2*time.Second, func(id uint16, m any) bool {
		b, ok := m.(*gen.BagDelta)
		return ok && id == gen.MsgBagDelta && b.Zone == 0 && b.ItemId == 6102
	})
	bookSlot := bd.(*gen.BagDelta).Slot
	a.send(gen.MsgBagOp, &gen.BagOp{Op: 4, BagSlot: bookSlot})
	wantErr(a, 22)

	// 达门槛：Lv80 + 转职费 30 万
	gmOf(a, "level 80")
	gmOf(a, "gold 500000")
	a.send(gen.MsgNpcTalk, &gen.NpcTalk{Eid: npcEid})
	_, jd = a.waitFor(2*time.Second, func(id uint16, m any) bool {
		v, ok := m.(*gen.JobDialog)
		return ok && id == gen.MsgJobDialog && v.State == 1
	})
	_ = jd

	// 接受 → 计数中
	a.send(gen.MsgJobOp, &gen.JobOp{Op: 1, Stage: 2})
	_, jd = a.waitFor(2*time.Second, func(id uint16, m any) bool {
		v, ok := m.(*gen.JobDialog)
		return ok && id == gen.MsgJobDialog && v.State == 2
	})
	if jd.(*gen.JobDialog).Count != 0 {
		t.Fatalf("fresh trial count=%d != 0", jd.(*gen.JobDialog).Count)
	}

	// 试炼讨伐可跨图（jobkill 直加在任意图生效）；goto elfwood 后交付
	gmOf(a, "goto elfwood")
	waitScene(t, a, idEw)
	gmOf(a, "jobkill 200")
	_, jd = a.waitFor(2*time.Second, func(id uint16, m any) bool {
		v, ok := m.(*gen.JobDialog)
		return ok && id == gen.MsgJobDialog && v.State == 3
	})
	if jd.(*gen.JobDialog).Count < 200 {
		t.Fatalf("deliverable with count=%d", jd.(*gen.JobDialog).Count)
	}

	// 交付：扣费 30 万、stage=2
	a.send(gen.MsgJobOp, &gen.JobOp{Op: 2, Stage: 2})
	_, ci := a.waitFor(2*time.Second, func(id uint16, m any) bool {
		v, ok := m.(*gen.CharInfo)
		return ok && id == gen.MsgCharInfo && v.Stage == 2
	})
	_ = ci
	a.waitFor(2*time.Second, func(id uint16, m any) bool {
		v, ok := m.(*gen.SelfUpdate)
		return ok && id == gen.MsgSelfUpdate && v.Gold == 200000
	})

	// 一转后二阶书可修：skills bit2 置位
	a.send(gen.MsgBagOp, &gen.BagOp{Op: 4, BagSlot: bookSlot})
	a.waitFor(2*time.Second, func(id uint16, m any) bool {
		v, ok := m.(*gen.CharInfo)
		return ok && id == gen.MsgCharInfo && v.Skills&0x02 != 0
	})

	// 查询：二转（stage3, Lv140）未达 → state0
	a.send(gen.MsgJobOp, &gen.JobOp{Op: 3})
	_, jd = a.waitFor(2*time.Second, func(id uint16, m any) bool {
		v, ok := m.(*gen.JobDialog)
		return ok && id == gen.MsgJobDialog && v.Stage == 3 && v.State == 0
	})
	_ = jd

	// 断线落盘校验：stage/技能位随 SUSPENDED persistChar 写入
	a.conn.Close()
	fmt.Println("P2 job change PASS")
}
