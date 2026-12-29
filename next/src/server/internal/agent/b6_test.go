// b6_test.go — P6 B6 最小 PK 的**网络侧**锚点（规则矩阵在 world/b6_pvp_test.go 钉死）。
//
// 这里验三件事，因为它们只有端到端才看得见：
// ① 王都里点名打人，客户端收到的是 err34 + 一句人话，而不是"没伤害也没提示"；
// ② 野外同一动作真的产出 damage_event，并且红名状态会作为 pk_state 推到目击者的连接上
//
//	（world 测试里是 noteSink，这里必须是真帧——编码/订阅上限/tier 裁剪只有走网络才测到）；
//
// ③ 在线表随连接退出而减（B1 机制，本批 /stats 取证暴露成 online=10 / conns=1 的真泄漏）。
package agent_test

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"reliquia/server/internal/agent"
	"reliquia/server/internal/gen"
)

// frameBox 窗口内收帧（消耗式：断言"没有某帧"必须把整个窗口读满，读一帧就下结论会把后面到的帧留给下一个断言）。
type frameBox struct {
	errs  []*gen.Error
	dmg   []*gen.DamageEvent
	pks   []*gen.PkState
	cds   []*gen.SkillCd  // P6 B6-2：逐技能冷却帧
	bags  []*gen.BagDelta // P6 B6-3：格子增量（耐久变化只有走这条帧才看得见）
	rep   []*gen.RepairResult
	bufs  []*gen.BuffSync // P6 B6-4：增益帧（上栈/刷新/到期收尾）
	selfs []*gen.SelfUpdate
	infos []*gen.CharInfo
	golds []int64 // P6 B6-3：char_info / self_update 的金币按到达顺序记账（"被拒的修理不扣钱"）
	adds  []*gen.EntityAdd
	notes []*gen.Notice
	chats []string
}

// lastBag P6 B6-3：某一格最后收到的 dur（已损耗点数）。没有该帧返回 -1。
func (f *frameBox) lastBag(zone, slot uint8) int {
	last := -1
	for _, bd := range f.bags {
		if bd.Zone == zone && bd.Slot == slot {
			last = int(bd.Dur)
		}
	}
	return last
}

// lastAtk P6 B6-3：最后一帧 char_info 的攻击下限（归零掉面板 / 修完回面板的可见证据）。
func (f *frameBox) lastAtk() int {
	if len(f.infos) == 0 {
		return -1
	}
	return int(f.infos[len(f.infos)-1].AtkMin)
}

// lastGold P6 B6-3：窗口内**按到达顺序**最后一次看到的金币。没收到返回 -1。
// 之所以单独存一份而不是比 infos 的尾元素：修理那拍 char_info 与 self_update 交替出现，
// 谁在后取决于本帧走哪条出口，取"哪个数组有值"会把顺序读丢。
func (f *frameBox) lastGold() int64 {
	if len(f.golds) == 0 {
		return -1
	}
	return f.golds[len(f.golds)-1]
}

// npc P6 B6-3：视野里某个 model 的功能 NPC eid（修理/商店都要拿真 eid 发帧）。没有返回 0。
// entity_add 是消耗式的：进场那一推之后就不会再发，所以收帧时必须顺手存一份。
func (f *frameBox) npc(model uint16) uint32 {
	for _, ea := range f.adds {
		if ea.Kind == 3 && ea.Model == model {
			return ea.Eid
		}
	}
	return 0
}

// lastHP P6 B6-4：窗口内最后一帧 self_update 的血/蓝。没收到返回 -1。
// 治疗类消耗品只发 self_update（不发 char_info），所以血蓝曲线只能从这条读——
// 从 char_info 读会永远"喝了没反应"（那是本轮端到端最容易误判的一点）。
func (f *frameBox) lastHP() int {
	if len(f.selfs) == 0 {
		return -1
	}
	return int(f.selfs[len(f.selfs)-1].Hp)
}

func (f *frameBox) lastMP() int {
	if len(f.selfs) == 0 {
		return -1
	}
	return int(f.selfs[len(f.selfs)-1].Mp)
}

// lastAtkMs P6 B6-4：出手间隔（攻速剂/到期回落的可见证据）
func (f *frameBox) lastAtkMs() int {
	if len(f.selfs) == 0 {
		return -1
	}
	return int(f.selfs[len(f.selfs)-1].AtkMs)
}

// lastBuff P6 B6-4：某来源（items.id）最后收到的增益帧。没有返回 nil。
// 取"最后一条"而不是第一条：同源刷新会有多帧，UI 状态由末帧决定。
func (f *frameBox) lastBuff(src uint16) *gen.BuffSync {
	var last *gen.BuffSync
	for _, b := range f.bufs {
		if b.Src == src {
			last = b
		}
	}
	return last
}

func (f *frameBox) noticeWith(sub string) *gen.Notice {
	for _, n := range f.notes {
		if strings.Contains(n.Text, sub) {
			return n
		}
	}
	return nil
}

func (f *frameBox) hasErr(code uint16) *gen.Error {
	for _, e := range f.errs {
		if e.Code == code {
			return e
		}
	}
	return nil
}

func (f *frameBox) firstHit(dst uint32) *gen.DamageEvent {
	for _, d := range f.dmg {
		if d.Dst == dst {
			return d
		}
	}
	return nil
}

func (f *frameBox) hits(dst uint32) int {
	n := 0
	for _, d := range f.dmg {
		if d.Dst == dst {
			n++
		}
	}
	return n
}

func collect(c *client, d time.Duration) *frameBox {
	out := &frameBox{}
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		c.conn.SetReadDeadline(time.Now().Add(120 * time.Millisecond))
		_, x := readFrame(c.conn, c.t) // 按类型分门即可：decodeMsg 与 msgID 一一对应
		switch m := x.(type) {
		case *gen.Error:
			out.errs = append(out.errs, m)
		case *gen.DamageEvent:
			out.dmg = append(out.dmg, m)
		case *gen.PkState:
			out.pks = append(out.pks, m)
		case *gen.SkillCd:
			out.cds = append(out.cds, m)
		case *gen.BagDelta: // P6 B6-3
			out.bags = append(out.bags, m)
		case *gen.RepairResult:
			out.rep = append(out.rep, m)
		case *gen.BuffSync: // P6 B6-4
			out.bufs = append(out.bufs, m)
		case *gen.CharInfo:
			out.infos = append(out.infos, m)
			out.golds = append(out.golds, int64(m.Gold))
		case *gen.EntityAdd: // P6 B6-3：进场那一推的 NPC 只发一次，不在这里存后面就再也拿不到
			out.adds = append(out.adds, m)
		case *gen.SelfUpdate: // P6 B6-3：金币的另一条出口（修理后 self_update 必到）
			out.selfs = append(out.selfs, m)
			out.golds = append(out.golds, int64(m.Gold))
		case *gen.Notice:
			out.notes = append(out.notes, m)
		case *gen.ChatPack:
			out.chats = append(out.chats, m.Text)
		}
	}
	return out
}

// merge 累加窗口结果：伤害可能落在任意一个 400ms 片里，逐窗判定会把"打到了"读成"没打到"。
func (f *frameBox) merge(g *frameBox) {
	f.errs = append(f.errs, g.errs...)
	f.dmg = append(f.dmg, g.dmg...)
	f.pks = append(f.pks, g.pks...)
	f.chats = append(f.chats, g.chats...)
	f.cds = append(f.cds, g.cds...)
	f.bags = append(f.bags, g.bags...) // P6 B6-3：新字段忘了并进 merge = 跨窗断言永远数不到
	f.rep = append(f.rep, g.rep...)
	f.adds = append(f.adds, g.adds...)
	f.infos = append(f.infos, g.infos...)
	f.golds = append(f.golds, g.golds...) // P6 B6-3：同 bags 的教训，漏并 = 跨窗金币永远读不到
	f.notes = append(f.notes, g.notes...)
	f.bufs = append(f.bufs, g.bufs...)    // P6 B6-4：漏并 merge = 跨窗永远数不到增益帧
	f.selfs = append(f.selfs, g.selfs...) // P6 B6-4：血蓝曲线只看 self_update
}

// resync 跨图后重新对齐：自己的新 entity_self + 视野里对手的新 entity_add。
func resync(t *testing.T, c *client, peer string) (selfEid, peerEid uint32) {
	t.Helper()
	_, se := c.waitFor(3*time.Second, func(id uint16, x any) bool { return id == gen.MsgEntitySelf })
	selfEid = se.(*gen.EntitySelf).Eid
	_, ad := c.waitFor(3*time.Second, func(id uint16, x any) bool {
		ea, ok := x.(*gen.EntityAdd)
		return ok && id == gen.MsgEntityAdd && ea.Name == peer
	})
	return selfEid, ad.(*gen.EntityAdd).Eid
}

// enterPair 两个角色进同一张图，返回各自的 client 与"我在对方眼里"的 eid。
func enterPair(t *testing.T, addr string) (a, b *client, aEid, bEid uint32) {
	t.Helper()
	a, sa := enter(t, addr, "pk_a", "PkA", 1)
	b, sb := enter(t, addr, "pk_b", "PkB", 1)
	t.Cleanup(func() { a.conn.Close(); b.conn.Close() })
	aEid, bEid = sa.Eid, sb.Eid
	if aEid == 0 || bEid == 0 || aEid == bEid {
		t.Fatalf("entity_self eid 异常 a=%08x b=%08x", aEid, bEid)
	}
	// 互见（同图出生点重叠，视野必须建立，否则下面所有断言都在打空靶）
	_, ad := a.waitFor(3*time.Second, func(id uint16, x any) bool {
		ea, ok := x.(*gen.EntityAdd)
		return ok && id == gen.MsgEntityAdd && ea.Name == "PkB"
	})
	if ad.(*gen.EntityAdd).Eid != bEid {
		t.Fatalf("a 看到的 PkB eid=%08x != %08x", ad.(*gen.EntityAdd).Eid, bEid)
	}
	b.waitFor(3*time.Second, func(id uint16, x any) bool {
		ea, ok := x.(*gen.EntityAdd)
		return ok && id == gen.MsgEntityAdd && ea.Name == "PkA"
	})
	return a, b, aEid, bEid
}

// levelUp 给两人拉到同段位并回满（免被等级窗与蓝量拦住，让断言只反映 PK 裁决本身）。
func levelUp(cs ...*client) {
	for _, c := range cs {
		gmOf(c, "level 60")
		gmOf(c, "heal")
	}
}

func TestB6SafeZoneDeniesPvpEndToEnd(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	addr, mgr, stop := startGateMaps(t, s, t.TempDir(), "royalia", "grassland")
	defer stop()

	a, b, _, bEid := enterPair(t, addr)
	if got := len(mgr.Map("royalia").Players()); got != 2 {
		t.Fatalf("两人都该出生在王都，实际在线 %d（默认图改了？B6 判据依赖 royalia.safe=true）", got)
	}
	levelUp(a, b)

	// 平A：必须当场给 err34，且不能有任何伤害帧
	a.send(gen.MsgAction, &gen.Action{Act: 1, Target: bEid})
	fa := collect(a, 700*time.Millisecond)
	e := fa.hasErr(gen.ErrPvpDenied)
	if e == nil {
		t.Fatalf("王都平A没有 err34，收到 error=%v 伤害=%d", fa.errs, len(fa.dmg))
	}
	if !strings.Contains(e.Message, "安全区") {
		t.Fatalf("err34 文案不像安全区：%q", e.Message)
	}
	if !strings.Contains(strings.Join(fa.chats, "｜"), "安全区") {
		t.Fatalf("王都平A没有 SYS 回执（连点的人只看得到'没伤害'）：%v", fa.chats)
	}
	if fa.hits(bEid) != 0 {
		t.Fatalf("王都内打出了 %d 条对玩家伤害", fa.hits(bEid))
	}
	if fb := collect(b, 300*time.Millisecond); fb.hits(bEid) != 0 {
		t.Fatalf("王都内 PkB 侧收到了对自己的伤害帧：%+v", fb.dmg)
	}

	// 技能：走 castSkill 里另一道闸门，同样必须 err34（漏一处=安全区可被技能绕过）
	a.send(gen.MsgAction, &gen.Action{Act: 2, Skill: 1, Target: bEid})
	f2 := collect(a, 700*time.Millisecond)
	if e2 := f2.hasErr(gen.ErrPvpDenied); e2 == nil {
		t.Fatalf("王都技能没有 err34：%v / 伤害 %+v", f2.errs, f2.dmg)
	}
	if f2.hits(bEid) != 0 {
		t.Fatalf("王都内技能打到了玩家")
	}
}

func TestB6FieldPvpLandsAndRedNameReachesWitness(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	idGr := mapID(t, s, "grassland")
	addr, mgr, stop := startGateMaps(t, s, t.TempDir(), "royalia", "grassland")
	defer stop()

	a, b, _, _ := enterPair(t, addr)
	levelUp(a, b)
	gmOf(a, "goto grassland")
	gmOf(b, "goto grassland")
	waitScene(t, a, idGr)
	waitScene(t, b, idGr)
	// 跨图=换实体：P2 路由后 EID 必变，沿用王都那对 eid 只会打到空气（第一版就栽在这）
	aEid, bEid := resync(t, a, "PkB")
	resync(t, b, "PkA")

	a.send(gen.MsgAction, &gen.Action{Act: 1, Target: bEid})
	accA, accB := &frameBox{}, &frameBox{}
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) && (accA.hits(bEid) == 0 || accB.hits(bEid) == 0) {
		accA.merge(collect(a, 400*time.Millisecond))
		if e := accA.hasErr(gen.ErrPvpDenied); e != nil {
			t.Fatalf("野外同段位被拒：%q", e.Message)
		}
		accB.merge(collect(b, 200*time.Millisecond))
	}
	if accA.hits(bEid) == 0 || accB.hits(bEid) == 0 {
		t.Fatalf("野外点名打人 4s 内没打到人：攻击者看到 %d 条对 PkB 伤害、受害者看到 %d 条（视野/距离/命中有一处断链）",
			accA.hits(bEid), accB.hits(bEid))
	}
	if hit := accA.firstHit(bEid); hit.Src != aEid {
		t.Fatalf("damage_event.src=%08x，期望攻击者 %08x", hit.Src, aEid)
	}
	// 红名状态必须作为真帧到达目击者（GM 造跨线，避免砍 30 刀的空等）
	pk := s.Get().Config.Pk
	gmOf(b, "pk "+strconv.Itoa(pk.RedThreshold))
	fw := collect(a, 1200*time.Millisecond)
	var red *gen.PkState
	for _, p := range fw.pks {
		if p.Eid == bEid && p.Red == 1 {
			red = p
		}
	}
	if red == nil {
		t.Fatalf("目击者没收到 PkB 的 pk_state(red=1)：%+v", fw.pks)
	}
	if red.Pk < uint16(pk.RedThreshold) {
		t.Fatalf("pk_state.pk=%d < 阈值 %d", red.Pk, pk.RedThreshold)
	}
	if !strings.Contains(strings.Join(fw.chats, "｜"), "红名") {
		t.Fatalf("红名升级缺 SYS 播报：%v", fw.chats)
	}

	// 离图上红名不该跟着走：切回王都后 a 重新全量推，b 的实体此时不在同图
	gmOf(b, "goto royalia")
	waitScene(t, b, mapID(t, s, "royalia"))
	m := mgr.Map("grassland")
	if m == nil {
		t.Fatal("manager 无 grassland")
	}
	if _, ok := m.Players()["pk_b"]; ok {
		t.Fatal("b 已 goto 仍在草原在线表（跨图残留=双实体）")
	}
}

// TestB6OnlineCountReleasedOnExit 在线表随连接退出而减（B1 机制，B6 取证时暴露成真缺陷）。
//
// 现象：/stats 出 `online=10` 而 `conns=1`——取证期间那些 -walk=false 的对手 robot 早已退出，
// 服务端也在日志里写了"idle timeout → 判死"，但账号名一直留在在线表里。
// 根因：`defer s.opts.Online.drop(s.onlineKey(), s)` 的实参在 **defer 语句执行时**就算好了，
// 那一刻 authName/helloCred 还是空串 → drop("") 首行 early-return，表只增不减。
// 危害不只是指标虚高：顶号会拿这条死账号去 kick 一个早已销毁的 Session（并误挂起其实体）。
func TestB6OnlineCountReleasedOnExit(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	reg := agent.NewOnlineRegistry()
	addr, _, _, stop := startGateAuthLog(t, s, testLogger(), func(o *agent.Options) {
		o.Online = reg
		o.IdleTimeout = 1500 * time.Millisecond // 让"idle 判死"这一路在本测里真跑到（线上是 60s）
	})
	defer stop()

	a := helloAuth(t, addr, "oc-close", "CountA")
	register(t, a, "CountA", "p-count-a")
	enterB1(t, a, "CountA", 1)
	if got := reg.Count(); got != 1 {
		t.Fatalf("进场后在线表 = %d，want 1", got)
	}
	a.conn.Close()
	// 只等"客户端读侧报错"不够：服务端察觉 EOF 还要一个来回，断言必须轮询到判据成立或超时。
	if err := waitForCount(reg, 0, 3*time.Second); err != nil {
		t.Fatalf("主动断连后在线表未清零：%v", err)
	}

	b := helloAuth(t, addr, "oc-idle", "CountB")
	register(t, b, "CountB", "p-count-b")
	enterB1(t, b, "CountB", 1)
	if got := reg.Count(); got != 1 {
		t.Fatalf("第二端进场后在线表 = %d，want 1", got)
	}
	// 全程不发帧 → 服务端按 idle 判死释放（B6 取证里 9 个残留 robot 全走这条路径）
	if err := waitForCount(reg, 0, 6*time.Second); err != nil {
		t.Fatalf("静默判死后在线表未清零：%v（defer 实参提前求值=表只增不减）", err)
	}
}

// waitForCount 轮询在线表直到等于 want（服务端察觉断连需要一个来回，固定 sleep 会偶发假绿/假红）。
func waitForCount(reg *agent.OnlineRegistry, want int, d time.Duration) error {
	deadline := time.Now().Add(d)
	for {
		if reg.Count() == want {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("在线表 = %d，期望 %d（超时 %v）", reg.Count(), want, d)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
