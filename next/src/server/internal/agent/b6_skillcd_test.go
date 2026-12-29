// b6_skillcd_test.go — P6 B6-2 逐技能冷却的网络侧锚点（规则本身在 world/b6_skillcd_test.go 钉死）。
//
// 端到端只看两件事，因为它们只有走真连接才成立：
// ① skill_cd 帧（0x108e）真能从服务端到达本端，且带的是 classes.toml 里的档（编码/字段没漏）；
// ② 冷却中再点同槽，客户端收到的是 err35 + 一句人话 + 重推的剩余，而不是"技能 CD 转了但没伤害"。
package agent_test

import (
	"strings"
	"testing"
	"time"

	"reliquia/server/internal/gen"
)

func TestB62SkillCdFrameEndToEnd(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	addr, _, stop := startGateMaps(t, s, t.TempDir(), "grassland")
	defer stop()
	c, self := enter(t, addr, "cd_e2e", "CdE2E", 1)
	defer c.conn.Close()
	if self.Eid == 0 {
		t.Fatal("进场没拿到 entity_self")
	}
	w := s.Get().ClassByKey("warrior")
	if w == nil || len(w.Skills) < 2 {
		t.Fatal("classes.toml 战士技能缺失")
	}
	wantCD := w.Skills[0].CdMs
	gmOf(c, "level 150")
	gmOf(c, "heal")
	gmOf(c, "spawnmob") // 怪拉到脚边：没目标时 castSkill 静默返回，帧就永远等不到

	c.send(gen.MsgAction, &gen.Action{Act: 2, Skill: 1})
	_, x := c.waitFor(3*time.Second, func(id uint16, _ any) bool { return id == gen.MsgSkillCd })
	sc, ok := x.(*gen.SkillCd)
	if !ok {
		t.Fatalf("施放裂斩后没收到 skill_cd 帧（want cd=%d）", wantCD)
	}
	if sc.Slot != 1 || int(sc.CdMs) != wantCD || sc.RemainMs == 0 || int(sc.RemainMs) > wantCD {
		t.Fatalf("冷却帧不对：%+v，want 槽1 / cd=%d / 0<remain≤cd", sc, wantCD)
	}
	// 把第一次施法的结算帧读干净再点第二下：damage 与 skill_cd 同拍发出，但 skill_cd 在前，
	// 留着不消费就会让下面的"被挡不该有伤害"误判成第一次的伤害。
	pre := collect(c, 600*time.Millisecond)

	// 立刻再点同槽：必须出声，并把权威剩余重推回来（HUD 遮罩据此对齐）
	c.send(gen.MsgAction, &gen.Action{Act: 2, Skill: 1})
	fb := collect(c, 1200*time.Millisecond)
	e35 := fb.hasErr(gen.ErrSkillCool)
	if e35 == nil {
		t.Fatalf("冷却中再施放没有任何 err35（静默丢帧=玩家读成吞技能）；冷却帧 %+v", fb.cds)
	}
	if !strings.Contains(e35.Message, "冷却中") || !strings.Contains(e35.Message, "技能 1") {
		t.Errorf("err35 文案缺槽号或未说冷却：%q", e35.Message)
	}
	var resync bool
	for _, c2 := range fb.cds {
		if c2.Slot == 1 && c2.RemainMs > 0 {
			resync = true
		}
	}
	if !resync {
		t.Errorf("被挡时没重推本槽剩余：%+v", fb.cds)
	}
	// flags bit2=DFSkill（world 侧定义）：被挡下的这一次绝不该结算出技能伤害
	for _, d := range fb.dmg {
		if d.Skill == 1 && d.Flags&4 != 0 {
			t.Fatalf("被冷却挡下的第二次施法仍造成伤害：%+v（pre=%+v）", d, pre.dmg)
		}
	}
}

// TestB62SkillCdSurvivesMapJumpEndToEnd 跳图后仍应看到冷却：进场序列补发一帧剩余>0。
// 这条只在网络层成立——world 侧同名单测走手搭实体，测不到"客户端重连后遮罩对不对"。
func TestB62SkillCdSurvivesMapJumpEndToEnd(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	addr, _, stop := startGateMaps(t, s, t.TempDir(), "grassland", "royalia")
	defer stop()
	c, _ := enter(t, addr, "cd_jump", "CdJump", 1)
	defer c.conn.Close()
	gmOf(c, "level 150")
	gmOf(c, "heal")
	gmOf(c, "spawnmob")

	c.send(gen.MsgAction, &gen.Action{Act: 2, Skill: 1})
	if _, x := c.waitFor(3*time.Second, func(id uint16, _ any) bool { return id == gen.MsgSkillCd }); x == nil {
		t.Fatal("跳图前没收到 skill_cd 帧")
	}
	collect(c, 300*time.Millisecond) // 清掉跳图前残留的帧，否则下面可能把"施法那一帧"当成过图补发（假绿）
	// goto 放最后（异步摘实体，后面的指令会丢）
	gmOf(c, "goto royalia")
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		c.conn.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		_, m := readFrame(c.conn, t)
		sc, ok := m.(*gen.SkillCd)
		if ok && sc.Slot == 1 && sc.RemainMs > 0 {
			return // 过图后遮罩仍在转，且剩余由服务端说死
		}
	}
	t.Fatal("跳图后没收到补发的 skill_cd 帧（HUD 会误显示「可以放」）")
}
